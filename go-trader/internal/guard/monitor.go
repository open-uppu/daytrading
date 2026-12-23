package guard

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"
)

type ActionType string

const (
	ActionNone     ActionType = "NONE"
	ActionModifySL ActionType = "MODIFY_SL"
	ActionClose    ActionType = "CLOSE"
)

type MonitorDecision struct {
	Ticket        int64      `json:"ticket"`
	Symbol        string     `json:"symbol"`
	Strategy      string     `json:"strategy"`
	Action        ActionType `json:"action"`
	Reason        string     `json:"reason"`
	CurrentPnLPct float64    `json:"current_pnl_pct"`
	PeakMFEPct    float64    `json:"peak_mfe_pct"`
	FloorPct      float64    `json:"floor_pct"`
	StepReached   int        `json:"step_reached"`
	HeldMinutes   float64    `json:"held_minutes"`
}

type TradeTracker struct {
	Ticket           int64
	Symbol           string
	Strategy         string
	Timeframe        string
	OpenedAt         time.Time
	PeakMFEPct       float64
	PeakMFEUSD       float64
	StepReached      int
	LockedFloorPct   float64
	HasFloor         bool
	TimeDecayTighten bool
}

func NewTradeTracker(pos Position, now time.Time) *TradeTracker {
	opened := now
	if pos.OpenTime != "" {
		if t, err := time.Parse(time.RFC3339, pos.OpenTime); err == nil {
			opened = t
		}
	}
	return &TradeTracker{
		Ticket:    pos.Ticket,
		Symbol:    CanonicalSymbol(pos.Symbol),
		Strategy:  StrategyFromComment(pos.Comment),
		Timeframe: TimeframeFromMagic(pos.Magic, pos.Comment),
		OpenedAt:  opened,
	}
}

// EvaluatePosition applies the 4-step profit-lock ladder, sideways time-decay,
// and structural thesis-break exit. NEVER applies a naive -1.5%/-2% drawdown cut.
func EvaluatePosition(
	pos Position,
	tr *TradeTracker,
	baseline float64,
	now time.Time,
	thesisBroken bool,
	cfg Config,
) *MonitorDecision {
	if baseline <= 0 {
		return nil
	}
	pnlPct := (pos.Profit / baseline) * 100.0
	if pnlPct > tr.PeakMFEPct {
		tr.PeakMFEPct = pnlPct
	}
	if pos.Profit > tr.PeakMFEUSD {
		tr.PeakMFEUSD = pos.Profit
	}
	heldMin := now.Sub(tr.OpenedAt).Minutes()
	if heldMin < 0 {
		heldMin = 0
	}

	// 1. Structural Thesis-Break Exit (confirmed opposite closed-bar invalidation only)
	if thesisBroken {
		return &MonitorDecision{
			Ticket:        pos.Ticket,
			Symbol:        tr.Symbol,
			Strategy:      tr.Strategy,
			Action:        ActionClose,
			Reason:        "STRUCTURAL_THESIS_BREAK",
			CurrentPnLPct: round4(pnlPct),
			PeakMFEPct:    round4(tr.PeakMFEPct),
			FloorPct:      round4(tr.LockedFloorPct),
			StepReached:   tr.StepReached,
			HeldMinutes:   round4(heldMin),
		}
	}

	// 2. 4-Step Profit-Lock Ladder (monotonic floor)
	prevStep := tr.StepReached
	prevFloor := tr.LockedFloorPct
	l := cfg.Ladder

	candidateStep := tr.StepReached
	candidateFloor := tr.LockedFloorPct
	candidateHasFloor := tr.HasFloor

	switch {
	case tr.PeakMFEPct >= l.Step4MFEPct:
		candidateStep = 4
		f := tr.PeakMFEPct * l.Step4Ratio
		if !candidateHasFloor || f > candidateFloor {
			candidateFloor = f
			candidateHasFloor = true
		}
	case tr.PeakMFEPct >= l.Step3MFEPct:
		if candidateStep < 3 {
			candidateStep = 3
		}
		if !candidateHasFloor || l.Step3FloorPct > candidateFloor {
			candidateFloor = l.Step3FloorPct
			candidateHasFloor = true
		}
	case tr.PeakMFEPct >= l.Step2MFEPct:
		if candidateStep < 2 {
			candidateStep = 2
		}
		if !candidateHasFloor || l.Step2FloorPct > candidateFloor {
			candidateFloor = l.Step2FloorPct
			candidateHasFloor = true
		}
	case tr.PeakMFEPct >= l.Step1MFEPct:
		if candidateStep < 1 {
			candidateStep = 1
		}
		if !candidateHasFloor || l.Step1FloorPct > candidateFloor {
			candidateFloor = l.Step1FloorPct
			candidateHasFloor = true
		}
	}

	tr.StepReached = candidateStep
	tr.LockedFloorPct = candidateFloor
	tr.HasFloor = candidateHasFloor

	// Trigger close if profit fell back to or below locked floor
	if tr.HasFloor && pnlPct <= tr.LockedFloorPct {
		return &MonitorDecision{
			Ticket:        pos.Ticket,
			Symbol:        tr.Symbol,
			Strategy:      tr.Strategy,
			Action:        ActionClose,
			Reason:        fmt.Sprintf("PROFIT_LOCK_STEP_%d", tr.StepReached),
			CurrentPnLPct: round4(pnlPct),
			PeakMFEPct:    round4(tr.PeakMFEPct),
			FloorPct:      round4(tr.LockedFloorPct),
			StepReached:   tr.StepReached,
			HeldMinutes:   round4(heldMin),
		}
	}

	// Emit MODIFY_SL when stepping up a rung (or trailing floor increases materially)
	if tr.HasFloor && (tr.StepReached > prevStep || (tr.StepReached == 4 && tr.LockedFloorPct > prevFloor+0.25)) {
		return &MonitorDecision{
			Ticket:        pos.Ticket,
			Symbol:        tr.Symbol,
			Strategy:      tr.Strategy,
			Action:        ActionModifySL,
			Reason:        fmt.Sprintf("LADDER_TIGHTEN_STEP_%d", tr.StepReached),
			CurrentPnLPct: round4(pnlPct),
			PeakMFEPct:    round4(tr.PeakMFEPct),
			FloorPct:      round4(tr.LockedFloorPct),
			StepReached:   tr.StepReached,
			HeldMinutes:   round4(heldMin),
		}
	}

	// 3. Sideways Time-Decay (timeframe-aware)
	td := cfg.TimeDecay
	tightenMin := td.M15TightenMin
	exitMin := td.M15ExitMin
	minMFE := td.M15MinMFEPct
	switch tr.Timeframe {
	case "M30", "H1", "H4", "D1":
		tightenMin = td.M30H1TightenMin
		exitMin = td.M30H1ExitMin
		minMFE = td.M30H1MinMFEPct
	}

	if tr.PeakMFEPct < minMFE {
		if heldMin >= float64(exitMin) && pnlPct >= td.MaxExitLossPct {
			return &MonitorDecision{
				Ticket:        pos.Ticket,
				Symbol:        tr.Symbol,
				Strategy:      tr.Strategy,
				Action:        ActionClose,
				Reason:        fmt.Sprintf("SIDEWAYS_TIME_DECAY_%s_EXIT", tr.Timeframe),
				CurrentPnLPct: round4(pnlPct),
				PeakMFEPct:    round4(tr.PeakMFEPct),
				FloorPct:      round4(tr.LockedFloorPct),
				StepReached:   tr.StepReached,
				HeldMinutes:   round4(heldMin),
			}
		}
		if heldMin >= float64(tightenMin) && !tr.TimeDecayTighten {
			tr.TimeDecayTighten = true
			return &MonitorDecision{
				Ticket:        pos.Ticket,
				Symbol:        tr.Symbol,
				Strategy:      tr.Strategy,
				Action:        ActionModifySL,
				Reason:        fmt.Sprintf("SIDEWAYS_TIME_DECAY_%s_TIGHTEN", tr.Timeframe),
				CurrentPnLPct: round4(pnlPct),
				PeakMFEPct:    round4(tr.PeakMFEPct),
				FloorPct:      round4(td.MaxExitLossPct),
				StepReached:   tr.StepReached,
				HeldMinutes:   round4(heldMin),
			}
		}
	}

	return nil
}

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}

type ticketUpdate struct {
	pos      Position
	baseline float64
	now      time.Time
}

type ticketWorker struct {
	ch     chan ticketUpdate
	cancel context.CancelFunc
}

// MonitorPool spawns one concurrent goroutine per open ticket.
type MonitorPool struct {
	mu        sync.Mutex
	cfg       Config
	exec      *OrderExecutor
	gate      *RiskGate
	workers   map[int64]*ticketWorker
	wg        sync.WaitGroup
	swings    SwingProvider
	store     *PartialStateStore
	portfolio PortfolioPeakTracker
	goldH4    *goldH4MarketCache
}

func NewMonitorPool(cfg Config, exec *OrderExecutor, gate *RiskGate) *MonitorPool {
	return &MonitorPool{
		cfg:     cfg,
		exec:    exec,
		gate:    gate,
		workers: make(map[int64]*ticketWorker),
		goldH4:  newGoldH4MarketCache(cfg.BridgeURL, cfg.SeedDir, cfg.JournalDir),
	}
}

// SetGoldH4Market injects a closed-bar D_mtf context (tests).
func (mp *MonitorPool) SetGoldH4Market(m *GoldH4Market) {
	mp.mu.Lock()
	defer mp.mu.Unlock()
	if mp.goldH4 == nil {
		mp.goldH4 = newGoldH4MarketCache(mp.cfg.BridgeURL, mp.cfg.SeedDir, mp.cfg.JournalDir)
	}
	mp.goldH4.mu.Lock()
	mp.goldH4.market = m
	mp.goldH4.loaded = time.Now().UTC().Add(24 * time.Hour)
	mp.goldH4.ttl = 24 * time.Hour
	mp.goldH4.mu.Unlock()
}

// SetPartialStateStore attaches the atomic partial_tp_state.json ledger.
func (mp *MonitorPool) SetPartialStateStore(store *PartialStateStore) {
	mp.mu.Lock()
	mp.store = store
	if store != nil {
		peak, hits := store.Portfolio()
		mp.portfolio.PeakFloatingUSD = peak
		mp.portfolio.GivebackHits = hits
		mp.portfolio.TicketSignature = store.PortfolioSignature()
	}
	mp.mu.Unlock()
}

// Dispatch fans out an immutable snapshot to per-ticket goroutines without blocking ingest.
// SetSwingProvider attaches the M30 swing source used by the runner trailing stop.
func (mp *MonitorPool) SetSwingProvider(sp SwingProvider) {
	mp.mu.Lock()
	mp.swings = sp
	mp.mu.Unlock()
}

func (mp *MonitorPool) Dispatch(ctx context.Context, snap Snapshot, baseline float64) {
	if snap.DataAgeSec > mp.cfg.StaleSec {
		return // Fail-closed: pause monitor actions on stale prices
	}

	seen := make(map[int64]bool, len(snap.Account.OpenPositions))
	mp.mu.Lock()
	defer mp.mu.Unlock()

	for _, pos := range snap.Account.OpenPositions {
		seen[pos.Ticket] = true
		w, ok := mp.workers[pos.Ticket]
		if !ok {
			wctx, cancel := context.WithCancel(ctx)
			w = &ticketWorker{
				ch:     make(chan ticketUpdate, 4),
				cancel: cancel,
			}
			mp.workers[pos.Ticket] = w
			mp.wg.Add(1)
			go mp.runWorker(wctx, pos, snap.FetchedAt, w.ch)
		}
		select {
		case w.ch <- ticketUpdate{pos: pos, baseline: baseline, now: snap.FetchedAt}:
		default:
			// Drop oldest stale frame if worker is busy
		}
	}

	for ticket, w := range mp.workers {
		if !seen[ticket] {
			w.cancel()
			delete(mp.workers, ticket)
			mp.exec.MarkClosed(ticket)
			if mp.store != nil {
				_ = mp.store.DropTicket(ticket)
			}
		}
	}
}

// EvaluatePortfolioLock applies Layer 3 on the full snapshot. Losing positions
// are never closed by this profit-lock.
func (mp *MonitorPool) EvaluatePortfolioLock(snap Snapshot, baseline float64) {
	if snap.DataAgeSec > mp.cfg.StaleSec {
		return
	}
	mp.mu.Lock()
	store := mp.store
	initialR := portfolioInitialRMap(snap.Account.OpenPositions, store, baseline, mp.cfg)
	tickets, fired := EvaluatePortfolioPeakGiveback(snap.Account.OpenPositions, &mp.portfolio, baseline, mp.cfg, initialR)
	peak := mp.portfolio.PeakFloatingUSD
	hits := mp.portfolio.GivebackHits
	sig := mp.portfolio.TicketSignature
	mp.mu.Unlock()

	if store != nil {
		_ = store.SavePortfolioState(peak, hits, sig)
	}
	if !fired {
		return
	}
	want := make(map[int64]bool, len(tickets))
	for _, t := range tickets {
		want[t] = true
	}
	now := snap.FetchedAt
	for _, pos := range snap.Account.OpenPositions {
		if !want[pos.Ticket] || pos.Profit <= 0 {
			continue
		}
		if IsGoldH4RunnerMagic(pos.Magic) {
			continue
		}
		d := PartialDecision{
			Ticket: pos.Ticket, Symbol: CanonicalSymbol(pos.Symbol),
			Strategy: StrategyFromComment(pos.Comment),
			Action:   ActionClose, Reason: ReasonPortfolioLock,
			Volume: pos.Lots, RemainingLots: 0, Price: ExitPriceFor(pos),
		}
		if mp.exec.ExecutePartialDecision(pos, d, now) {
			_ = mp.gate.RecordPostExitCooldown(d.Symbol, d.Strategy, d.Ticket, d.Reason, now, 0)
		}
	}
}

func portfolioInitialRMap(positions []Position, store *PartialStateStore, baseline float64, cfg Config) map[int64]float64 {
	out := make(map[int64]float64, len(positions))
	for _, pos := range positions {
		if store != nil {
			if st, ok := store.Ticket(pos.Ticket); ok && st.InitialRUSD > 0 {
				out[pos.Ticket] = st.InitialRUSD
				continue
			}
		}
		pt := &PartialTracker{InitialSL: pos.SL, Plan: LotPlan{Original: pos.Lots}}
		ensureInitialR(pos, pt, baseline, cfg.PartialTP)
		out[pos.Ticket] = pt.InitialRUSD
	}
	return out
}

func (mp *MonitorPool) runWorker(ctx context.Context, initial Position, startedAt time.Time, ch <-chan ticketUpdate) {
	defer mp.wg.Done()
	tr := NewTradeTracker(initial, startedAt)
	pt := NewPartialTracker(initial, startedAt, mp.cfg.PartialTP)
	if mp.store != nil {
		if saved, ok := mp.store.Ticket(initial.Ticket); ok {
			pt.ApplySaved(saved)
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case upd := <-ch:
			if IsGoldH4RunnerMagic(upd.pos.Magic) {
				var mkt *GoldH4Market
				if mp.goldH4 != nil {
					mkt = mp.goldH4.Get(upd.now)
				}
				closedThisPoll := false
				for _, d := range EvaluateGoldH4Runner(upd.pos, pt, mkt, upd.now, mp.cfg) {
					if mp.exec.ExecutePartialDecision(upd.pos, d, upd.now) && d.Action == ActionClose {
						closedThisPoll = true
						_ = mp.gate.RecordPostExitCooldown(d.Symbol, d.Strategy, d.Ticket, d.Reason, upd.now, 0)
					}
				}
				_ = closedThisPoll
				if mp.store != nil {
					_ = mp.store.SaveTicket(pt)
				}
				continue
			}
			if mp.cfg.PartialTP.Enabled {
				sw := SwingContext{Price: ExitPriceFor(upd.pos)}
				if mp.swings != nil {
					sw.SwingHigh, sw.SwingLow = mp.swings.Swings(upd.pos.Symbol, upd.now)
				}
				partialThisPoll := false
				closedThisPoll := false
				for _, d := range EvaluatePartialTP(upd.pos, pt, upd.baseline, upd.now, sw, false, mp.cfg) {
					if d.Action == ActionPartialClose {
						partialThisPoll = true
					}
					if mp.exec.ExecutePartialDecision(upd.pos, d, upd.now) && d.Action == ActionClose {
						closedThisPoll = true
						_ = mp.gate.RecordPostExitCooldown(d.Symbol, d.Strategy, d.Ticket, d.Reason, upd.now, 0)
					}
				}
				if partialThisPoll {
					RescalePeakAfterPartial(pt, pt.RemainingLots)
				}
				if !closedThisPoll && !partialThisPoll && !pt.RunnerClosed {
					if d := EvaluatePeakGiveback(upd.pos, pt, upd.baseline, mp.cfg); d != nil {
						if mp.exec.ExecutePartialDecision(upd.pos, *d, upd.now) {
							_ = mp.gate.RecordPostExitCooldown(d.Symbol, d.Strategy, d.Ticket, d.Reason, upd.now, 0)
						}
					}
				}
				if mp.store != nil {
					_ = mp.store.SaveTicket(pt)
				}
				continue
			}
			if d := EvaluatePeakGiveback(upd.pos, pt, upd.baseline, mp.cfg); d != nil {
				if mp.exec.ExecutePartialDecision(upd.pos, *d, upd.now) {
					_ = mp.gate.RecordPostExitCooldown(d.Symbol, d.Strategy, d.Ticket, d.Reason, upd.now, 0)
				}
				if mp.store != nil {
					_ = mp.store.SaveTicket(pt)
				}
				continue
			}
			dec := EvaluatePosition(upd.pos, tr, upd.baseline, upd.now, false, mp.cfg)
			if dec == nil {
				continue
			}
			switch dec.Action {
			case ActionClose:
				if mp.exec.ClosePosition(upd.pos, dec.Reason, dec, upd.now) {
					_ = mp.gate.RecordPostExitCooldown(dec.Symbol, dec.Strategy, dec.Ticket, dec.Reason, upd.now, 0)
				}
			case ActionModifySL:
				mp.exec.LogOrModifySL(upd.pos, dec, upd.now)
			}
		}
	}
}

func (mp *MonitorPool) Stop() {
	mp.mu.Lock()
	for ticket, w := range mp.workers {
		w.cancel()
		delete(mp.workers, ticket)
	}
	mp.mu.Unlock()
	mp.wg.Wait()
}
