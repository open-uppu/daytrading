package guard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func rMultipleCfg() Config {
	cfg := DefaultConfig()
	cfg.PartialTP.Mode = PartialTPModeRMultiple
	cfg.PeakGiveback.Enabled = true
	cfg.PortfolioPeak.Enabled = true
	return cfg
}

func xauPos(ticket int64, lots, entry, sl, profit, price float64) Position {
	return Position{
		Ticket: ticket, Symbol: "XAUUSDc", Type: "BUY", Lots: lots,
		OpenPrice: entry, SL: sl, Profit: profit, CurrentPrice: price,
		Bid: price, Ask: price + 0.25, Magic: 888999,
	}
}

func TestDefaultPartialTPModeIsRMultiple(t *testing.T) {
	if DefaultPartialTPConfig().Mode != PartialTPModeRMultiple {
		t.Fatalf("default partial TP mode must be r_multiple")
	}
	if !DefaultPeakGivebackConfig().Enabled {
		t.Fatalf("peak giveback must be enabled by default")
	}
	if DefaultConfig().PartialTP.TP1R != 0.8 || DefaultConfig().PartialTP.TP2R != 1.3 {
		t.Fatalf("default R thresholds wrong: %+v", DefaultConfig().PartialTP)
	}
	if DefaultConfig().PollInterval != 150*time.Millisecond {
		t.Fatalf("default poll interval must be 150ms, got %s", DefaultConfig().PollInterval)
	}
	if DefaultPeakGivebackConfig().DebouncePolls != 15 {
		t.Fatalf("per-position peak debounce must default to 15, got %d", DefaultPeakGivebackConfig().DebouncePolls)
	}
	if DefaultPortfolioPeakConfig().DebouncePolls != 15 {
		t.Fatalf("portfolio peak debounce must default to 15, got %d", DefaultPortfolioPeakConfig().DebouncePolls)
	}
	if DefaultPortfolioPeakConfig().ArmPct != 3.0 {
		t.Fatalf("portfolio arm pct must default to 3.0, got %.2f", DefaultPortfolioPeakConfig().ArmPct)
	}
	if DefaultPeakGivebackConfig().ArmRFrac != 0.65 {
		t.Fatalf("peak arm R frac must default to 0.65, got %.2f", DefaultPeakGivebackConfig().ArmRFrac)
	}
	if DefaultConfig().TimeDecay.M15TightenMin != 180 || DefaultConfig().TimeDecay.M15ExitMin != 240 {
		t.Fatalf("M15 time-decay defaults must be 180/240, got %d/%d", DefaultConfig().TimeDecay.M15TightenMin, DefaultConfig().TimeDecay.M15ExitMin)
	}
}

func TestComputeInitialRUSDAndFallbacks(t *testing.T) {
	cfg := DefaultPartialTPConfig()
	baseline := 3796.21

	// 0.06 lot XAU, $10 SL distance: 10 * 0.06 * 100 = 60 USC
	pos := xauPos(1, 0.06, 3600, 3590, 0, 3600)
	r := ComputeInitialRUSD(pos, baseline, cfg)
	if !approx(r, 60) {
		t.Fatalf("expected 1R=60, got %.4f", r)
	}

	// 0.02 lot: 10 * 0.02 * 100 = 20 USC
	pos.Lots = 0.02
	r = ComputeInitialRUSD(pos, baseline, cfg)
	if !approx(r, 20) {
		t.Fatalf("expected 1R=20, got %.4f", r)
	}

	// SL == 0 -> fallback 1% of baseline
	pos.SL = 0
	r = ComputeInitialRUSD(pos, baseline, cfg)
	want := baseline * 0.01
	if !approx(r, want) {
		t.Fatalf("SL==0 fallback want %.4f got %.4f", want, r)
	}

	// SL already on profit side of BUY entry -> fallback
	pos.SL = 3610
	r = ComputeInitialRUSD(pos, baseline, cfg)
	if !approx(r, want) {
		t.Fatalf("profit-side SL fallback want %.4f got %.4f", want, r)
	}

	// Tiny SL noise clamped to max(5, baseline*0.0025)
	pos.Lots = 0.02
	pos.SL = 3599.9 // 0.10 * 0.02 * 100 = 0.20 USC
	r = ComputeInitialRUSD(pos, baseline, cfg)
	floor := baseline * 0.0025
	if floor < 5 {
		floor = 5
	}
	if !approx(r, floor) {
		t.Fatalf("expected floor clamp %.4f, got %.4f", floor, r)
	}

	// BTC contract size 1.0: $50 SL * 0.02 lot * 1 = 1.0, then floor
	btc := Position{Symbol: "BTCUSDc", Type: "SELL", Lots: 0.02, OpenPrice: 90000, SL: 90050}
	r = ComputeInitialRUSD(btc, baseline, cfg)
	if r < floor-1e-9 {
		t.Fatalf("BTC tiny R should clamp to floor, got %.4f", r)
	}
	btc.Lots = 0.06
	btc.SL = 91000 // 1000 * 0.06 * 1 = 60
	r = ComputeInitialRUSD(btc, baseline, cfg)
	if !approx(r, 60) {
		t.Fatalf("BTC 1R want 60 got %.4f", r)
	}
}

func TestRMultipleLadder006And002(t *testing.T) {
	cfg := rMultipleCfg()
	baseline := 3796.21
	t0 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)

	// 0.06 lot, 1R=60. +0.8R=48 -> close 40% floored to 0.02 + BE. +1.3R=78 -> close 30% floored to 0.01 + 1R floor + trail.
	pos := xauPos(11, 0.06, 3600, 3590, 0, 3600)
	pt := NewPartialTracker(pos, t0, cfg.PartialTP)
	pos.Profit, pos.CurrentPrice = 48, 3608
	ds := EvaluatePartialTP(pos, pt, baseline, t0.Add(time.Minute), SwingContext{Price: 3608}, false, cfg)
	if countReason(ds, ReasonPartialTP1R) != 1 || countReason(ds, ReasonBELockR) != 1 {
		t.Fatalf("0.06 +0.8R expected tranche1+BE, got %+v", ds)
	}
	if !pt.Tranche1Done || !pt.BELocked || !approx(pt.RemainingLots, 0.04) {
		t.Fatalf("0.06 after TP1 tracker=%+v", pt)
	}
	if pt.StopPrice < 3600 {
		t.Fatalf("BE floor should be at/above entry, got %.4f", pt.StopPrice)
	}

	pos.Lots = 0.04
	pos.Profit, pos.CurrentPrice = 52, 3613 // remaining; scaled 78 = 1.3R
	ds = EvaluatePartialTP(pos, pt, baseline, t0.Add(2*time.Minute), SwingContext{Price: 3613, SwingLow: 3611}, false, cfg)
	if countReason(ds, ReasonPartialTP2R) != 1 {
		t.Fatalf("0.06 +1.3R expected tranche2, got %+v", ds)
	}
	if !pt.Tranche2Done || !pt.TrailArmed || !pt.FloorRArmed || !approx(pt.RemainingLots, 0.03) {
		t.Fatalf("0.06 after TP2 tracker=%+v", pt)
	}
	// +1.0R floor: dist = 60 / (0.06*100) = 10 -> stop 3610
	if pt.StopPrice < 3609.9 {
		t.Fatalf("expected +1.0R floor near 3610, got %.4f", pt.StopPrice)
	}

	// 0.02 lot: 1R=20. +0.8R=16 -> close 0.01 + BE. +1.3R=26 -> no second partial, floor+trail.
	pos2 := xauPos(12, 0.02, 3600, 3590, 16, 3608)
	pt2 := NewPartialTracker(pos2, t0, cfg.PartialTP)
	ds = EvaluatePartialTP(pos2, pt2, baseline, t0.Add(time.Minute), SwingContext{Price: 3608}, false, cfg)
	if countReason(ds, ReasonPartialTP1R) != 1 || countReason(ds, ReasonBELockR) != 1 {
		t.Fatalf("0.02 +0.8R expected one partial + BE, got %+v", ds)
	}
	if pt2.Plan.Mode != SplitTwo || !approx(pt2.RemainingLots, 0.01) {
		t.Fatalf("0.02 plan/remaining wrong: %+v rem=%.2f", pt2.Plan, pt2.RemainingLots)
	}
	pos2.Lots = 0.01
	pos2.Profit, pos2.CurrentPrice = 13, 3613 // scaled 26 = 1.3R
	ds = EvaluatePartialTP(pos2, pt2, baseline, t0.Add(2*time.Minute), SwingContext{Price: 3613, SwingLow: 3611}, false, cfg)
	if countReason(ds, ReasonPartialTP2R) != 0 {
		t.Fatalf("0.02 must not fire a second partial, got %+v", ds)
	}
	if !pt2.Tranche2Done || !pt2.TrailArmed || !pt2.FloorRArmed {
		t.Fatalf("0.02 should arm +1R floor and trail at 1.3R: %+v", pt2)
	}
}

func TestPeakGivebackLockRatiosAndDebounce(t *testing.T) {
	cfg := rMultipleCfg()
	baseline := 3796.21
	t0 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)

	need := cfg.PeakGiveback.DebouncePolls
	if need < 1 {
		need = 15
	}

	// 1R = 20 on 0.02 lot. Arm = max(floor 13.29, 0.65*20=13) = 13.29
	pos := xauPos(21, 0.02, 3600, 3590, 0, 3600)
	pt := NewPartialTracker(pos, t0, cfg.PartialTP)
	ensureInitialR(pos, pt, baseline, cfg.PartialTP)

	// Peak 36 (>= arm 13.29, < 2R=40) -> 55% lock = 19.8
	pos.Profit = 36
	if d := EvaluatePeakGiveback(pos, pt, baseline, cfg); d != nil {
		t.Fatalf("peak update must not close: %+v", d)
	}
	pos.Profit = 19.8
	if d := EvaluatePeakGiveback(pos, pt, baseline, cfg); d != nil {
		t.Fatalf("1-poll dip must not close: %+v", d)
	}
	pos.Profit = 30 // recover above 55% lock
	if d := EvaluatePeakGiveback(pos, pt, baseline, cfg); d != nil {
		t.Fatalf("recovery must reset debounce: %+v", d)
	}
	if pt.GivebackHits != 0 {
		t.Fatalf("debounce counter should reset on recovery, got %d", pt.GivebackHits)
	}
	pos.Profit = 19.8
	for i := 1; i < need; i++ {
		if d := EvaluatePeakGiveback(pos, pt, baseline, cfg); d != nil {
			t.Fatalf("%d consecutive <2R 55%% polls must not close: %+v", i, d)
		}
	}
	d := EvaluatePeakGiveback(pos, pt, baseline, cfg)
	if d == nil || d.Reason != ReasonPeakGiveback || d.Action != ActionClose {
		t.Fatalf("%d consecutive <2R 55%% polls must close, got %+v", need, d)
	}

	// >= 2R uses 65% lock. 1R=60 on 0.06, peak 130 >= 120, lock=84.5
	pos = xauPos(22, 0.06, 3600, 3590, 0, 3600)
	pt = NewPartialTracker(pos, t0, cfg.PartialTP)
	ensureInitialR(pos, pt, baseline, cfg.PartialTP)
	pos.Profit = 130
	_ = EvaluatePeakGiveback(pos, pt, baseline, cfg)
	pos.Profit = 84.5
	for i := 1; i < need; i++ {
		if d := EvaluatePeakGiveback(pos, pt, baseline, cfg); d != nil {
			t.Fatalf("%d polls at >=2R 65%% lock must not close: %+v", i, d)
		}
	}
	d = EvaluatePeakGiveback(pos, pt, baseline, cfg)
	if d == nil || d.Reason != ReasonPeakGiveback {
		t.Fatalf("%d polls at >=2R 65%% lock must close, got %+v", need, d)
	}

	// >=2R uses the tighter 65% lock (84.5), not the loose 55% lock (71.5).
	// 80 USC is above 71.5 but at/below 84.5, so the tight lock must close.
	pos = xauPos(23, 0.06, 3600, 3590, 0, 3600)
	pt = NewPartialTracker(pos, t0, cfg.PartialTP)
	ensureInitialR(pos, pt, baseline, cfg.PartialTP)
	pos.Profit = 130
	_ = EvaluatePeakGiveback(pos, pt, baseline, cfg)
	pos.Profit = 90 // above 65% lock 84.5 -> hold
	_ = EvaluatePeakGiveback(pos, pt, baseline, cfg)
	if d := EvaluatePeakGiveback(pos, pt, baseline, cfg); d != nil {
		t.Fatalf("90 USC is above 65%% of 130, must not close: %+v", d)
	}
	pos.Profit = 80
	for i := 1; i < need; i++ {
		if d := EvaluatePeakGiveback(pos, pt, baseline, cfg); d != nil {
			t.Fatalf("%d polls at 80 USC must not close: %+v", i, d)
		}
	}
	if d := EvaluatePeakGiveback(pos, pt, baseline, cfg); d == nil || d.Reason != ReasonPeakGiveback {
		t.Fatalf("80 USC is <= 65%% of 130 and > 55%%, tight lock must close on poll %d: %+v", need, d)
	}
}

func TestPeakGivebackNoFalseTriggerAfterPartialLotCut(t *testing.T) {
	cfg := rMultipleCfg()
	baseline := 3796.21
	t0 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	pos := xauPos(31, 0.06, 3600, 3590, 90, 3615) // +1.5R
	pt := NewPartialTracker(pos, t0, cfg.PartialTP)
	_ = EvaluatePartialTP(pos, pt, baseline, t0.Add(time.Minute), SwingContext{Price: 3615}, false, cfg)
	if !pt.Tranche1Done {
		t.Fatalf("expected tranche1")
	}
	// Broker now shows 0.04 lots and ~2/3 of the profit. Without rescale,
	// 48 <= 0.55*90=49.5 would look like a 45% giveback.
	pt.PeakProfitUSD = 90
	pt.LotsAtPeak = 0.06
	RescalePeakAfterPartial(pt, 0.04)
	if pt.PeakProfitUSD < 59.9 || pt.PeakProfitUSD > 60.1 {
		t.Fatalf("peak should rescale 90*(0.04/0.06)=60, got %.4f", pt.PeakProfitUSD)
	}
	pos.Lots = 0.04
	pos.Profit = 48
	if d := EvaluatePeakGiveback(pos, pt, baseline, cfg); d != nil {
		t.Fatalf("must not close immediately after partial rescale: %+v", d)
	}
	if d := EvaluatePeakGiveback(pos, pt, baseline, cfg); d != nil {
		t.Fatalf("48/60=0.80 is above 0.55 lock, second poll must also hold: %+v", d)
	}
}

func TestPortfolioPeakGivebackClosesOnlyWinners(t *testing.T) {
	cfg := rMultipleCfg()
	baseline := 3796.21
	tr := &PortfolioPeakTracker{}
	need := cfg.PortfolioPeak.DebouncePolls
	if need < 1 {
		need = 15
	}

	// Peak must clear 3.0% of baseline (~113.89). Use +160 then retrace to +88 (=0.55*160).
	bookPeak := []Position{
		{Ticket: 1, Symbol: "XAUUSDc", Type: "BUY", OpenPrice: 3600, SL: 3590, Profit: 50, Lots: 0.02},
		{Ticket: 2, Symbol: "XAUUSDc", Type: "BUY", OpenPrice: 3600, SL: 3590, Profit: 40, Lots: 0.02},
		{Ticket: 3, Symbol: "BTCUSDc", Type: "BUY", OpenPrice: 90000, SL: 89900, Profit: 40, Lots: 0.02},
		{Ticket: 4, Symbol: "BTCUSDc", Type: "BUY", OpenPrice: 90000, SL: 89900, Profit: 30, Lots: 0.02},
		{Ticket: 5, Symbol: "XAUUSDc", Type: "BUY", OpenPrice: 3600, SL: 3590, Profit: 0, Lots: 0.02},
	}
	if tickets, fired := EvaluatePortfolioPeakGiveback(bookPeak, tr, baseline, cfg, nil); fired || tickets != nil {
		t.Fatalf("first observation must adopt without firing: tickets=%v fired=%v peak=%.2f", tickets, fired, tr.PeakFloatingUSD)
	}
	if tickets, fired := EvaluatePortfolioPeakGiveback(bookPeak, tr, baseline, cfg, nil); fired || tickets != nil {
		t.Fatalf("arming peak must not fire: tickets=%v fired=%v peak=%.2f", tickets, fired, tr.PeakFloatingUSD)
	}
	if tr.PeakFloatingUSD < 159.9 {
		t.Fatalf("expected portfolio peak ~160, got %.2f", tr.PeakFloatingUSD)
	}

	retrace := []Position{
		{Ticket: 1, Symbol: "XAUUSDc", Type: "BUY", OpenPrice: 3600, SL: 3590, Profit: 28, Lots: 0.02},
		{Ticket: 2, Symbol: "XAUUSDc", Type: "BUY", OpenPrice: 3600, SL: 3590, Profit: 24, Lots: 0.02},
		{Ticket: 3, Symbol: "BTCUSDc", Type: "BUY", OpenPrice: 90000, SL: 89900, Profit: 24, Lots: 0.02},
		{Ticket: 4, Symbol: "BTCUSDc", Type: "BUY", OpenPrice: 90000, SL: 89900, Profit: 20, Lots: 0.02},
		{Ticket: 5, Symbol: "XAUUSDc", Type: "BUY", OpenPrice: 3600, SL: 3590, Profit: -8, Lots: 0.02},
	}
	// 28+24+24+20-8 = 88 = 0.55*160. Each winner is >= 0.5R (XAU 1R=20, BTC 1R=2).
	for i := 1; i < need; i++ {
		if tickets, fired := EvaluatePortfolioPeakGiveback(retrace, tr, baseline, cfg, nil); fired || tickets != nil {
			t.Fatalf("%d-poll dip to 88 must not fire: %v %v hits=%d", i, tickets, fired, tr.GivebackHits)
		}
	}
	tickets, fired := EvaluatePortfolioPeakGiveback(retrace, tr, baseline, cfg, nil)
	if !fired {
		t.Fatalf("%d consecutive polls at 88 must fire portfolio lock", need)
	}
	got := map[int64]bool{}
	for _, id := range tickets {
		got[id] = true
	}
	for _, id := range []int64{1, 2, 3, 4} {
		if !got[id] {
			t.Fatalf("expected profitable ticket %d in close list %v", id, tickets)
		}
	}
	if got[5] {
		t.Fatalf("losing ticket 5 must not be closed by portfolio profit-lock: %v", tickets)
	}
	if tr.PeakFloatingUSD != 0 || tr.GivebackHits != 0 {
		t.Fatalf("peak and debounce must reset after lock, got peak=%.2f hits=%d", tr.PeakFloatingUSD, tr.GivebackHits)
	}

	// total floating <= 0 resets peak
	tr.PeakFloatingUSD = 80
	tr.GivebackHits = 1
	tr.TicketSignature = "9"
	_, _ = EvaluatePortfolioPeakGiveback([]Position{{Ticket: 9, Profit: -3}}, tr, baseline, cfg, nil)
	if tr.PeakFloatingUSD != 0 || tr.GivebackHits != 0 {
		t.Fatalf("floating <= 0 must reset peak")
	}
	tr.PeakFloatingUSD = 80
	_, _ = EvaluatePortfolioPeakGiveback(nil, tr, baseline, cfg, nil)
	if tr.PeakFloatingUSD != 0 {
		t.Fatalf("zero positions must reset peak")
	}
}

func TestPartialTPStatePersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	store := NewPartialStateStore(dir)
	cfg := rMultipleCfg()
	t0 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	pos := xauPos(77, 0.06, 3600, 3590, 90, 3615)
	pt := NewPartialTracker(pos, t0, cfg.PartialTP)
	_ = EvaluatePartialTP(pos, pt, 3796.21, t0.Add(time.Minute), SwingContext{Price: 3615}, false, cfg)
	pt.PeakProfitUSD = 90
	if err := store.SaveTicket(pt); err != nil {
		t.Fatalf("SaveTicket: %v", err)
	}
	if err := store.SavePortfolio(80, 1); err != nil {
		t.Fatalf("SavePortfolio: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "partial_tp_state.json"))
	if err != nil {
		t.Fatalf("state file missing: %v", err)
	}
	var parsed PartialTPStateFile
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("state file is not valid JSON: %v", err)
	}

	reloaded := NewPartialStateStore(dir)
	st, ok := reloaded.Ticket(77)
	if !ok {
		t.Fatalf("ticket 77 missing after reload")
	}
	if st.InitialRUSD < 59.9 || st.PeakProfitUSD < 89.9 {
		t.Fatalf("reloaded ticket state wrong: %+v", st)
	}
	peak, hits := reloaded.Portfolio()
	if peak != 80 || hits != 1 {
		t.Fatalf("reloaded portfolio peak/hits = %.2f/%d", peak, hits)
	}

	pt2 := NewPartialTracker(pos, t0, cfg.PartialTP)
	pt2.ApplySaved(st)
	if !approx(pt2.InitialRUSD, st.InitialRUSD) || !approx(pt2.PeakProfitUSD, 90) || !pt2.Tranche1Done {
		t.Fatalf("ApplySaved failed: %+v", pt2)
	}
}

func TestLoadConfigProfitLockEnv(t *testing.T) {
	t.Setenv("PARTIAL_TP_MODE", "account_pct")
	t.Setenv("PARTIAL_TP1_R", "1.7")
	t.Setenv("PARTIAL_TP2_R", "2.8")
	t.Setenv("PEAK_GIVEBACK_ENABLED", "false")
	t.Setenv("PORTFOLIO_PEAK_ARM_PCT", "2.0")
	t.Setenv("PORTFOLIO_PEAK_LOCK_RATIO", "0.50")
	t.Setenv("GUARD_POLL_MS", "150")
	t.Setenv("PEAK_GIVEBACK_DEBOUNCE_POLLS", "3")
	cfg := LoadConfigFromEnv()
	if cfg.PartialTP.Mode != PartialTPModeAccountPct {
		t.Fatalf("mode=%s", cfg.PartialTP.Mode)
	}
	if cfg.PartialTP.TP1R != 1.7 || cfg.PartialTP.TP2R != 2.8 {
		t.Fatalf("R overrides %+v", cfg.PartialTP)
	}
	if cfg.PeakGiveback.Enabled {
		t.Fatalf("PEAK_GIVEBACK_ENABLED=false should disable")
	}
	if cfg.PortfolioPeak.ArmPct != 2.0 || cfg.PortfolioPeak.LockRatio != 0.50 {
		t.Fatalf("portfolio env %+v", cfg.PortfolioPeak)
	}
	if cfg.PollInterval != 150*time.Millisecond {
		t.Fatalf("GUARD_POLL_MS=150 should set interval, got %s", cfg.PollInterval)
	}
	if cfg.PeakGiveback.DebouncePolls != 3 {
		t.Fatalf("PEAK_GIVEBACK_DEBOUNCE_POLLS=3 should set debounce, got %d", cfg.PeakGiveback.DebouncePolls)
	}
	if cfg.PortfolioPeak.DebouncePolls != 15 {
		t.Fatalf("portfolio debounce must default to 15 without env override, got %d", cfg.PortfolioPeak.DebouncePolls)
	}
	t.Setenv("PORTFOLIO_PEAK_DEBOUNCE_POLLS", "15")
	t.Setenv("PORTFOLIO_PEAK_MIN_POSITION_R", "0.5")
	t.Setenv("PEAK_GIVEBACK_ARM_R_FRAC", "0.65")
	t.Setenv("PEAK_GIVEBACK_ARM_BASELINE_PCT", "0")
	t.Setenv("GUARD_TIME_DECAY_TIGHTEN_MIN", "180")
	t.Setenv("GUARD_TIME_DECAY_EXIT_MIN", "240")
	cfg = LoadConfigFromEnv()
	if cfg.PortfolioPeak.DebouncePolls != 15 {
		t.Fatalf("PORTFOLIO_PEAK_DEBOUNCE_POLLS=15 should set debounce, got %d", cfg.PortfolioPeak.DebouncePolls)
	}
	if cfg.PortfolioPeak.MinPositionR != 0.5 {
		t.Fatalf("PORTFOLIO_PEAK_MIN_POSITION_R=0.5 should set min R, got %.2f", cfg.PortfolioPeak.MinPositionR)
	}
	if cfg.PeakGiveback.ArmRFrac != 0.65 || cfg.PeakGiveback.ArmBaselinePct != 0 {
		t.Fatalf("peak arm env want 0.65/0, got %.2f/%.2f", cfg.PeakGiveback.ArmRFrac, cfg.PeakGiveback.ArmBaselinePct)
	}
	if cfg.TimeDecay.M15TightenMin != 180 || cfg.TimeDecay.M15ExitMin != 240 {
		t.Fatalf("time-decay env want 180/240, got %d/%d", cfg.TimeDecay.M15TightenMin, cfg.TimeDecay.M15ExitMin)
	}
}

func TestPeakGivebackArmFormulaAndLiveScenarios(t *testing.T) {
	cfg := DefaultPeakGivebackConfig()
	baseline := 3796.21

	// Uncapped arm = max(floor, 0.65*initialR).
	if got := peakGivebackArmUSD(298, baseline, cfg); got < 193.69 || got > 193.71 {
		t.Fatalf("1R=298 arm want 0.65R=193.70, got %.4f", got)
	}
	if got := peakGivebackArmUSD(170, baseline, cfg); got < 110.49 || got > 110.51 {
		t.Fatalf("1R=170 arm want 0.65R=110.50, got %.4f", got)
	}

	floor := baseline * 0.35 / 100.0
	if floor < 10 {
		floor = 10
	}
	if got := peakGivebackArmUSD(10, baseline, cfg); got < floor-1e-6 || got > floor+1e-6 {
		t.Fatalf("small R below floor must use floor %.4f, got %.4f", floor, got)
	}

	live := rMultipleCfg()
	t0 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	need := live.PeakGiveback.DebouncePolls
	for _, oneR := range []float64{298, 170} {
		pos := xauPos(int64(oneR), 0.20, 3600, 3600-oneR/20.0, 0, 3600)
		pt := NewPartialTracker(pos, t0, live.PartialTP)
		pt.InitialRUSD = oneR
		arm := peakGivebackArmUSD(oneR, baseline, live.PeakGiveback)
		pos.Profit = arm + 5
		if d := EvaluatePeakGiveback(pos, pt, baseline, live); d != nil {
			t.Fatalf("1R=%.0f peak +%.2f must arm without closing yet: %+v", oneR, pos.Profit, d)
		}
		if pt.PeakProfitUSD < arm+4.9 {
			t.Fatalf("peak not recorded: %.4f", pt.PeakProfitUSD)
		}
		pos.Profit = 0.55*pt.PeakProfitUSD - 0.5
		for i := 1; i < need; i++ {
			if d := EvaluatePeakGiveback(pos, pt, baseline, live); d != nil {
				t.Fatalf("1R=%.0f giveback poll %d must not close: %+v", oneR, i, d)
			}
		}
		d := EvaluatePeakGiveback(pos, pt, baseline, live)
		if d == nil || d.Reason != ReasonPeakGiveback || d.Action != ActionClose {
			t.Fatalf("1R=%.0f must lock on giveback poll %d, got %+v", oneR, need, d)
		}
	}
}

func TestPayFirstRunnerUncappedTrailAndLock(t *testing.T) {
	cfg := rMultipleCfg()
	baseline := 3796.21
	t0 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)

	// 0.10 lot XAU, SL $10 -> 1R = 100 USC. Hard TP is 6.0R; ladder must not cap at 1.5R.
	pos := xauPos(41, 0.10, 3600, 3590, 0, 3600)
	pt := NewPartialTracker(pos, t0, cfg.PartialTP)
	if pt.Plan.Mode != SplitThree || !approx(pt.Plan.Tranche1, 0.04) || !approx(pt.Plan.Tranche2, 0.03) || !approx(pt.Plan.RunnerLots, 0.03) {
		t.Fatalf("0.10 pay-first plan wrong: %+v", pt.Plan)
	}

	pos.Profit, pos.CurrentPrice = 80, 3608 // +0.8R
	ds := EvaluatePartialTP(pos, pt, baseline, t0.Add(time.Minute), SwingContext{Price: 3608}, false, cfg)
	if countReason(ds, ReasonPartialTP1R) != 1 || countReason(ds, ReasonBELockR) != 1 {
		t.Fatalf("stage1 expected 40%% close + BE, got %+v", ds)
	}
	if !approx(pt.RemainingLots, 0.06) {
		t.Fatalf("stage1 remaining want 0.06, got %.2f", pt.RemainingLots)
	}
	// +0.05R buffer: 0.05*10 = $0.50 -> SL 3600.50 (spread 0.25 is smaller)
	if pt.StopPrice < 3600.49 || pt.StopPrice > 3600.51 {
		t.Fatalf("BE +0.05R want ~3600.50, got %.4f", pt.StopPrice)
	}

	pos.Lots = 0.06
	pos.Profit, pos.CurrentPrice = 78, 3613 // remaining 0.06; scaled 130 = 1.3R
	ds = EvaluatePartialTP(pos, pt, baseline, t0.Add(2*time.Minute), SwingContext{Price: 3613}, false, cfg)
	if countReason(ds, ReasonPartialTP2R) != 1 {
		t.Fatalf("stage2 expected +30%% close, got %+v", ds)
	}
	if !pt.Tranche2Done || !pt.TrailArmed || !approx(pt.RemainingLots, 0.03) {
		t.Fatalf("stage2 remaining runner want 0.03: %+v", pt)
	}

	// Runner continues through 1.6R, 3.0R and 6.0R without a hard 1.5R cap.
	pos.Lots = 0.03
	for _, step := range []struct {
		r, profit, price float64
	}{
		{1.6, 48, 3616},
		{3.0, 90, 3630},
		{6.0, 180, 3660},
	} {
		pos.Profit, pos.CurrentPrice = step.profit, step.price
		ds = EvaluatePartialTP(pos, pt, baseline, t0.Add(3*time.Minute), SwingContext{Price: step.price}, false, cfg)
		for _, d := range ds {
			if d.Action == ActionClose || d.Action == ActionPartialClose {
				t.Fatalf("runner must stay open at %.1fR, got %+v", step.r, ds)
			}
		}
		if pt.RunnerClosed {
			t.Fatalf("runner closed early at %.1fR", step.r)
		}
	}
	// Peak 6.0R trails 0.75R behind -> lock at 5.25R = 3652.50
	if pt.StopPrice < 3652.4 {
		t.Fatalf("runner trail at 6R should ratchet near 5.25R (3652.50), got %.4f", pt.StopPrice)
	}

	// Reversal through the trailed SL exits the runner.
	pos.Profit, pos.CurrentPrice = 150, 3652
	ds = EvaluatePartialTP(pos, pt, baseline, t0.Add(4*time.Minute), SwingContext{Price: 3652}, false, cfg)
	closed := false
	for _, d := range ds {
		if d.Action == ActionClose {
			closed = true
		}
	}
	if !closed || !pt.RunnerClosed {
		t.Fatalf("reversal through trail must exit runner, got %+v tracker=%+v", ds, pt)
	}

	// Separate ticket: after tranche 2, 75% peak-giveback lock (not 55/65) with 15-poll debounce.
	pos = xauPos(42, 0.10, 3600, 3590, 80, 3608)
	pt = NewPartialTracker(pos, t0, cfg.PartialTP)
	_ = EvaluatePartialTP(pos, pt, baseline, t0.Add(time.Minute), SwingContext{Price: 3608}, false, cfg)
	pos.Lots = 0.06
	pos.Profit, pos.CurrentPrice = 78, 3613
	_ = EvaluatePartialTP(pos, pt, baseline, t0.Add(2*time.Minute), SwingContext{Price: 3613}, false, cfg)
	if !pt.Tranche2Done {
		t.Fatalf("expected tranche2 before runner giveback")
	}
	pos.Lots = 0.03
	pos.Profit = 90 // 3R on remaining 0.03: 10*0.03*100=30 per R -> 90
	if d := EvaluatePeakGiveback(pos, pt, baseline, cfg); d != nil {
		t.Fatalf("peak update must not close: %+v", d)
	}
	pos.Profit = 67.5 // 75% of 90
	need := cfg.PeakGiveback.DebouncePolls
	for i := 1; i < need; i++ {
		if d := EvaluatePeakGiveback(pos, pt, baseline, cfg); d != nil {
			t.Fatalf("%d-poll 75%% dip must not close: %+v", i, d)
		}
	}
	d := EvaluatePeakGiveback(pos, pt, baseline, cfg)
	if d == nil || d.Reason != ReasonPeakGiveback {
		t.Fatalf("post-TP2 runner must lock at 75%% of peak after %d polls, got %+v", need, d)
	}
}

func TestPortfolioPeakRebaselineWhenWinnerCloses(t *testing.T) {
	cfg := rMultipleCfg()
	baseline := 4081.0
	tr := &PortfolioPeakTracker{}
	peakBook := []Position{
		{Ticket: 1, Symbol: "XAUUSDc", Type: "BUY", OpenPrice: 3600, SL: 3590, Lots: 0.02, Profit: 140},
		{Ticket: 2, Symbol: "XAUUSDc", Type: "BUY", OpenPrice: 3600, SL: 3590, Lots: 0.02, Profit: 20},
	}
	if _, fired := EvaluatePortfolioPeakGiveback(peakBook, tr, baseline, cfg, nil); fired {
		t.Fatalf("first observation must not fire")
	}
	if tr.PeakFloatingUSD < 159.9 {
		t.Fatalf("expected peak ~160, got %.2f", tr.PeakFloatingUSD)
	}

	remain := []Position{
		{Ticket: 2, Symbol: "XAUUSDc", Type: "BUY", OpenPrice: 3600, SL: 3590, Lots: 0.02, Profit: 2},
	}
	tickets, fired := EvaluatePortfolioPeakGiveback(remain, tr, baseline, cfg, nil)
	if fired || tickets != nil {
		t.Fatalf("closing a winner must re-baseline, not close remaining +2 USC: tickets=%v fired=%v", tickets, fired)
	}
	if tr.PeakFloatingUSD < 1.9 || tr.PeakFloatingUSD > 2.1 {
		t.Fatalf("re-baseline peak want ~2, got %.2f", tr.PeakFloatingUSD)
	}
	if tr.GivebackHits != 0 {
		t.Fatalf("re-baseline must reset hits, got %d", tr.GivebackHits)
	}
	need := cfg.PortfolioPeak.DebouncePolls
	for i := 0; i < need+2; i++ {
		tickets, fired = EvaluatePortfolioPeakGiveback(remain, tr, baseline, cfg, nil)
		if fired || tickets != nil {
			t.Fatalf("remaining +2 USC must stay open after re-baseline, poll %d tickets=%v", i, tickets)
		}
	}
}

func TestPortfolioLockSkipsBelowHalfR(t *testing.T) {
	cfg := rMultipleCfg()
	baseline := 4081.0
	tr := &PortfolioPeakTracker{}
	initialR := map[int64]float64{1: 183, 2: 183}
	peakBook := []Position{
		{Ticket: 1, Symbol: "XAUUSDc", Profit: 200, Lots: 0.20},
		{Ticket: 2, Symbol: "XAUUSDc", Profit: 20, Lots: 0.02},
	}
	if _, fired := EvaluatePortfolioPeakGiveback(peakBook, tr, baseline, cfg, initialR); fired {
		t.Fatalf("first observation must not fire")
	}
	if tr.PeakFloatingUSD < 219.9 {
		t.Fatalf("expected peak ~220 (>= 3%% of 4081), got %.2f", tr.PeakFloatingUSD)
	}
	retrace := []Position{
		{Ticket: 1, Symbol: "XAUUSDc", Profit: 100, Lots: 0.20}, // >= 0.5*183=91.5
		{Ticket: 2, Symbol: "XAUUSDc", Profit: 10, Lots: 0.02},  // < 0.5R
	}
	need := cfg.PortfolioPeak.DebouncePolls
	for i := 1; i < need; i++ {
		if tickets, fired := EvaluatePortfolioPeakGiveback(retrace, tr, baseline, cfg, initialR); fired || tickets != nil {
			t.Fatalf("poll %d must not fire yet: %v %v", i, tickets, fired)
		}
	}
	tickets, fired := EvaluatePortfolioPeakGiveback(retrace, tr, baseline, cfg, initialR)
	if !fired {
		t.Fatalf("armed portfolio lock must fire after %d polls", need)
	}
	got := map[int64]bool{}
	for _, id := range tickets {
		got[id] = true
	}
	if !got[1] {
		t.Fatalf("ticket 1 at 100 USC (>=0.5R) must close, got %v", tickets)
	}
	if got[2] {
		t.Fatalf("ticket 2 at 10 USC (<0.5R) must be skipped, got %v", tickets)
	}
}

func TestSlot1PeakGivebackArmUses065R(t *testing.T) {
	cfg := rMultipleCfg()
	baseline := 4081.0
	initialR := 183.0
	arm := peakGivebackArmUSD(initialR, baseline, cfg.PeakGiveback)
	if arm < 118.9 || arm > 119.0 {
		t.Fatalf("slot-1 arm want ~0.65*183=118.95, got %.4f", arm)
	}
	t0 := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	pos := xauPos(51, 0.20, 3600, 3600-initialR/20.0, 33, 3602)
	pt := NewPartialTracker(pos, t0, cfg.PartialTP)
	pt.InitialRUSD = initialR
	if d := EvaluatePeakGiveback(pos, pt, baseline, cfg); d != nil {
		t.Fatalf("+33 USC must not arm/close: %+v", d)
	}
	if pt.PeakProfitUSD >= arm-1e-9 {
		t.Fatalf("+33 USC must stay below arm %.2f, peak=%.2f", arm, pt.PeakProfitUSD)
	}

	pos.Profit = 119
	if d := EvaluatePeakGiveback(pos, pt, baseline, cfg); d != nil {
		t.Fatalf("+119 USC must arm without closing yet: %+v", d)
	}
	if pt.PeakProfitUSD < 118.9 {
		t.Fatalf("+119 USC must record peak, got %.2f", pt.PeakProfitUSD)
	}
}

func TestPartialTP1RescalesPeakAndKeepsRunner(t *testing.T) {
	cfg := rMultipleCfg()
	baseline := 3796.21
	t0 := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	pos := xauPos(61, 0.10, 3600, 3590, 80, 3608) // +0.8R on 1R=100
	pt := NewPartialTracker(pos, t0, cfg.PartialTP)
	ds := EvaluatePartialTP(pos, pt, baseline, t0.Add(time.Minute), SwingContext{Price: 3608}, false, cfg)
	if countReason(ds, ReasonPartialTP1R) != 1 {
		t.Fatalf("expected TP1 partial, got %+v", ds)
	}
	pt.PeakProfitUSD = 120
	pt.LotsAtPeak = 0.10
	pt.GivebackHits = 7
	RescalePeakAfterPartial(pt, pt.RemainingLots)
	if pt.PeakProfitUSD < 71.9 || pt.PeakProfitUSD > 72.1 {
		t.Fatalf("TP1 40%% close must scale peak 120*(0.06/0.10)=72, got %.4f", pt.PeakProfitUSD)
	}
	if pt.GivebackHits != 0 {
		t.Fatalf("rescale must reset GivebackHits, got %d", pt.GivebackHits)
	}

	pos.Lots = 0.06
	pos.Profit = 50 // 50 <= 0.55*120=66 would false-trigger without rescale; 50/72=0.69 holds
	if d := EvaluatePeakGiveback(pos, pt, baseline, cfg); d != nil {
		t.Fatalf("runner must not be killed right after TP1: %+v", d)
	}

	// Broker lot drop after TP1 without a prior monitor rescale.
	pt.PeakProfitUSD = 120
	pt.LotsAtPeak = 0.10
	pt.GivebackHits = 4
	pt.Tranche1Done = true
	pos.Lots = 0.06
	pos.Profit = 50
	if d := EvaluatePeakGiveback(pos, pt, baseline, cfg); d != nil {
		t.Fatalf("lot-drop rescale must keep runner open: %+v", d)
	}
	if pt.PeakProfitUSD < 71.9 || pt.PeakProfitUSD > 72.1 {
		t.Fatalf("EvaluatePeakGiveback must rescale peak after TP1 lot drop, got %.4f", pt.PeakProfitUSD)
	}
	if pt.GivebackHits != 0 {
		t.Fatalf("lot-drop rescale must reset hits, got %d", pt.GivebackHits)
	}
}

func TestFifteenPollDebouncePerPositionAndPortfolio(t *testing.T) {
	cfg := rMultipleCfg()
	baseline := 3796.21
	t0 := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

	pos := xauPos(71, 0.06, 3600, 3590, 0, 3600)
	pt := NewPartialTracker(pos, t0, cfg.PartialTP)
	ensureInitialR(pos, pt, baseline, cfg.PartialTP)
	pos.Profit = 130
	_ = EvaluatePeakGiveback(pos, pt, baseline, cfg)
	pos.Profit = 84.5
	for i := 1; i <= 14; i++ {
		if d := EvaluatePeakGiveback(pos, pt, baseline, cfg); d != nil {
			t.Fatalf("per-position debounce must not fire at poll %d: %+v", i, d)
		}
	}
	if d := EvaluatePeakGiveback(pos, pt, baseline, cfg); d == nil || d.Reason != ReasonPeakGiveback {
		t.Fatalf("per-position debounce must fire at poll 15, got %+v", d)
	}

	tr := &PortfolioPeakTracker{}
	bookPeak := []Position{
		{Ticket: 1, Symbol: "XAUUSDc", Type: "BUY", OpenPrice: 3600, SL: 3590, Profit: 80, Lots: 0.02},
		{Ticket: 2, Symbol: "XAUUSDc", Type: "BUY", OpenPrice: 3600, SL: 3590, Profit: 80, Lots: 0.02},
	}
	_, _ = EvaluatePortfolioPeakGiveback(bookPeak, tr, baseline, cfg, nil)
	_, _ = EvaluatePortfolioPeakGiveback(bookPeak, tr, baseline, cfg, nil)
	retrace := []Position{
		{Ticket: 1, Symbol: "XAUUSDc", Type: "BUY", OpenPrice: 3600, SL: 3590, Profit: 44, Lots: 0.02},
		{Ticket: 2, Symbol: "XAUUSDc", Type: "BUY", OpenPrice: 3600, SL: 3590, Profit: 44, Lots: 0.02},
	}
	for i := 1; i <= 14; i++ {
		if tickets, fired := EvaluatePortfolioPeakGiveback(retrace, tr, baseline, cfg, nil); fired || tickets != nil {
			t.Fatalf("portfolio debounce must not fire at poll %d: %v %v", i, tickets, fired)
		}
	}
	tickets, fired := EvaluatePortfolioPeakGiveback(retrace, tr, baseline, cfg, nil)
	if !fired {
		t.Fatalf("portfolio debounce must fire at poll 15")
	}
	if len(tickets) != 2 {
		t.Fatalf("expected both winners closed at poll 15, got %v", tickets)
	}
}

func TestSidewaysTimeDecayM15NewWindows(t *testing.T) {
	cfg := DefaultConfig()
	t0 := time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC)
	pos := Position{Ticket: 201, Symbol: "XAUUSDc", Magic: 888915, Profit: 3.0}
	tr := NewTradeTracker(pos, t0)
	_ = EvaluatePosition(pos, tr, 1000.0, t0.Add(10*time.Minute), false, cfg)
	pos.Profit = -5.0
	if dec := EvaluatePosition(pos, tr, 1000.0, t0.Add(45*time.Minute), false, cfg); dec != nil {
		t.Fatalf("must not tighten at 45m, got %+v", dec)
	}
	if dec := EvaluatePosition(pos, tr, 1000.0, t0.Add(60*time.Minute), false, cfg); dec != nil {
		t.Fatalf("must not exit at 60m, got %+v", dec)
	}
	decTight := EvaluatePosition(pos, tr, 1000.0, t0.Add(180*time.Minute), false, cfg)
	if decTight == nil || decTight.Action != ActionModifySL {
		t.Fatalf("must tighten at 180m, got %+v", decTight)
	}
	decExit := EvaluatePosition(pos, tr, 1000.0, t0.Add(240*time.Minute), false, cfg)
	if decExit == nil || decExit.Action != ActionClose {
		t.Fatalf("must exit at 240m, got %+v", decExit)
	}
}
