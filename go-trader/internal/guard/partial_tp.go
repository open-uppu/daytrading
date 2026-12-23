package guard

import (
	"fmt"
	"math"
	"time"
)

// Partial TP ladder actions.
const (
	ActionPartialClose ActionType = "PARTIAL_CLOSE"
	ActionModifySLBE   ActionType = "MODIFY_SL_BE"
)

const (
	ReasonPartialTP1  = "PARTIAL_TP_1_3_AT_5PCT"
	ReasonPartialTP2  = "PARTIAL_TP_2_3_AT_8PCT"
	ReasonRunnerExit  = "RUNNER_SWING_TRAIL_EXIT"
	ReasonRunnerBE    = "RUNNER_BE_FLOOR_AT_8PCT"
	ReasonRunnerTrail = "RUNNER_SWING_TRAIL_ARMED"
	ReasonBELock      = "BE_LOCK_AT_8PCT"

	ReasonPartialTP1R   = "PARTIAL_TP_1_3_AT_1_5R"
	ReasonPartialTP2R   = "PARTIAL_TP_2_3_AT_2_5R"
	ReasonBELockR       = "BE_LOCK_AT_1_5R"
	ReasonFloor1R       = "PROFIT_FLOOR_1_0R"
	ReasonRunnerBER     = "RUNNER_BE_FLOOR_AT_1_5R"
	ReasonPeakGiveback  = "PEAK_GIVEBACK_CLOSE"
	ReasonPortfolioLock = "PORTFOLIO_PEAK_GIVEBACK_LOCK"

	PartialTPModeRMultiple  = "r_multiple"
	PartialTPModeAccountPct = "account_pct"
)

// PartialTPConfig holds the partial take-profit ladder settings.
type PartialTPConfig struct {
	Enabled        bool
	Mode           string  // r_multiple (default) or account_pct (legacy)
	TP1Pct         float64 // +5% account: tranche 1 (1/3)
	TP2Pct         float64 // +8% account: tranche 2 (1/3) / arm swing trail
	TP1R           float64 // +0.8R: tranche 1 (40% of original) + BE lock
	TP2R           float64 // +1.3R: tranche 2 (30% of original) + +1.0R floor + runner trail
	TP1Frac        float64 // fraction of original lots closed at TP1 (default 0.40)
	TP2Frac        float64 // fraction of original lots closed at TP2 (default 0.30)
	BEBufferR      float64 // BE stop buffer in R after tranche 1 (default 0.05)
	RunnerTrailR   float64 // runner SL trails this many R behind peak (default 0.75)
	FloorR         float64 // profit floor after tranche 2 (default 1.0R)
	FallbackRPct   float64 // fallback 1R as % of daily baseline when SL missing/invalid
	RFloorUSD      float64 // absolute floor for initial_r_usd
	RFloorBasePct  float64 // baseline % floor for initial_r_usd
	BEArmPct       float64 // peak MFE % at which the breakeven floor activates (default = TP2Pct, +8%)
	BEOffsetPct    float64 // BE floor = entry +/- this % of baseline (covers spread)
	SwingBars      int     // M30 bars on each side for a confirmed swing pivot
	SwingBufferPct float64 // buffer beyond swing, as fraction of swing price
	LotStep        float64
	MinLot         float64
}

func DefaultPartialTPConfig() PartialTPConfig {
	return PartialTPConfig{
		Enabled:        true,
		Mode:           PartialTPModeRMultiple,
		TP1Pct:         5.0,
		TP2Pct:         8.0,
		TP1R:           0.8,
		TP2R:           1.3,
		TP1Frac:        0.40,
		TP2Frac:        0.30,
		BEBufferR:      0.05,
		RunnerTrailR:   0.75,
		FloorR:         1.0,
		FallbackRPct:   1.0,
		RFloorUSD:      5.0,
		RFloorBasePct:  0.25,
		BEArmPct:       8.0,
		BEOffsetPct:    0.1,
		SwingBars:      2,
		SwingBufferPct: 0.0002,
		LotStep:        0.01,
		MinLot:         0.01,
	}
}

func (pc PartialTPConfig) UsesRMultiple() bool {
	return pc.Mode == "" || pc.Mode == PartialTPModeRMultiple
}

// SplitMode describes how a position volume can be divided on MT5.
type SplitMode string

const (
	SplitThree SplitMode = "THREE_TRANCHES" // vol >= 0.03
	SplitTwo   SplitMode = "TWO_TRANCHES"   // vol == 0.02
	SplitNone  SplitMode = "NON_SPLITTABLE" // vol <= 0.01
)

// LotPlan is the deterministic tranche plan for one position.
type LotPlan struct {
	Mode       SplitMode `json:"mode"`
	Original   float64   `json:"original_lots"`
	Tranche1   float64   `json:"tranche1_lots"`
	Tranche2   float64   `json:"tranche2_lots"`
	RunnerLots float64   `json:"runner_lots"`
}

func floorToStep(v, step float64) float64 {
	if step <= 0 {
		step = 0.01
	}
	return math.Floor(v/step+1e-9) * step
}

func roundLots(v float64) float64 { return math.Round(v*100) / 100 }

// PlanPartialLots applies MT5 lot-step math (step 0.01, min 0.01).
func PlanPartialLots(volume float64, cfg PartialTPConfig) LotPlan {
	step := cfg.LotStep
	if step <= 0 {
		step = 0.01
	}
	v := roundLots(volume)
	p := LotPlan{Original: v}
	switch {
	case v >= 3*step-1e-9:
		t := roundLots(floorToStep(v/3, step))
		if t < cfg.MinLot {
			t = cfg.MinLot
		}
		p.Mode = SplitThree
		p.Tranche1 = t
		p.Tranche2 = t
		p.RunnerLots = roundLots(v - 2*t)
	case v >= 2*step-1e-9:
		p.Mode = SplitTwo
		p.Tranche1 = roundLots(step)
		p.Tranche2 = 0
		p.RunnerLots = roundLots(v - step)
	default:
		p.Mode = SplitNone
		p.RunnerLots = v
	}
	return p
}

// PlanPayFirstLots splits original volume 40% / 30% / 30% runner using MT5 lot steps.
// When 40% floors below min lot, a 0.02 ticket still closes 0.01 at TP1. A 0.01 ticket
// cannot partial-close. TP2 is skipped when 30% cannot leave a min-lot runner.
func PlanPayFirstLots(volume float64, cfg PartialTPConfig) LotPlan {
	step := cfg.LotStep
	if step <= 0 {
		step = 0.01
	}
	minLot := cfg.MinLot
	if minLot <= 0 {
		minLot = step
	}
	tp1Frac := cfg.TP1Frac
	if tp1Frac <= 0 {
		tp1Frac = 0.40
	}
	tp2Frac := cfg.TP2Frac
	if tp2Frac <= 0 {
		tp2Frac = 0.30
	}
	v := roundLots(volume)
	p := LotPlan{Original: v}
	t1 := roundLots(floorToStep(v*tp1Frac, step))
	t2 := roundLots(floorToStep(v*tp2Frac, step))
	if t1 < minLot-1e-9 {
		if v >= 2*step-1e-9 {
			p.Mode = SplitTwo
			p.Tranche1 = roundLots(step)
			p.Tranche2 = 0
			p.RunnerLots = roundLots(v - step)
			return p
		}
		p.Mode = SplitNone
		p.RunnerLots = v
		return p
	}
	if v-t1 < minLot-1e-9 {
		p.Mode = SplitNone
		p.RunnerLots = v
		return p
	}
	p.Tranche1 = t1
	remain := roundLots(v - t1)
	if t2 >= minLot-1e-9 && remain-t2 >= minLot-1e-9 {
		p.Mode = SplitThree
		p.Tranche2 = t2
		p.RunnerLots = roundLots(remain - t2)
		return p
	}
	p.Mode = SplitTwo
	p.Tranche2 = 0
	p.RunnerLots = remain
	return p
}

// PartialTracker holds per-ticket partial-ladder state (idempotent flags).
type PartialTracker struct {
	Ticket        int64
	Symbol        string
	Strategy      string
	Timeframe     string
	Side          string
	OpenedAt      time.Time
	Plan          LotPlan
	RemainingLots float64
	OrigLotsSeen  float64 // last observed broker volume (detects external partials)
	PeakMFEPct    float64
	PeakR         float64
	PeakProfitUSD float64
	InitialRUSD   float64
	InitialSL     float64
	GivebackHits  int
	LotsAtPeak    float64
	FloorRArmed   bool
	Tranche1Done  bool
	Tranche2Done  bool
	RunnerClosed  bool
	BELocked      bool
	TrailArmed    bool
	StopPrice     float64
	HasStop       bool
	LastPrice     float64
	HasLastPrice  bool
	TimeDecayDone bool
}

func NewPartialTracker(pos Position, now time.Time, cfg PartialTPConfig) *PartialTracker {
	base := NewTradeTracker(pos, now)
	plan := PlanPartialLots(pos.Lots, cfg)
	if cfg.UsesRMultiple() {
		plan = PlanPayFirstLots(pos.Lots, cfg)
	}
	return &PartialTracker{
		Ticket:        pos.Ticket,
		Symbol:        base.Symbol,
		Strategy:      base.Strategy,
		Timeframe:     base.Timeframe,
		Side:          pos.Type,
		OpenedAt:      base.OpenedAt,
		Plan:          plan,
		RemainingLots: plan.Original,
		OrigLotsSeen:  plan.Original,
		LotsAtPeak:    plan.Original,
		InitialSL:     pos.SL,
	}
}

// PartialDecision is one ladder action for a ticket.
type PartialDecision struct {
	Ticket        int64      `json:"ticket"`
	Symbol        string     `json:"symbol"`
	Strategy      string     `json:"strategy"`
	Action        ActionType `json:"action"`
	Reason        string     `json:"reason"`
	Volume        float64    `json:"volume"`
	RemainingLots float64    `json:"remaining_lots"`
	Price         float64    `json:"price"`
	StopPrice     float64    `json:"stop_price,omitempty"`
	CurrentPnLPct float64    `json:"current_pnl_pct"`
	PeakMFEPct    float64    `json:"peak_mfe_pct"`
	SplitMode     SplitMode  `json:"split_mode"`
	HeldMinutes   float64    `json:"held_minutes"`
}

// SwingContext carries recent confirmed M15/M30 swing pivots (0 = unknown).
type SwingContext struct {
	SwingHigh float64
	SwingLow  float64
	Price     float64
}

// ExitPriceFor returns the price the position would be closed at.
func ExitPriceFor(pos Position) float64 {
	if pos.CurrentPrice > 0 {
		return pos.CurrentPrice
	}
	if pos.Type == "BUY" && pos.Bid > 0 {
		return pos.Bid
	}
	if pos.Type == "SELL" && pos.Ask > 0 {
		return pos.Ask
	}
	if pos.Bid > 0 {
		return pos.Bid
	}
	return pos.Ask
}

func (pt *PartialTracker) priceToStop(side string, price, stop float64) bool {
	if side == "BUY" {
		return price <= stop
	}
	return price >= stop
}

func (pt *PartialTracker) betterStop(candidate float64) bool {
	if !pt.HasStop {
		return true
	}
	if pt.Side == "BUY" {
		return candidate > pt.StopPrice
	}
	return candidate < pt.StopPrice
}

// EvaluatePartialTP applies the partial take-profit ladder:
//   - >=0.03 lots: 1/3 at +5% (original SL kept), 1/3 at +8%, runner with BE floor + swing trail from +8%
//   - 0.02 lots: 0.01 at +5% (original SL kept), 0.01 runner with BE floor + swing trail from +8%
//   - 0.01 lots: no partial; BE lock + swing trail from +8%
//
// pnlPct is the position PnL expressed as % of the daily baseline, normalised to
// the ORIGINAL volume so partial closes do not distort the +5%/+8% thresholds.
// Every tranche is idempotent via Tranche1Done / Tranche2Done / RunnerClosed.
func EvaluatePartialTP(
	pos Position,
	pt *PartialTracker,
	baseline float64,
	now time.Time,
	swing SwingContext,
	thesisBroken bool,
	cfg Config,
) []PartialDecision {
	if baseline <= 0 || pt.RunnerClosed {
		return nil
	}
	if cfg.PartialTP.UsesRMultiple() {
		return evaluatePartialTPRMultiple(pos, pt, baseline, now, swing, thesisBroken, cfg)
	}
	pc := cfg.PartialTP
	beArm := pc.BEArmPct
	if beArm <= 0 {
		beArm = pc.TP2Pct
	}

	// Detect broker-side volume reduction (e.g. manual partial) and keep plan consistent.
	if pos.Lots > 0 && pos.Lots < pt.OrigLotsSeen-1e-9 && !cfg.ShadowMode {
		pt.RemainingLots = roundLots(math.Max(0, pt.RemainingLots-(pt.OrigLotsSeen-pos.Lots)))
	}
	if pos.Lots > 0 {
		pt.OrigLotsSeen = pos.Lots
	}

	scale := 1.0
	if pos.Lots > 0 && pt.Plan.Original > 0 && pos.Lots < pt.Plan.Original-1e-9 {
		scale = pt.Plan.Original / pos.Lots
	}
	pnlPct := (pos.Profit * scale / baseline) * 100.0
	if pnlPct > pt.PeakMFEPct {
		pt.PeakMFEPct = pnlPct
	}
	price := swing.Price
	if price <= 0 {
		price = ExitPriceFor(pos)
	}
	heldMin := now.Sub(pt.OpenedAt).Minutes()
	if heldMin < 0 {
		heldMin = 0
	}

	mk := func(action ActionType, reason string, vol float64) PartialDecision {
		return PartialDecision{
			Ticket: pt.Ticket, Symbol: pt.Symbol, Strategy: pt.Strategy,
			Action: action, Reason: reason, Volume: roundLots(vol),
			RemainingLots: roundLots(pt.RemainingLots), Price: price,
			StopPrice: pt.StopPrice, CurrentPnLPct: round4(pnlPct),
			PeakMFEPct: round4(pt.PeakMFEPct), SplitMode: pt.Plan.Mode,
			HeldMinutes: round4(heldMin),
		}
	}
	closeAll := func(reason string) []PartialDecision {
		pt.RunnerClosed = true
		d := mk(ActionClose, reason, pt.RemainingLots)
		pt.RemainingLots = 0
		return []PartialDecision{d}
	}

	var out []PartialDecision

	if thesisBroken {
		return closeAll("STRUCTURAL_THESIS_BREAK")
	}

	// 1. Tranche 1 at +5% (peak MFE). The original SL stays in place: the BE floor
	// is NOT moved here, so normal M15/M30 pullbacks do not choke the winner.
	if !pt.Tranche1Done && pt.PeakMFEPct >= pc.TP1Pct {
		pt.Tranche1Done = true
		if pt.Plan.Tranche1 >= pc.MinLot-1e-9 && pt.RemainingLots-pt.Plan.Tranche1 >= pc.MinLot-1e-9 {
			pt.RemainingLots = roundLots(pt.RemainingLots - pt.Plan.Tranche1)
			out = append(out, mk(ActionPartialClose, ReasonPartialTP1, pt.Plan.Tranche1))
		}
	}

	// 1b. Legacy behaviour only (BEArmPct < TP2Pct, e.g. 5): lock BE at tranche 1.
	if pt.Tranche1Done && beArm < pc.TP2Pct && pt.PeakMFEPct >= beArm {
		if !pt.BELocked && pos.OpenPrice > 0 {
			pt.BELocked = true
			be := pos.OpenPrice
			if pt.betterStop(be) {
				pt.StopPrice = be
				pt.HasStop = true
			}
			out = append(out, mk(ActionModifySLBE, ReasonBELock, pt.RemainingLots))
		}
	}

	// 2. Tranche 2 at +8%, then activate the breakeven floor and arm swing trailing
	// for the runner (all split modes: >=0.03, 0.02 and 0.01 lots).
	if pt.Tranche1Done && !pt.Tranche2Done && pt.PeakMFEPct >= pc.TP2Pct {
		pt.Tranche2Done = true
		if pt.Plan.Mode == SplitThree && pt.Plan.Tranche2 >= pc.MinLot-1e-9 &&
			pt.RemainingLots-pt.Plan.Tranche2 >= pc.MinLot-1e-9 {
			pt.RemainingLots = roundLots(pt.RemainingLots - pt.Plan.Tranche2)
			out = append(out, mk(ActionPartialClose, ReasonPartialTP2, pt.Plan.Tranche2))
		}
		pt.TrailArmed = true
	}
	if pt.Tranche2Done && !pt.BELocked && pos.OpenPrice > 0 && pt.PeakMFEPct >= beArm {
		pt.BELocked = true
		be := pos.OpenPrice
		if pt.betterStop(be) {
			pt.StopPrice = be
			pt.HasStop = true
		}
		out = append(out, mk(ActionModifySLBE, ReasonBELock, pt.RemainingLots))
	}

	// 3. Swing trailing for the runner once armed: ratchet only in favour.
	if pt.TrailArmed && price > 0 {
		buf := pc.SwingBufferPct
		if pt.Side == "BUY" && swing.SwingLow > 0 {
			cand := swing.SwingLow * (1 - buf)
			if cand < price && pt.betterStop(cand) {
				pt.StopPrice = cand
				pt.HasStop = true
				out = append(out, mk(ActionModifySLBE, ReasonRunnerTrail, pt.RemainingLots))
			}
		}
		if pt.Side == "SELL" && swing.SwingHigh > 0 {
			cand := swing.SwingHigh * (1 + buf)
			if cand > price && pt.betterStop(cand) {
				pt.StopPrice = cand
				pt.HasStop = true
				out = append(out, mk(ActionModifySLBE, ReasonRunnerTrail, pt.RemainingLots))
			}
		}
	}

	// 4. Runner / remainder exit when price crosses the protective stop.
	if pt.HasStop && price > 0 && pt.priceToStop(pt.Side, price, pt.StopPrice) {
		reason := ReasonRunnerExit
		if !pt.TrailArmed || (pt.BELocked && math.Abs(pt.StopPrice-pos.OpenPrice) < 1e-9) {
			reason = ReasonRunnerBE
		}
		res := closeAll(reason)
		res[0].StopPrice = pt.StopPrice
		return append(out, res...)
	}

	// 5. Sideways time-decay (unchanged behaviour) only if +5% never reached.
	if !pt.Tranche1Done {
		td := cfg.TimeDecay
		tightenMin, exitMin, minMFE := td.M15TightenMin, td.M15ExitMin, td.M15MinMFEPct
		switch pt.Timeframe {
		case "M30", "H1", "H4", "D1":
			tightenMin, exitMin, minMFE = td.M30H1TightenMin, td.M30H1ExitMin, td.M30H1MinMFEPct
		}
		if pt.PeakMFEPct < minMFE {
			if heldMin >= float64(exitMin) && pnlPct >= td.MaxExitLossPct {
				return append(out, closeAll(fmt.Sprintf("SIDEWAYS_TIME_DECAY_%s_EXIT", pt.Timeframe))...)
			}
			if heldMin >= float64(tightenMin) && !pt.TimeDecayDone {
				pt.TimeDecayDone = true
				out = append(out, mk(ActionModifySL, fmt.Sprintf("SIDEWAYS_TIME_DECAY_%s_TIGHTEN", pt.Timeframe), pt.RemainingLots))
			}
		}
	}
	return out
}

// ConfirmedSwing returns the most recent confirmed swing high and low from bars
// (pivot with n bars on each side). Only fully confirmed pivots are used.
func ConfirmedSwing(highs, lows []float64, n int) (swingHigh, swingLow float64) {
	if n < 1 {
		n = 2
	}
	for i := len(highs) - 1 - n; i >= n; i-- {
		ok := true
		for k := 1; k <= n; k++ {
			if !(highs[i] > highs[i-k] && highs[i] >= highs[i+k]) {
				ok = false
				break
			}
		}
		if ok {
			swingHigh = highs[i]
			break
		}
	}
	for i := len(lows) - 1 - n; i >= n; i-- {
		ok := true
		for k := 1; k <= n; k++ {
			if !(lows[i] < lows[i-k] && lows[i] <= lows[i+k]) {
				ok = false
				break
			}
		}
		if ok {
			swingLow = lows[i]
			break
		}
	}
	return swingHigh, swingLow
}

// ComputeInitialRUSD derives 1R in account currency from entry/SL/lots/contract.
// Fallback when SL is missing or already on the profit side: FallbackRPct of baseline.
// Result is clamped to max(RFloorUSD, baseline * RFloorBasePct/100).
func ComputeInitialRUSD(pos Position, baseline float64, cfg PartialTPConfig) float64 {
	fallbackPct := cfg.FallbackRPct
	if fallbackPct <= 0 {
		fallbackPct = 1.0
	}
	floorUSD := cfg.RFloorUSD
	if floorUSD <= 0 {
		floorUSD = 5.0
	}
	floorPct := cfg.RFloorBasePct
	if floorPct <= 0 {
		floorPct = 0.25
	}
	floor := math.Max(floorUSD, baseline*floorPct/100.0)

	r := 0.0
	sl := pos.SL
	if sl > 0 && pos.OpenPrice > 0 && pos.Lots > 0 && !slOnProfitSide(pos) {
		r = math.Abs(pos.OpenPrice-sl) * pos.Lots * GuardContractSize(pos.Symbol)
	}
	if r <= 0 {
		r = baseline * fallbackPct / 100.0
	}
	if r < floor {
		r = floor
	}
	return r
}

func slOnProfitSide(pos Position) bool {
	if pos.SL <= 0 || pos.OpenPrice <= 0 {
		return false
	}
	if pos.Type == "BUY" {
		return pos.SL >= pos.OpenPrice
	}
	return pos.SL <= pos.OpenPrice
}

func spreadOffset(pos Position) float64 {
	if pos.Ask > 0 && pos.Bid > 0 && pos.Ask >= pos.Bid {
		return pos.Ask - pos.Bid
	}
	return 0
}

func breakEvenStop(pos Position) float64 {
	off := spreadOffset(pos)
	if pos.Type == "BUY" {
		return pos.OpenPrice + off
	}
	return pos.OpenPrice - off
}

// breakEvenStopR locks SL at entry +/- max(spread, bufferR). Default buffer is +0.05R.
func breakEvenStopR(pos Position, initialR, origLots, bufferR float64) float64 {
	if bufferR <= 0 {
		bufferR = 0.05
	}
	rStop := rMultipleStop(pos, initialR, origLots, bufferR)
	spreadStop := breakEvenStop(pos)
	if pos.Type == "BUY" {
		if spreadStop > rStop {
			return spreadStop
		}
		return rStop
	}
	if spreadStop > 0 && spreadStop < rStop {
		return spreadStop
	}
	return rStop
}

func rMultipleStop(pos Position, initialR, origLots, r float64) float64 {
	cs := GuardContractSize(pos.Symbol)
	if origLots <= 0 || cs <= 0 || initialR <= 0 {
		return pos.OpenPrice
	}
	dist := (initialR * r) / (origLots * cs)
	if pos.Type == "BUY" {
		return pos.OpenPrice + dist
	}
	return pos.OpenPrice - dist
}

func ensureInitialR(pos Position, pt *PartialTracker, baseline float64, cfg PartialTPConfig) {
	if pt.InitialRUSD > 0 {
		return
	}
	if pt.InitialSL == 0 && pos.SL > 0 {
		pt.InitialSL = pos.SL
	}
	snap := pos
	if pt.InitialSL > 0 {
		snap.SL = pt.InitialSL
	}
	if pt.Plan.Original > 0 {
		snap.Lots = pt.Plan.Original
	}
	pt.InitialRUSD = ComputeInitialRUSD(snap, baseline, cfg)
}

func evaluatePartialTPRMultiple(
	pos Position,
	pt *PartialTracker,
	baseline float64,
	now time.Time,
	swing SwingContext,
	thesisBroken bool,
	cfg Config,
) []PartialDecision {
	pc := cfg.PartialTP
	tp1 := pc.TP1R
	if tp1 <= 0 {
		tp1 = 0.8
	}
	tp2 := pc.TP2R
	if tp2 <= 0 {
		tp2 = 1.3
	}
	floorR := pc.FloorR
	if floorR <= 0 {
		floorR = 1.0
	}
	beBuffer := pc.BEBufferR
	if beBuffer <= 0 {
		beBuffer = 0.05
	}
	trailR := pc.RunnerTrailR
	if trailR <= 0 {
		trailR = 0.75
	}

	ensureInitialR(pos, pt, baseline, pc)

	prevLots := pt.OrigLotsSeen
	if pos.Lots > 0 && pos.Lots < pt.OrigLotsSeen-1e-9 && !cfg.ShadowMode {
		pt.RemainingLots = roundLots(math.Max(0, pt.RemainingLots-(pt.OrigLotsSeen-pos.Lots)))
	}
	if pos.Lots > 0 {
		pt.OrigLotsSeen = pos.Lots
	}
	// Rescale remaining-lot MFE after a volume reduction so peak-giveback
	// does not fire solely because the broker reported a smaller lot.
	if prevLots > 0 && pos.Lots > 0 && pos.Lots < prevLots-1e-9 && pt.PeakProfitUSD > 0 {
		if pt.LotsAtPeak <= 0 || pos.Lots < pt.LotsAtPeak-1e-9 {
			base := pt.LotsAtPeak
			if base <= 0 {
				base = prevLots
			}
			pt.PeakProfitUSD = pt.PeakProfitUSD * (pos.Lots / base)
			pt.LotsAtPeak = pos.Lots
			pt.GivebackHits = 0
		}
	}

	scale := 1.0
	if pos.Lots > 0 && pt.Plan.Original > 0 && pos.Lots < pt.Plan.Original-1e-9 {
		scale = pt.Plan.Original / pos.Lots
	}
	equivProfit := pos.Profit * scale
	pnlPct := (equivProfit / baseline) * 100.0
	if pnlPct > pt.PeakMFEPct {
		pt.PeakMFEPct = pnlPct
	}
	rNow := 0.0
	if pt.InitialRUSD > 0 {
		rNow = equivProfit / pt.InitialRUSD
	}
	if rNow > pt.PeakR {
		pt.PeakR = rNow
	}
	if pos.Profit > pt.PeakProfitUSD {
		pt.PeakProfitUSD = pos.Profit
		if pos.Lots > 0 {
			pt.LotsAtPeak = pos.Lots
		}
	}

	price := swing.Price
	if price <= 0 {
		price = ExitPriceFor(pos)
	}
	heldMin := now.Sub(pt.OpenedAt).Minutes()
	if heldMin < 0 {
		heldMin = 0
	}

	mk := func(action ActionType, reason string, vol float64) PartialDecision {
		return PartialDecision{
			Ticket: pt.Ticket, Symbol: pt.Symbol, Strategy: pt.Strategy,
			Action: action, Reason: reason, Volume: roundLots(vol),
			RemainingLots: roundLots(pt.RemainingLots), Price: price,
			StopPrice: pt.StopPrice, CurrentPnLPct: round4(pnlPct),
			PeakMFEPct: round4(pt.PeakMFEPct), SplitMode: pt.Plan.Mode,
			HeldMinutes: round4(heldMin),
		}
	}
	closeAll := func(reason string) []PartialDecision {
		pt.RunnerClosed = true
		d := mk(ActionClose, reason, pt.RemainingLots)
		pt.RemainingLots = 0
		return []PartialDecision{d}
	}

	var out []PartialDecision

	if thesisBroken {
		return closeAll("STRUCTURAL_THESIS_BREAK")
	}

	// 1. Tranche 1 at +0.8R: close 40% of original, then BE +0.05R.
	if !pt.Tranche1Done && pt.PeakR >= tp1 {
		pt.Tranche1Done = true
		if pt.Plan.Tranche1 >= pc.MinLot-1e-9 && pt.RemainingLots-pt.Plan.Tranche1 >= pc.MinLot-1e-9 {
			pt.RemainingLots = roundLots(pt.RemainingLots - pt.Plan.Tranche1)
			out = append(out, mk(ActionPartialClose, ReasonPartialTP1R, pt.Plan.Tranche1))
		}
	}
	if pt.Tranche1Done && !pt.BELocked && pos.OpenPrice > 0 {
		pt.BELocked = true
		be := breakEvenStopR(pos, pt.InitialRUSD, pt.Plan.Original, beBuffer)
		if pt.betterStop(be) {
			pt.StopPrice = be
			pt.HasStop = true
		}
		out = append(out, mk(ActionModifySLBE, ReasonBELockR, pt.RemainingLots))
	}

	// 2. Tranche 2 at +1.3R: close another 30% of original, floor +1.0R, arm runner trail.
	if pt.Tranche1Done && !pt.Tranche2Done && pt.PeakR >= tp2 {
		pt.Tranche2Done = true
		if pt.Plan.Mode == SplitThree && pt.Plan.Tranche2 >= pc.MinLot-1e-9 &&
			pt.RemainingLots-pt.Plan.Tranche2 >= pc.MinLot-1e-9 {
			pt.RemainingLots = roundLots(pt.RemainingLots - pt.Plan.Tranche2)
			out = append(out, mk(ActionPartialClose, ReasonPartialTP2R, pt.Plan.Tranche2))
		}
		pt.TrailArmed = true
		pt.FloorRArmed = true
		floorStop := rMultipleStop(pos, pt.InitialRUSD, pt.Plan.Original, floorR)
		if pt.betterStop(floorStop) {
			pt.StopPrice = floorStop
			pt.HasStop = true
			out = append(out, mk(ActionModifySLBE, ReasonFloor1R, pt.RemainingLots))
		}
	}
	// Runner trail also arms if floating profit reaches +1.5R before tranche 2 flags settle.
	if !pt.TrailArmed && pt.PeakR >= 1.5 {
		pt.TrailArmed = true
		pt.FloorRArmed = true
		floorStop := rMultipleStop(pos, pt.InitialRUSD, pt.Plan.Original, floorR)
		if pt.betterStop(floorStop) {
			pt.StopPrice = floorStop
			pt.HasStop = true
			out = append(out, mk(ActionModifySLBE, ReasonFloor1R, pt.RemainingLots))
		}
	}

	// 3. Runner trail: ratchet SL to max(+1.0R, peakR-0.75R), then optional swing trail.
	// Hard TP stays on the broker order (strategy 6.0R); this path never caps at 1.5R.
	if pt.TrailArmed && pt.InitialRUSD > 0 && pt.Plan.Original > 0 {
		lockR := pt.PeakR - trailR
		if lockR < floorR {
			lockR = floorR
		}
		cand := rMultipleStop(pos, pt.InitialRUSD, pt.Plan.Original, lockR)
		if price <= 0 || (pt.Side == "BUY" && cand < price) || (pt.Side == "SELL" && cand > price) {
			if pt.betterStop(cand) {
				pt.StopPrice = cand
				pt.HasStop = true
				out = append(out, mk(ActionModifySLBE, ReasonRunnerTrail, pt.RemainingLots))
			}
		}
	}
	if pt.TrailArmed && price > 0 {
		buf := pc.SwingBufferPct
		if pt.Side == "BUY" && swing.SwingLow > 0 {
			cand := swing.SwingLow * (1 - buf)
			if cand < price && pt.betterStop(cand) {
				pt.StopPrice = cand
				pt.HasStop = true
				out = append(out, mk(ActionModifySLBE, ReasonRunnerTrail, pt.RemainingLots))
			}
		}
		if pt.Side == "SELL" && swing.SwingHigh > 0 {
			cand := swing.SwingHigh * (1 + buf)
			if cand > price && pt.betterStop(cand) {
				pt.StopPrice = cand
				pt.HasStop = true
				out = append(out, mk(ActionModifySLBE, ReasonRunnerTrail, pt.RemainingLots))
			}
		}
	}

	// 4. Runner / remainder exit when price crosses the protective stop.
	if pt.HasStop && price > 0 && pt.priceToStop(pt.Side, price, pt.StopPrice) {
		reason := ReasonRunnerExit
		if !pt.TrailArmed || (pt.BELocked && math.Abs(pt.StopPrice-pos.OpenPrice) <= spreadOffset(pos)+1e-9) {
			reason = ReasonRunnerBER
		}
		if pt.FloorRArmed && pt.TrailArmed {
			reason = ReasonRunnerExit
		}
		res := closeAll(reason)
		res[0].StopPrice = pt.StopPrice
		return append(out, res...)
	}

	// 5. Sideways time-decay only if tranche 1 never reached.
	if !pt.Tranche1Done {
		td := cfg.TimeDecay
		tightenMin, exitMin, minMFE := td.M15TightenMin, td.M15ExitMin, td.M15MinMFEPct
		switch pt.Timeframe {
		case "M30", "H1", "H4", "D1":
			tightenMin, exitMin, minMFE = td.M30H1TightenMin, td.M30H1ExitMin, td.M30H1MinMFEPct
		}
		if pt.PeakMFEPct < minMFE {
			if heldMin >= float64(exitMin) && pnlPct >= td.MaxExitLossPct {
				return append(out, closeAll(fmt.Sprintf("SIDEWAYS_TIME_DECAY_%s_EXIT", pt.Timeframe))...)
			}
			if heldMin >= float64(tightenMin) && !pt.TimeDecayDone {
				pt.TimeDecayDone = true
				out = append(out, mk(ActionModifySL, fmt.Sprintf("SIDEWAYS_TIME_DECAY_%s_TIGHTEN", pt.Timeframe), pt.RemainingLots))
			}
		}
	}
	return out
}
