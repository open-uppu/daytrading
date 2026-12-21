package strategies

import (
	"math"
	"testing"
)

func TestCatalogHasAll16Strategies(t *testing.T) {
	want := []string{
		"ema_mtf_trend",
		"donchian_turtle",
		"cross_asset_momentum",
		"swing_carry_h4d1",
		"sr_supply_demand_bounce",
		"smc_ict_sweep_fvg",
		"bollinger_rsi_mean_rev",
		"vwap_mean_rev",
		"atr_squeeze_breakout",
		"opening_range_breakout",
		"m1_micro_momentum",
		"post_news_impulse",
		"bounded_grid_reversion",
		"pyramid_addon_signal",
		"spread_imbalance_fade",
		"gold_btc_zscore_arb",
	}
	got := AllStrategies()
	if len(got) != 16 {
		t.Fatalf("catalog size %d, want 16", len(got))
	}
	seen := map[string]bool{}
	for i, s := range got {
		if s.ID() != want[i] {
			t.Fatalf("strategy[%d]=%s want %s", i, s.ID(), want[i])
		}
		if s.Family() == "" {
			t.Fatalf("%s missing family", s.ID())
		}
		if len(s.AllowedRegimes()) == 0 {
			t.Fatalf("%s missing allowed regimes", s.ID())
		}
		if seen[s.ID()] {
			t.Fatalf("duplicate %s", s.ID())
		}
		seen[s.ID()] = true
		for _, r := range s.AllowedRegimes() {
			if r == RegimeNewsPause {
				t.Fatalf("%s must not be allowed during news pause", s.ID())
			}
		}
	}
}

func TestAdapterStrategiesAreDeRisked(t *testing.T) {
	adapters := []string{
		"m1_micro_momentum",
		"post_news_impulse",
		"bounded_grid_reversion",
		"pyramid_addon_signal",
		"spread_imbalance_fade",
		"gold_btc_zscore_arb",
	}
	for _, id := range adapters {
		s := findStrategy(id)
		if s == nil {
			t.Fatalf("missing %s", id)
		}
		if !s.DeRisked() {
			t.Fatalf("%s should be de-risked", id)
		}
	}
	for _, id := range []string{"ema_mtf_trend", "bollinger_rsi_mean_rev", "atr_squeeze_breakout"} {
		s := findStrategy(id)
		if s.DeRisked() {
			t.Fatalf("%s should not be de-risked", id)
		}
	}
}

func TestEveryStrategyFailOpenOnEmptyBars(t *testing.T) {
	ctx := baseCtx("XAUUSDc", nil)
	for _, s := range AllStrategies() {
		sig := s.Evaluate(ctx)
		if sig.StrategyID != s.ID() {
			t.Fatalf("%s id mismatch %s", s.ID(), sig.StrategyID)
		}
		if sig.Direction != DirHold {
			t.Fatalf("%s empty bars should HOLD, got %s (%s)", s.ID(), sig.Direction, sig.Reason)
		}
		if sig.Confidence < 0 || sig.Confidence > 1 {
			t.Fatalf("%s confidence %v", s.ID(), sig.Confidence)
		}
	}
}

func TestEveryStrategyEvaluateDoesNotPanicOnNaN(t *testing.T) {
	bars := trendBars(60, 100, 0.5)
	bars[10].Close = math.NaN()
	bars[11].High = math.Inf(1)
	ctx := baseCtx("XAUUSDc", bars)
	ctx.SecondaryBars = trendBars(60, 45000, 10)
	for _, s := range AllStrategies() {
		sig := s.Evaluate(ctx)
		if sig.Direction != DirBuy && sig.Direction != DirSell && sig.Direction != DirHold {
			t.Fatalf("%s bad direction %s", s.ID(), sig.Direction)
		}
	}
}
