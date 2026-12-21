package strategies

import "testing"

func TestPauseGatesAll16AndForcesHold(t *testing.T) {
	ctx := baseCtx("XAUUSDc", trendBars(90, 3500, 2.5))
	ctx.NewsSpikeActive = true
	got := Route(ctx)
	if got.Regime.Regime != RegimeNewsPause {
		t.Fatalf("regime %s", got.Regime.Regime)
	}
	if got.Direction != DirHold {
		t.Fatalf("pause consensus %s", got.Direction)
	}
	if len(got.Votes) != 16 {
		t.Fatalf("votes %d", len(got.Votes))
	}
	for _, v := range got.Votes {
		if !v.Gated {
			t.Fatalf("%s should be gated during pause", v.Signal.StrategyID)
		}
	}
	if got.EffectiveRiskPct > MaxRiskPerTradePct {
		t.Fatalf("risk %.4f", got.EffectiveRiskPct)
	}
}

func TestTrendingGatesMeanReversion(t *testing.T) {
	ctx := baseCtx("XAUUSDc", trendBars(90, 3500, 2.5))
	got := Route(ctx)
	if got.Regime.Regime != RegimeTrending {
		t.Fatalf("need TRENDING fixture, got %s %s", got.Regime.Regime, got.Regime.Reason)
	}
	gated := map[string]bool{}
	for _, name := range got.GatedNames {
		gated[name] = true
	}
	for _, id := range []string{"sr_supply_demand_bounce", "smc_ict_sweep_fvg", "bollinger_rsi_mean_rev", "vwap_mean_rev"} {
		if !gated[id] {
			t.Fatalf("%s should be gated in TRENDING so it cannot clash with EMA/MTF", id)
		}
	}
	for _, v := range got.Votes {
		if v.Signal.StrategyID == "ema_mtf_trend" && v.Gated {
			t.Fatal("ema_mtf_trend should be active in TRENDING")
		}
	}
}

func TestSidewaysGatesTrendFollowers(t *testing.T) {
	ctx := baseCtx("XAUUSDc", rangeBars(90, 3600, 1.4))
	got := Route(ctx)
	if got.Regime.Regime != RegimeSidewaysRanging {
		t.Fatalf("need SIDEWAYS fixture, got %s %s", got.Regime.Regime, got.Regime.Reason)
	}
	gated := map[string]bool{}
	for _, name := range got.GatedNames {
		gated[name] = true
	}
	for _, id := range []string{"ema_mtf_trend", "donchian_turtle", "cross_asset_momentum", "swing_carry_h4d1"} {
		if !gated[id] {
			t.Fatalf("%s should be gated in SIDEWAYS", id)
		}
	}
}

func TestRiskEnvelopeDailyLossAndDrawdown(t *testing.T) {
	ctx := baseCtx("XAUUSDc", trendBars(90, 3500, 2.5))
	ctx.DailyPnLPct = -0.03
	got := Route(ctx)
	if got.Direction != DirHold {
		t.Fatalf("daily loss cap should HOLD, got %s", got.Direction)
	}
	if got.BlockReason == "" {
		t.Fatal("expected daily loss block reason")
	}

	ctx.DailyPnLPct = 0
	ctx.CurrentDDPct = 0.12
	got = Route(ctx)
	if got.Direction != DirHold {
		t.Fatalf("max DD should HOLD, got %s", got.Direction)
	}

	ctx.CurrentDDPct = 0
	ctx.Spread = DefaultXAUSpread * 2.6
	got = Route(ctx)
	if got.Direction != DirHold {
		t.Fatalf("spread cap should HOLD, got %s", got.Direction)
	}
	if got.EffectiveRiskPct > MaxRiskPerTradePct+1e-12 {
		t.Fatalf("risk %.4f exceeds cap", got.EffectiveRiskPct)
	}
}

func TestConflictVetoHolds(t *testing.T) {
	buy := Signal{StrategyID: "ema_mtf_trend", Direction: DirBuy, Confidence: 0.80}
	sell := Signal{StrategyID: "donchian_turtle", Direction: DirSell, Confidence: 0.70}
	dir, conf, reason := CombineConsensus([]Signal{buy, sell})
	if dir != DirHold {
		t.Fatalf("conflict should HOLD, got %s conf=%.2f reason=%s", dir, conf, reason)
	}
	if reason == "" {
		t.Fatal("conflict reason required")
	}
}

func TestConsensusRequiresThreshold(t *testing.T) {
	weak := Signal{StrategyID: "ema_mtf_trend", Direction: DirBuy, Confidence: 0.40}
	dir, _, _ := CombineConsensus([]Signal{weak})
	if dir != DirHold {
		t.Fatalf("weak consensus should HOLD, got %s", dir)
	}
	strong := Signal{StrategyID: "ema_mtf_trend", Direction: DirBuy, Confidence: 0.80}
	dir, conf, _ := CombineConsensus([]Signal{strong})
	if dir != DirBuy {
		t.Fatalf("strong buy consensus got %s", dir)
	}
	if conf < ConsensusThreshold {
		t.Fatalf("confidence %.2f", conf)
	}
}

func TestEffectiveRiskNeverExceedsCap(t *testing.T) {
	ctx := baseCtx("XAUUSDc", trendBars(90, 3500, 2.5))
	got := Route(ctx)
	if got.EffectiveRiskPct > MaxRiskPerTradePct+1e-12 {
		t.Fatalf("risk %.4f", got.EffectiveRiskPct)
	}
	if got.EffectiveRiskPct < 0 {
		t.Fatalf("negative risk %.4f", got.EffectiveRiskPct)
	}
}

func TestRouteFailOpenOnEmpty(t *testing.T) {
	got := Route(baseCtx("XAUUSDc", nil))
	if got.Direction != DirHold {
		t.Fatalf("empty route %s", got.Direction)
	}
	if got.EffectiveRiskPct > MaxRiskPerTradePct {
		t.Fatalf("risk %.4f", got.EffectiveRiskPct)
	}
}
