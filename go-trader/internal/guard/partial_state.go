package guard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

const partialTPStateFile = "partial_tp_state.json"

// TicketPartialState is the persisted per-ticket profit-lock snapshot.
type TicketPartialState struct {
	Ticket        int64   `json:"ticket"`
	Symbol        string  `json:"symbol"`
	Side          string  `json:"side"`
	InitialRUSD   float64 `json:"initial_r_usd"`
	InitialSL     float64 `json:"initial_sl"`
	PeakProfitUSD float64 `json:"peak_profit_usd"`
	PeakR         float64 `json:"peak_r"`
	PeakMFEPct    float64 `json:"peak_mfe_pct"`
	GivebackHits  int     `json:"giveback_hits"`
	LotsAtPeak    float64 `json:"lots_at_peak"`
	OriginalLots  float64 `json:"original_lots"`
	RemainingLots float64 `json:"remaining_lots"`
	Tranche1Done  bool    `json:"tranche1_done"`
	Tranche2Done  bool    `json:"tranche2_done"`
	RunnerClosed  bool    `json:"runner_closed"`
	BELocked      bool    `json:"be_locked"`
	TrailArmed    bool    `json:"trail_armed"`
	FloorRArmed   bool    `json:"floor_r_armed"`
	StopPrice     float64 `json:"stop_price"`
	HasStop       bool    `json:"has_stop"`
	TimeDecayDone bool    `json:"time_decay_done"`
}

// PartialTPStateFile is the on-disk profit-lock ledger.
type PartialTPStateFile struct {
	Version                  int                           `json:"version"`
	UpdatedAt                string                        `json:"updated_at"`
	PortfolioPeakFloatingUSD float64                       `json:"portfolio_peak_floating_usd"`
	PortfolioGivebackHits    int                           `json:"portfolio_giveback_hits"`
	PortfolioTicketSignature string                        `json:"portfolio_ticket_signature"`
	Tickets                  map[string]TicketPartialState `json:"tickets"`
}

// PartialStateStore atomically persists partial_tp_state.json.
type PartialStateStore struct {
	mu    sync.Mutex
	path  string
	state PartialTPStateFile
}

func NewPartialStateStore(journalDir string) *PartialStateStore {
	s := &PartialStateStore{
		path: filepath.Join(journalDir, partialTPStateFile),
		state: PartialTPStateFile{
			Version: 1,
			Tickets: map[string]TicketPartialState{},
		},
	}
	s.loadLocked()
	return s
}

func (s *PartialStateStore) Path() string { return s.path }

func ticketKey(ticket int64) string { return strconv.FormatInt(ticket, 10) }

func (s *PartialStateStore) loadLocked() {
	if s.path == "" {
		return
	}
	raw, err := os.ReadFile(s.path)
	if err != nil || len(raw) == 0 {
		return
	}
	var saved PartialTPStateFile
	if json.Unmarshal(raw, &saved) != nil {
		return
	}
	if saved.Tickets == nil {
		saved.Tickets = map[string]TicketPartialState{}
	}
	if saved.Version == 0 {
		saved.Version = 1
	}
	s.state = saved
}

func (s *PartialStateStore) Snapshot() PartialTPStateFile {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clonePartialState(s.state)
}

func clonePartialState(in PartialTPStateFile) PartialTPStateFile {
	out := in
	out.Tickets = make(map[string]TicketPartialState, len(in.Tickets))
	for k, v := range in.Tickets {
		out.Tickets[k] = v
	}
	return out
}

func (s *PartialStateStore) Ticket(ticket int64) (TicketPartialState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.state.Tickets[ticketKey(ticket)]
	return st, ok
}

func (s *PartialStateStore) Portfolio() (peak float64, hits int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.PortfolioPeakFloatingUSD, s.state.PortfolioGivebackHits
}

func (s *PartialStateStore) PortfolioSignature() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.PortfolioTicketSignature
}

func (s *PartialStateStore) SaveTicket(pt *PartialTracker) error {
	if s == nil || pt == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Tickets == nil {
		s.state.Tickets = map[string]TicketPartialState{}
	}
	s.state.Tickets[ticketKey(pt.Ticket)] = TicketPartialState{
		Ticket:        pt.Ticket,
		Symbol:        pt.Symbol,
		Side:          pt.Side,
		InitialRUSD:   pt.InitialRUSD,
		InitialSL:     pt.InitialSL,
		PeakProfitUSD: pt.PeakProfitUSD,
		PeakR:         pt.PeakR,
		PeakMFEPct:    pt.PeakMFEPct,
		GivebackHits:  pt.GivebackHits,
		LotsAtPeak:    pt.LotsAtPeak,
		OriginalLots:  pt.Plan.Original,
		RemainingLots: pt.RemainingLots,
		Tranche1Done:  pt.Tranche1Done,
		Tranche2Done:  pt.Tranche2Done,
		RunnerClosed:  pt.RunnerClosed,
		BELocked:      pt.BELocked,
		TrailArmed:    pt.TrailArmed,
		FloorRArmed:   pt.FloorRArmed,
		StopPrice:     pt.StopPrice,
		HasStop:       pt.HasStop,
		TimeDecayDone: pt.TimeDecayDone,
	}
	return s.saveAtomicLocked()
}

func (s *PartialStateStore) SavePortfolio(peak float64, hits int) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.PortfolioPeakFloatingUSD = peak
	s.state.PortfolioGivebackHits = hits
	return s.saveAtomicLocked()
}

func (s *PartialStateStore) SavePortfolioState(peak float64, hits int, signature string) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.PortfolioPeakFloatingUSD = peak
	s.state.PortfolioGivebackHits = hits
	s.state.PortfolioTicketSignature = signature
	return s.saveAtomicLocked()
}

func (s *PartialStateStore) DropTicket(ticket int64) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.state.Tickets, ticketKey(ticket))
	return s.saveAtomicLocked()
}

func (s *PartialStateStore) saveAtomicLocked() error {
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	s.state.Version = 1
	s.state.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if s.state.Tickets == nil {
		s.state.Tickets = map[string]TicketPartialState{}
	}
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// ApplySaved restores persisted ladder / peak fields onto a live tracker.
func (pt *PartialTracker) ApplySaved(st TicketPartialState) {
	if pt == nil {
		return
	}
	if st.InitialRUSD > 0 {
		pt.InitialRUSD = st.InitialRUSD
	}
	if st.InitialSL > 0 {
		pt.InitialSL = st.InitialSL
	}
	pt.PeakProfitUSD = st.PeakProfitUSD
	pt.PeakR = st.PeakR
	pt.PeakMFEPct = st.PeakMFEPct
	pt.GivebackHits = st.GivebackHits
	if st.LotsAtPeak > 0 {
		pt.LotsAtPeak = st.LotsAtPeak
	}
	if st.OriginalLots > 0 {
		pt.Plan = PlanPayFirstLots(st.OriginalLots, DefaultPartialTPConfig())
	}
	if st.RemainingLots > 0 {
		pt.RemainingLots = st.RemainingLots
	}
	pt.Tranche1Done = st.Tranche1Done
	pt.Tranche2Done = st.Tranche2Done
	pt.RunnerClosed = st.RunnerClosed
	pt.BELocked = st.BELocked
	pt.TrailArmed = st.TrailArmed
	pt.FloorRArmed = st.FloorRArmed
	pt.StopPrice = st.StopPrice
	pt.HasStop = st.HasStop
	pt.TimeDecayDone = st.TimeDecayDone
}
