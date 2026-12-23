package guard

import (
	"bufio"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func approx(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestPlanPayFirstLotsStepMath(t *testing.T) {
	pc := DefaultPartialTPConfig()
	cases := []struct {
		vol            float64
		mode           SplitMode
		t1, t2, runner float64
	}{
		{0.10, SplitThree, 0.04, 0.03, 0.03},
		{0.22, SplitThree, 0.08, 0.06, 0.08},
		{0.06, SplitThree, 0.02, 0.01, 0.03},
		{0.05, SplitThree, 0.02, 0.01, 0.02},
		{0.03, SplitTwo, 0.01, 0, 0.02},
		{0.02, SplitTwo, 0.01, 0, 0.01},
		{0.01, SplitNone, 0, 0, 0.01},
	}
	for _, c := range cases {
		p := PlanPayFirstLots(c.vol, pc)
		if p.Mode != c.mode || !approx(p.Tranche1, c.t1) || !approx(p.Tranche2, c.t2) || !approx(p.RunnerLots, c.runner) {
			t.Fatalf("vol %.2f: got %+v want mode=%s t1=%.2f t2=%.2f runner=%.2f", c.vol, p, c.mode, c.t1, c.t2, c.runner)
		}
		if !approx(p.Tranche1+p.Tranche2+p.RunnerLots, c.vol) {
			t.Fatalf("vol %.2f tranches do not sum to volume: %+v", c.vol, p)
		}
	}
}

func TestPlanPartialLotsStepMath(t *testing.T) {
	pc := DefaultPartialTPConfig()
	cases := []struct {
		vol            float64
		mode           SplitMode
		t1, t2, runner float64
	}{
		{0.06, SplitThree, 0.02, 0.02, 0.02},
		{0.05, SplitThree, 0.01, 0.01, 0.03},
		{0.04, SplitThree, 0.01, 0.01, 0.02},
		{0.03, SplitThree, 0.01, 0.01, 0.01},
		{0.10, SplitThree, 0.03, 0.03, 0.04},
		{0.02, SplitTwo, 0.01, 0, 0.01},
		{0.01, SplitNone, 0, 0, 0.01},
	}
	for _, c := range cases {
		p := PlanPartialLots(c.vol, pc)
		if p.Mode != c.mode || !approx(p.Tranche1, c.t1) || !approx(p.Tranche2, c.t2) || !approx(p.RunnerLots, c.runner) {
			t.Fatalf("vol %.2f: got %+v want mode=%s t1=%.2f t2=%.2f runner=%.2f", c.vol, p, c.mode, c.t1, c.t2, c.runner)
		}
		if p.Tranche1 > 0 && p.Tranche1 < 0.01-1e-9 {
			t.Fatalf("vol %.2f produced sub-min tranche %.4f", c.vol, p.Tranche1)
		}
		if !approx(p.Tranche1+p.Tranche2+p.RunnerLots, c.vol) {
			t.Fatalf("vol %.2f tranches do not sum to volume: %+v", c.vol, p)
		}
	}
}

type step struct {
	min    float64
	pnlPct float64 // % of baseline for ORIGINAL volume
	price  float64
	sh, sl float64
}

func runSteps(t *testing.T, side string, lots, entry float64, steps []step) ([]PartialDecision, *PartialTracker) {
	cfg := DefaultConfig()
	cfg.PartialTP.Mode = PartialTPModeAccountPct
	t0 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	pos := Position{Ticket: 1, Symbol: "XAUUSDc", Type: side, Lots: lots, OpenPrice: entry, Magic: 888999}
	pt := NewPartialTracker(pos, t0, cfg.PartialTP)
	var all []PartialDecision
	for _, s := range steps {
		pos.Profit = s.pnlPct / 100 * 1000
		pos.CurrentPrice = s.price
		ds := EvaluatePartialTP(pos, pt, 1000, t0.Add(time.Duration(s.min)*time.Minute), SwingContext{SwingHigh: s.sh, SwingLow: s.sl, Price: s.price}, false, cfg)
		all = append(all, ds...)
		// repeat the same tick 3x (500ms polling) -> must be idempotent
		for i := 0; i < 3; i++ {
			rep := EvaluatePartialTP(pos, pt, 1000, t0.Add(time.Duration(s.min)*time.Minute+time.Duration(i+1)*500*time.Millisecond), SwingContext{SwingHigh: s.sh, SwingLow: s.sl, Price: s.price}, false, cfg)
			for _, d := range rep {
				if d.Action == ActionPartialClose || d.Action == ActionClose {
					t.Fatalf("duplicate close decision on repeated tick: %+v", d)
				}
			}
		}
	}
	return all, pt
}

func countReason(ds []PartialDecision, reason string) int {
	n := 0
	for _, d := range ds {
		if d.Reason == reason {
			n++
		}
	}
	return n
}

func TestPartialThreeTrancheSellAndSwingRunner(t *testing.T) {
	// SELL 0.06: price falls as profit rises. entry 3600.
	ds, pt := runSteps(t, "SELL", 0.06, 3600, []step{
		{1, 2.0, 3596, 0, 0},
		{2, 5.2, 3590, 0, 0}, // tranche 1: 0.02 + BE lock at 3600
		{3, 6.0, 3588, 0, 0},
		{4, 8.3, 3584, 3592, 3585}, // tranche 2: 0.02, trail armed -> swing high 3592
		{5, 10.0, 3580, 3590, 3581},
		{6, 7.0, 3591.5, 3590, 3581}, // price back above swing trail -> runner exit
	})
	if countReason(ds, ReasonPartialTP1) != 1 || countReason(ds, ReasonPartialTP2) != 1 {
		t.Fatalf("expected one tranche1 and one tranche2, got %+v", ds)
	}
	for _, d := range ds {
		if d.Reason == ReasonPartialTP1 && (!approx(d.Volume, 0.02) || d.Action != ActionPartialClose) {
			t.Fatalf("tranche1 volume wrong: %+v", d)
		}
		if d.Reason == ReasonPartialTP2 && (!approx(d.Volume, 0.02) || !approx(d.RemainingLots, 0.02)) {
			t.Fatalf("tranche2 volume/remaining wrong: %+v", d)
		}
	}
	last := ds[len(ds)-1]
	if last.Reason != ReasonRunnerExit || last.Action != ActionClose || !approx(last.Volume, 0.02) {
		t.Fatalf("expected runner swing exit of remaining 0.02, got %+v", last)
	}
	if !pt.RunnerClosed || !pt.BELocked || !pt.TrailArmed {
		t.Fatalf("tracker flags wrong: %+v", pt)
	}
}

func TestPartialTwoTrancheFallback002(t *testing.T) {
	ds, pt := runSteps(t, "BUY", 0.02, 3600, []step{
		{1, 5.1, 3610, 0, 0},    // close 0.01, BE lock
		{2, 8.5, 3616, 0, 3608}, // no second partial; trail armed -> swing low 3608
		{3, 6.0, 3607, 0, 3608}, // crosses 3608 -> runner exit
	})
	if countReason(ds, ReasonPartialTP1) != 1 || countReason(ds, ReasonPartialTP2) != 0 {
		t.Fatalf("0.02 must partial once only, got %+v", ds)
	}
	if pt.Plan.Mode != SplitTwo {
		t.Fatalf("expected TWO_TRANCHES, got %s", pt.Plan.Mode)
	}
	last := ds[len(ds)-1]
	if last.Reason != ReasonRunnerExit || !approx(last.Volume, 0.01) {
		t.Fatalf("expected runner exit of 0.01, got %+v", last)
	}
}

func TestPartialNonSplittable001(t *testing.T) {
	ds, pt := runSteps(t, "SELL", 0.01, 45000, []step{
		{1, 5.5, 44800, 0, 0},
		{2, 9.0, 44600, 44750, 0},
		{3, 4.0, 44800, 44750, 0},
	})
	for _, d := range ds {
		if d.Action == ActionPartialClose {
			t.Fatalf("0.01 lot must never partial close: %+v", d)
		}
	}
	if countReason(ds, ReasonBELock) != 1 {
		t.Fatalf("expected BE lock at +5%%, got %+v", ds)
	}
	last := ds[len(ds)-1]
	if last.Reason != ReasonRunnerExit || !approx(last.Volume, 0.01) || !pt.RunnerClosed {
		t.Fatalf("expected swing trail exit of 0.01, got %+v", last)
	}
}

func TestPartialBEFloorPreventsWinnerTurningLoser(t *testing.T) {
	ds, _ := runSteps(t, "BUY", 0.05, 3600, []step{
		{1, 5.5, 3612, 0, 0},
		{2, 8.4, 3620, 0, 0},  // +8%: BE floor + swing trail armed
		{3, -1.0, 3599, 0, 0}, // falls back through entry -> BE floor exit
	})
	last := ds[len(ds)-1]
	if last.Action != ActionClose || last.Reason != ReasonRunnerBE {
		t.Fatalf("expected BE floor exit, got %+v", last)
	}
}

func TestNoBreakevenBefore8PctPullbackKeepsOriginalSL(t *testing.T) {
	// Peak +6.5% (tranche 1 only), then a normal pullback back through entry:
	// no BE floor yet, so the remainder must stay open on its original SL.
	for _, lots := range []float64{0.06, 0.02, 0.01} {
		ds, pt := runSteps(t, "BUY", lots, 3600, []step{
			{1, 6.5, 3614, 0, 0},
			{2, 1.0, 3602, 0, 0},
			{3, -1.5, 3598, 0, 0},
			{4, -3.0, 3594, 0, 0},
		})
		for _, d := range ds {
			if d.Action == ActionClose || d.Action == ActionModifySLBE {
				t.Fatalf("lots %.2f: unexpected BE/close before +8%%: %+v", lots, d)
			}
		}
		if pt.BELocked || pt.HasStop || pt.RunnerClosed {
			t.Fatalf("lots %.2f: BE floor engaged before +8%%: %+v", lots, pt)
		}
		if lots >= 0.02 && countReason(ds, ReasonPartialTP1) != 1 {
			t.Fatalf("lots %.2f: expected tranche1 at +5%%, got %+v", lots, ds)
		}
	}
	// Reaching +8% arms the BE floor; a later return to entry closes the runner.
	ds, pt := runSteps(t, "SELL", 0.02, 3600, []step{
		{1, 5.5, 3590, 0, 0},
		{2, 2.0, 3597, 0, 0},
		{3, 8.2, 3585, 0, 0},
		{4, 0.0, 3600.5, 0, 0},
	})
	if countReason(ds, ReasonBELock) != 1 || !pt.BELocked {
		t.Fatalf("expected BE lock at +8%%, got %+v", ds)
	}
	last := ds[len(ds)-1]
	if last.Action != ActionClose || last.Reason != ReasonRunnerBE || !approx(last.Volume, 0.01) {
		t.Fatalf("expected BE floor exit of 0.01 runner, got %+v", last)
	}
}

func TestLegacyBEArmAt5PctStillAvailableForReplay(t *testing.T) {
	cfg := DefaultConfig()
	cfg.PartialTP.Mode = PartialTPModeAccountPct
	cfg.PartialTP.BEArmPct = 5.0
	t0 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	pos := Position{Ticket: 7, Symbol: "XAUUSDc", Type: "BUY", Lots: 0.05, OpenPrice: 3600, Magic: 888999}
	pt := NewPartialTracker(pos, t0, cfg.PartialTP)
	pos.Profit, pos.CurrentPrice = 55, 3612
	EvaluatePartialTP(pos, pt, 1000, t0.Add(time.Minute), SwingContext{Price: 3612}, false, cfg)
	if !pt.BELocked {
		t.Fatalf("legacy BEArmPct=5 should lock BE at +5%%")
	}
	pos.Profit, pos.CurrentPrice = -10, 3599
	ds := EvaluatePartialTP(pos, pt, 1000, t0.Add(2*time.Minute), SwingContext{Price: 3599}, false, cfg)
	if len(ds) == 0 || ds[len(ds)-1].Action != ActionClose {
		t.Fatalf("legacy BE@5%% should exit at entry, got %+v", ds)
	}
	if DefaultPartialTPConfig().BEArmPct != 8.0 {
		t.Fatalf("default BE arm must be +8%%")
	}
}

func TestPartialNoNaiveEarlyExitAndSwingRatchetsOnlyInFavour(t *testing.T) {
	ds, pt := runSteps(t, "SELL", 0.06, 3600, []step{
		{1, -2.2, 3608, 0, 0},
		{2, 8.5, 3584, 3592, 0},
		{3, 9.0, 3582, 3595, 0}, // worse (higher) swing high must NOT loosen SELL stop
	})
	for _, d := range ds {
		if d.Action == ActionClose && d.Reason != ReasonRunnerExit && d.Reason != ReasonRunnerBE {
			t.Fatalf("unexpected close: %+v", d)
		}
	}
	if pt.StopPrice > 3592*(1+0.0002)+1e-9 {
		t.Fatalf("SELL trailing stop loosened to %.4f", pt.StopPrice)
	}
}

func TestPartialShadowLoggingAndExecutorIdempotency(t *testing.T) {
	cfg := DefaultConfig()
	cfg.JournalDir = t.TempDir()
	cfg.ShadowMode = true
	ex := NewOrderExecutor(cfg)
	now := time.Now().UTC()
	pos := Position{Ticket: 42, Symbol: "XAUUSDc", Type: "SELL", Lots: 0.06, Profit: 52}
	d1 := PartialDecision{Ticket: 42, Action: ActionPartialClose, Reason: ReasonPartialTP1, Volume: 0.02, Price: 3590}
	var wg sync.WaitGroup
	var accepted int
	var mu sync.Mutex
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ex.ExecutePartialDecision(pos, d1, now) {
				mu.Lock()
				accepted++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if accepted != 1 {
		t.Fatalf("expected exactly 1 accepted tranche1 under concurrency, got %d", accepted)
	}
	d2 := PartialDecision{Ticket: 42, Action: ActionPartialClose, Reason: ReasonPartialTP2, Volume: 0.02, Price: 3584}
	if !ex.ExecutePartialDecision(pos, d2, now) {
		t.Fatalf("tranche2 should be accepted after tranche1 (ticket not fully closed)")
	}
	dr := PartialDecision{Ticket: 42, Action: ActionClose, Reason: ReasonRunnerExit, Volume: 0.02, Price: 3590.5}
	if !ex.ExecutePartialDecision(pos, dr, now) || ex.ExecutePartialDecision(pos, dr, now) {
		t.Fatalf("runner close must be accepted once only")
	}

	f, err := os.Open(filepath.Join(cfg.JournalDir, "guard_shadow.jsonl"))
	if err != nil {
		t.Fatalf("shadow log missing: %v", err)
	}
	defer f.Close()
	reasons := map[string]int{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e map[string]any
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("bad jsonl: %v", err)
		}
		if e["mode"] != "SHADOW" {
			t.Fatalf("expected SHADOW mode, got %v", e["mode"])
		}
		if v, _ := e["volume"].(float64); v <= 0 {
			t.Fatalf("shadow entry missing volume: %s", sc.Text())
		}
		if p, _ := e["price"].(float64); p <= 0 {
			t.Fatalf("shadow entry missing price: %s", sc.Text())
		}
		reasons[e["reason"].(string)]++
	}
	if reasons[ReasonPartialTP1] != 1 || reasons[ReasonPartialTP2] != 1 || reasons[ReasonRunnerExit] != 1 {
		t.Fatalf("unexpected shadow reasons: %v", reasons)
	}
}

func TestConfirmedSwingPivots(t *testing.T) {
	highs := []float64{10, 11, 15, 12, 11, 12, 13, 12, 11}
	lows := []float64{8, 7, 9, 6, 5, 7, 8, 7, 6}
	h, l := ConfirmedSwing(highs, lows, 2)
	if h != 13 || l != 5 {
		t.Fatalf("expected swing high 13 low 5, got %.2f %.2f", h, l)
	}
}
