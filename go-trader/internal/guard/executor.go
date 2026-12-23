package guard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type TicketState string

const (
	StateOpen           TicketState = "OPEN"
	StateCloseRequested TicketState = "CLOSE_REQUESTED"
	StateClosed         TicketState = "CLOSED"
)

type ShadowLogEntry struct {
	Timestamp     string           `json:"timestamp"`
	Mode          string           `json:"mode"`
	Ticket        int64            `json:"ticket"`
	Symbol        string           `json:"symbol"`
	Action        string           `json:"action"`
	Reason        string           `json:"reason"`
	ProfitUSD     float64          `json:"profit_usd"`
	Decision      *MonitorDecision `json:"decision,omitempty"`
	Volume        float64          `json:"volume,omitempty"`
	Price         float64          `json:"price,omitempty"`
	StopPrice     float64          `json:"stop_price,omitempty"`
	RemainingLots float64          `json:"remaining_lots,omitempty"`
	Partial       *PartialDecision `json:"partial,omitempty"`
}

// OrderExecutor is the Single Order Executor with ticket state machine (OPEN -> CLOSE_REQUESTED -> CLOSED).
type OrderExecutor struct {
	mu           sync.Mutex
	cfg          Config
	httpClient   *http.Client
	shadowPath   string
	ticketStates map[int64]TicketState
	cmdSeq       uint64
	partialDone  map[string]bool
}

func NewOrderExecutor(cfg Config) *OrderExecutor {
	return &OrderExecutor{
		cfg:          cfg,
		httpClient:   &http.Client{Timeout: 3 * time.Second},
		shadowPath:   filepath.Join(cfg.JournalDir, "guard_shadow.jsonl"),
		ticketStates: make(map[int64]TicketState),
		partialDone:  make(map[string]bool),
	}
}

func (e *OrderExecutor) TicketStateOf(ticket int64) TicketState {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, ok := e.ticketStates[ticket]
	if !ok {
		return StateOpen
	}
	return st
}

func (e *OrderExecutor) MarkClosed(ticket int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ticketStates[ticket] = StateClosed
}

// ClosePosition transitions OPEN -> CLOSE_REQUESTED atomically so concurrent callers
// can never emit duplicate closes for the same ticket.
func (e *OrderExecutor) ClosePosition(pos Position, reason string, dec *MonitorDecision, now time.Time) bool {
	e.mu.Lock()
	st := e.ticketStates[pos.Ticket]
	if st == StateCloseRequested || st == StateClosed {
		e.mu.Unlock()
		return false
	}
	e.ticketStates[pos.Ticket] = StateCloseRequested
	e.cmdSeq++
	cmdID := fmt.Sprintf("guard-close-%d-%d", pos.Ticket, e.cmdSeq)
	e.mu.Unlock()

	if e.cfg.ShadowMode {
		e.appendShadow(ShadowLogEntry{
			Timestamp: now.UTC().Format(time.RFC3339Nano),
			Mode:      "SHADOW",
			Ticket:    pos.Ticket,
			Symbol:    pos.Symbol,
			Action:    "ORDER_CLOSE",
			Reason:    reason,
			ProfitUSD: pos.Profit,
			Decision:  dec,
		})
		return true
	}

	payload := map[string]any{
		"id":     cmdID,
		"action": "ORDER_CLOSE",
		"ticket": pos.Ticket,
		"symbol": pos.Symbol,
		"reason": reason,
	}
	if err := e.postQueueCommand(payload); err != nil {
		// Revert to OPEN on transport error so next tick can retry
		e.mu.Lock()
		if e.ticketStates[pos.Ticket] == StateCloseRequested {
			e.ticketStates[pos.Ticket] = StateOpen
		}
		e.mu.Unlock()
		return false
	}
	return true
}

func (e *OrderExecutor) LogOrModifySL(pos Position, dec *MonitorDecision, now time.Time) {
	e.appendShadow(ShadowLogEntry{
		Timestamp: now.UTC().Format(time.RFC3339Nano),
		Mode:      map[bool]string{true: "SHADOW", false: "LIVE"}[e.cfg.ShadowMode],
		Ticket:    pos.Ticket,
		Symbol:    pos.Symbol,
		Action:    "MODIFY_SL_FLOOR",
		Reason:    dec.Reason,
		ProfitUSD: pos.Profit,
		Decision:  dec,
	})
}

func (e *OrderExecutor) postQueueCommand(payload map[string]any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	u := strings.TrimRight(e.cfg.BridgeURL, "/") + "/api/mt5/queue_command"
	req, err := http.NewRequest(http.MethodPost, u, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("queue_command status %d", resp.StatusCode)
	}
	return nil
}

// ExecutePartialDecision applies one partial-ladder decision exactly once per
// ticket+reason. In Shadow Mode it only logs (volume + price) to guard_shadow.jsonl.
func (e *OrderExecutor) ExecutePartialDecision(pos Position, d PartialDecision, now time.Time) bool {
	key := fmt.Sprintf("%d|%s|%s|%.5f", d.Ticket, d.Action, d.Reason, d.StopPrice)
	if d.Action == ActionPartialClose || d.Action == ActionClose {
		key = fmt.Sprintf("%d|%s|%s", d.Ticket, d.Action, d.Reason)
	}
	e.mu.Lock()
	if e.partialDone[key] {
		e.mu.Unlock()
		return false
	}
	if st := e.ticketStates[d.Ticket]; st == StateClosed || st == StateCloseRequested {
		e.mu.Unlock()
		return false
	}
	e.partialDone[key] = true
	if d.Action == ActionClose {
		e.ticketStates[d.Ticket] = StateCloseRequested
	}
	e.cmdSeq++
	seq := e.cmdSeq
	e.mu.Unlock()

	mode := "LIVE"
	if e.cfg.ShadowMode {
		mode = "SHADOW"
	}
	dd := d
	action := string(d.Action)
	if d.Action == ActionClose {
		action = "ORDER_CLOSE"
	}
	e.appendShadow(ShadowLogEntry{
		Timestamp: now.UTC().Format(time.RFC3339Nano), Mode: mode,
		Ticket: d.Ticket, Symbol: pos.Symbol, Action: action, Reason: d.Reason,
		ProfitUSD: pos.Profit, Volume: d.Volume, Price: d.Price, StopPrice: d.StopPrice,
		RemainingLots: d.RemainingLots, Partial: &dd,
	})
	if e.cfg.ShadowMode {
		return true
	}

	var payload map[string]any
	switch d.Action {
	case ActionPartialClose:
		if d.Volume < 0.01-1e-9 {
			return false
		}
		payload = map[string]any{
			"id": fmt.Sprintf("guard-partial-%d-%d", d.Ticket, seq), "action": "PARTIAL_CLOSE",
			"ticket": d.Ticket, "symbol": pos.Symbol, "volume": d.Volume, "magic": pos.Magic, "reason": d.Reason,
		}
	case ActionClose:
		payload = map[string]any{
			"id": fmt.Sprintf("guard-close-%d-%d", d.Ticket, seq), "action": "ORDER_CLOSE",
			"ticket": d.Ticket, "symbol": pos.Symbol, "magic": pos.Magic, "reason": d.Reason,
		}
	case ActionModifySLBE, ActionModifySL:
		if d.StopPrice <= 0 {
			return true
		}
		payload = map[string]any{
			"id": fmt.Sprintf("guard-sl-%d-%d", d.Ticket, seq), "action": "ORDER_MODIFY",
			"ticket": d.Ticket, "symbol": pos.Symbol, "sl": d.StopPrice, "magic": pos.Magic, "reason": d.Reason,
		}
		if pos.TP > 0 {
			payload["tp"] = pos.TP
		}
	default:
		return true
	}
	if err := e.postQueueCommand(payload); err != nil {
		e.mu.Lock()
		delete(e.partialDone, key)
		if d.Action == ActionClose && e.ticketStates[d.Ticket] == StateCloseRequested {
			e.ticketStates[d.Ticket] = StateOpen
		}
		e.mu.Unlock()
		return false
	}
	return true
}

func (e *OrderExecutor) appendShadow(entry ShadowLogEntry) {
	if e.shadowPath == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(e.shadowPath), 0o755)
	b, err := json.Marshal(entry)
	if err != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	f, err := os.OpenFile(e.shadowPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, byte(10)))
}
