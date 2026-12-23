package guard

import (
	"testing"
	"time"
)

func TestGoldH4RunnerDoesNotTouchMagic888999(t *testing.T) {
	pos := Position{
		Ticket: 1, Symbol: "XAUUSDc", Type: "SELL", Lots: 0.14,
		OpenPrice: 3584.01, SL: 3596.97, TP: 3505.49, CurrentPrice: 3585.52,
		Magic: 888999, Bid: 3585.52, Ask: 3585.72,
	}
	pt := NewPartialTracker(pos, time.Now().UTC(), DefaultPartialTPConfig())
	if got := EvaluateGoldH4Runner(pos, pt, nil, time.Now().UTC(), DefaultConfig()); got != nil {
		t.Fatalf("magic 888999 must keep existing guard path, got %+v", got)
	}
	if IsGoldH4RunnerMagic(888999) || IsGoldH4Magic(888999) {
		t.Fatal("888999 must not be classified as Gold H4")
	}
	if !IsGoldH4RunnerMagic(889401) || !IsGoldH4RunnerMagic(889402) {
		t.Fatal("runner magics missing")
	}
	if IsGoldH4RunnerMagic(889403) {
		t.Fatal("889403 uses existing guard exits, not D_mtf")
	}
}

func TestGoldH4DmtfRunnerLadderAndStops(t *testing.T) {
	start := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	h4 := make([]goldH4Bar, 80)
	d1 := make([]goldH4Bar, 80)
	px := 2500.0
	for i := 0; i < 80; i++ {
		h4[i] = goldH4Bar{Time: start.Add(time.Duration(i) * 4 * time.Hour), Open: px, High: px + 2, Low: px - 1, Close: px + 1.2, Volume: 1}
		px += 1.2
	}
	dpx := 2400.0
	dstart := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 80; i++ {
		d1[i] = goldH4Bar{Time: dstart.Add(time.Duration(i) * 24 * time.Hour), Open: dpx, High: dpx + 5, Low: dpx - 2, Close: dpx + 3, Volume: 1}
		dpx += 3
	}
	m := BuildGoldH4Market(h4, d1)
	entry := 2600.0
	risk := 10.0
	pos := Position{
		Ticket: 77, Symbol: "XAUUSDc", Type: "BUY", Lots: 0.10,
		OpenPrice: entry, SL: entry - risk, TP: entry + risk*6, CurrentPrice: entry + 8.1,
		Magic: 889401, Bid: entry + 8.1, Ask: entry + 8.3,
	}
	cfg := DefaultConfig()
	pt := NewPartialTracker(pos, time.Now().UTC(), cfg.PartialTP)
	pt.InitialSL = pos.SL
	decs := EvaluateGoldH4Runner(pos, pt, m, time.Now().UTC(), cfg)
	if len(decs) == 0 {
		t.Fatal("expected TP1/BE decisions at +0.8R")
	}
	sawPartial, sawBE := false, false
	for _, d := range decs {
		if d.Action == ActionPartialClose && d.Reason == ReasonGoldH4TP1 {
			sawPartial = true
			if d.Volume < 0.03 || d.Volume > 0.05 {
				t.Fatalf("TP1 volume %.2f want ~40%% of 0.10", d.Volume)
			}
		}
		if d.Action == ActionModifySLBE && d.Reason == ReasonGoldH4BE {
			sawBE = true
			if d.StopPrice <= entry {
				t.Fatalf("BE stop %.2f must be above entry", d.StopPrice)
			}
		}
	}
	if !sawPartial || !sawBE {
		t.Fatalf("TP1/BE missing: %+v", decs)
	}

	pos.CurrentPrice = entry + 13.1
	pos.Bid = pos.CurrentPrice
	decs = EvaluateGoldH4Runner(pos, pt, m, time.Now().UTC(), cfg)
	sawTP2 := false
	for _, d := range decs {
		if d.Action == ActionPartialClose && d.Reason == ReasonGoldH4TP2 {
			sawTP2 = true
		}
	}
	if !sawTP2 {
		t.Fatalf("expected TP2 at +1.3R, got %+v", decs)
	}

	alignedStop := GoldH4RunnerStop(m, len(m.H4)-1, 1, entry, entry+20, m.H4ATR[len(m.H4)-1], risk)
	base := goldH4RelaxedBaseline(1, entry, entry+20, m.H4ATR[len(m.H4)-1], risk)
	if alignedStop > base+1e-9 {
		t.Fatalf("aligned roomy stop %.4f should not be tighter than baseline %.4f", alignedStop, base)
	}

	// Protective bounds: BUY SL stays below price, SELL SL stays above price.
	if goldH4BEStop(1, entry, risk) >= entry+8 {
		t.Fatal("BE stop should remain below current BUY price in this fixture")
	}
	if goldH4BEStop(-1, entry, risk) <= entry-8 {
		t.Fatal("SELL BE stop should remain above current price in this fixture")
	}
}

func TestTimeframeFromGoldH4Magics(t *testing.T) {
	if TimeframeFromMagic(889401, "") != "H4" || TimeframeFromMagic(889402, "") != "H4" {
		t.Fatal("H4 magics")
	}
	if TimeframeFromMagic(889403, "") != "H1" {
		t.Fatal("H1 donchian magic")
	}
	if TimeframeFromMagic(888999, "") != "M5" {
		t.Fatal("existing 888999 timeframe must stay M5")
	}
}
