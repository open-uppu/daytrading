package strategies

import "testing"

func TestClassifyNewsPauseOnSpike(t *testing.T) {
	ctx := baseCtx("XAUUSDc", trendBars(80, 3600, 1.2))
	ctx.NewsSpikeActive = true
	got := Classify(ctx)
	if got.Regime != RegimeNewsPause {
		t.Fatalf("regime %s want %s (%s)", got.Regime, RegimeNewsPause, got.Reason)
	}
	if !got.NewsSpikeActive {
		t.Fatal("expected NewsSpikeActive")
	}
}

func TestClassifyNewsPauseOnWideSpread(t *testing.T) {
	ctx := baseCtx("XAUUSDc", trendBars(80, 3600, 1.2))
	ctx.Spread = DefaultXAUSpread * 2.6
	got := Classify(ctx)
	if got.Regime != RegimeNewsPause {
		t.Fatalf("regime %s want pause, spreadRatio=%.3f reason=%s", got.Regime, got.SpreadRatio, got.Reason)
	}
	if got.SpreadRatio <= SpreadCapMultiplier {
		t.Fatalf("spread ratio %.3f", got.SpreadRatio)
	}
}

func TestClassifyBTCWideSpreadCap(t *testing.T) {
	ctx := baseCtx("BTCUSDc", trendBars(80, 45000, 20))
	ctx.Spread = 30.1
	got := Classify(ctx)
	if got.Regime != RegimeNewsPause {
		t.Fatalf("BTC spread 30.1 should pause, got %s ratio=%.3f", got.Regime, got.SpreadRatio)
	}
}

func TestClassifyTrending(t *testing.T) {
	ctx := baseCtx("XAUUSDc", trendBars(90, 3500, 2.5))
	got := Classify(ctx)
	if got.Regime != RegimeTrending {
		t.Fatalf("regime %s want TRENDING adx=%.2f slope=%.3f bb=%.3f reason=%s", got.Regime, got.ADX, got.EMASlope, got.BBWidthRatio, got.Reason)
	}
	if got.ADX <= 0 {
		t.Fatalf("ADX %.3f", got.ADX)
	}
}

func TestClassifyBreakoutSqueeze(t *testing.T) {
	ctx := baseCtx("XAUUSDc", squeezeThenBreakout(80, 3600))
	got := Classify(ctx)
	if got.Regime != RegimeBreakoutSqueeze {
		t.Fatalf("regime %s want BREAKOUT_SQUEEZE adx=%.2f slope=%.3f bb=%.3f reason=%s", got.Regime, got.ADX, got.EMASlope, got.BBWidthRatio, got.Reason)
	}
}

func TestClassifySidewaysRanging(t *testing.T) {
	ctx := baseCtx("XAUUSDc", rangeBars(90, 3600, 1.4))
	got := Classify(ctx)
	if got.Regime != RegimeSidewaysRanging {
		t.Fatalf("regime %s want SIDEWAYS_RANGING adx=%.2f slope=%.3f bb=%.3f reason=%s", got.Regime, got.ADX, got.EMASlope, got.BBWidthRatio, got.Reason)
	}
}

func TestClassifyMutuallyExclusiveAndFailOpen(t *testing.T) {
	cases := []MarketContext{
		baseCtx("XAUUSDc", nil),
		baseCtx("XAUUSDc", []Bar{{Open: 1, High: 1, Low: 1, Close: 1}}),
		baseCtx("BTCUSDc", rangeBars(40, 45000, 30)),
	}
	seen := map[Regime]bool{
		RegimeNewsPause: true, RegimeTrending: true, RegimeBreakoutSqueeze: true, RegimeSidewaysRanging: true,
	}
	for i, ctx := range cases {
		got := Classify(ctx)
		if !seen[got.Regime] {
			t.Fatalf("case %d unknown regime %q", i, got.Regime)
		}
		if got.Reason == "" {
			t.Fatalf("case %d missing reason", i)
		}
	}
}

func TestDefaultNormalSpreads(t *testing.T) {
	if DefaultNormalSpread("XAUUSDc") != 0.25 {
		t.Fatalf("xau spread %v", DefaultNormalSpread("XAUUSDc"))
	}
	if DefaultNormalSpread("BTCUSDc") != 12.0 {
		t.Fatalf("btc spread %v", DefaultNormalSpread("BTCUSDc"))
	}
}
