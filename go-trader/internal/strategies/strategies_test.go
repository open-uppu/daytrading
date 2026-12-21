package strategies

import "testing"

func TestTrendGroupCanFireOnUptrend(t *testing.T) {
	bars := trendBars(90, 3500, 2.4)
	btc := trendBars(90, 44000, 25)
	ctx := baseCtx("XAUUSDc", bars)
	ctx.SecondaryBars = btc
	for _, id := range []string{"ema_mtf_trend", "donchian_turtle", "cross_asset_momentum", "swing_carry_h4d1"} {
		s := findStrategy(id)
		sig := s.Evaluate(ctx)
		if sig.Direction != DirBuy && sig.Direction != DirHold {
			t.Fatalf("%s uptrend got %s (%s)", id, sig.Direction, sig.Reason)
		}
		if !containsRegime(s.AllowedRegimes(), RegimeTrending) {
			t.Fatalf("%s should allow TRENDING", id)
		}
	}
	ema := findStrategy("ema_mtf_trend").Evaluate(ctx)
	if ema.Direction != DirBuy {
		t.Fatalf("ema_mtf_trend should BUY strong uptrend, got %s (%s)", ema.Direction, ema.Reason)
	}
}

func TestMeanRevGroupAllowedInSideways(t *testing.T) {
	bars := rangeBars(90, 3600, 3.5)
	// Force last close to the lower band / support area.
	bars[len(bars)-1].Close = 3594
	bars[len(bars)-1].Low = 3593.5
	bars[len(bars)-1].Open = 3596
	ctx := baseCtx("XAUUSDc", bars)
	for _, id := range []string{"sr_supply_demand_bounce", "smc_ict_sweep_fvg", "bollinger_rsi_mean_rev", "vwap_mean_rev"} {
		s := findStrategy(id)
		if !containsRegime(s.AllowedRegimes(), RegimeSidewaysRanging) {
			t.Fatalf("%s should allow SIDEWAYS_RANGING", id)
		}
		sig := s.Evaluate(ctx)
		if sig.Direction != DirBuy && sig.Direction != DirSell && sig.Direction != DirHold {
			t.Fatalf("%s bad dir %s", id, sig.Direction)
		}
	}
}

func TestSMCInspectsUnmitigatedFVG(t *testing.T) {
	ctx := baseCtx("XAUUSDc", fvgBullBars())
	sig := findStrategy("smc_ict_sweep_fvg").Evaluate(ctx)
	if sig.Direction != DirBuy && sig.Direction != DirHold {
		t.Fatalf("bull FVG should not SELL: %s %s", sig.Direction, sig.Reason)
	}
	if sig.Reason == "" {
		t.Fatal("smc reason required")
	}
}

func TestBreakoutGroupAllowedInSqueeze(t *testing.T) {
	ctx := baseCtx("XAUUSDc", squeezeThenBreakout(80, 3600))
	for _, id := range []string{"atr_squeeze_breakout", "opening_range_breakout"} {
		s := findStrategy(id)
		if !containsRegime(s.AllowedRegimes(), RegimeBreakoutSqueeze) {
			t.Fatalf("%s should allow BREAKOUT_SQUEEZE", id)
		}
		sig := s.Evaluate(ctx)
		if sig.Direction != DirBuy && sig.Direction != DirHold {
			t.Fatalf("%s squeeze breakout got %s (%s)", id, sig.Direction, sig.Reason)
		}
	}
	atr := findStrategy("atr_squeeze_breakout").Evaluate(ctx)
	if atr.Direction != DirBuy {
		t.Fatalf("atr_squeeze_breakout should BUY upside impulse, got %s (%s)", atr.Direction, atr.Reason)
	}
}

func TestPostNewsNeverFiresDuringSpike(t *testing.T) {
	ctx := baseCtx("XAUUSDc", trendBars(80, 3500, 2.0))
	ctx.NewsSpikeActive = true
	sig := findStrategy("post_news_impulse").Evaluate(ctx)
	if sig.Direction != DirHold {
		t.Fatalf("pre-news/during spike must HOLD, got %s", sig.Direction)
	}
}

func TestPostNewsCanFireAfterCooldown(t *testing.T) {
	ctx := baseCtx("XAUUSDc", trendBars(80, 3500, 2.0))
	ctx.NewsSpikeActive = false
	ctx.NewsCooldownBars = 4
	sig := findStrategy("post_news_impulse").Evaluate(ctx)
	if sig.Direction != DirBuy && sig.Direction != DirHold {
		t.Fatalf("post news got %s", sig.Direction)
	}
	if !sig.DeRisked {
		t.Fatal("post_news_impulse must be de-risked")
	}
}

func TestSpreadImbalanceFadeRequiresTightSpread(t *testing.T) {
	ctx := baseCtx("XAUUSDc", trendBars(60, 3600, -1.5))
	ctx.Spread = DefaultXAUSpread * 1.5
	sig := findStrategy("spread_imbalance_fade").Evaluate(ctx)
	if sig.Direction != DirHold {
		t.Fatalf("wide spread should HOLD fade, got %s", sig.Direction)
	}
	ctx.Spread = DefaultXAUSpread * 1.0
	sig = findStrategy("spread_imbalance_fade").Evaluate(ctx)
	if sig.Direction != DirBuy && sig.Direction != DirSell && sig.Direction != DirHold {
		t.Fatalf("bad dir %s", sig.Direction)
	}
}

func TestGoldBTCZScoreUsesSecondaryBars(t *testing.T) {
	ctx := baseCtx("XAUUSDc", trendBars(80, 3600, 0.2))
	sig := findStrategy("gold_btc_zscore_arb").Evaluate(ctx)
	if sig.Direction != DirHold {
		t.Fatalf("missing secondary bars should HOLD, got %s", sig.Direction)
	}
	ctx.SecondaryBars = trendBars(80, 45000, 40)
	sig = findStrategy("gold_btc_zscore_arb").Evaluate(ctx)
	if sig.Direction != DirBuy && sig.Direction != DirSell && sig.Direction != DirHold {
		t.Fatalf("bad dir %s", sig.Direction)
	}
}

func TestBoundedGridDoesNotMartingale(t *testing.T) {
	s := findStrategy("bounded_grid_reversion")
	if !s.DeRisked() {
		t.Fatal("grid adapter must be de-risked")
	}
	sig := s.Evaluate(baseCtx("XAUUSDc", rangeBars(80, 3600, 2.0)))
	if sig.Confidence > 0.75 {
		t.Fatalf("grid confidence too high %.2f", sig.Confidence)
	}
}

func TestPyramidAddonRequiresTrendContinuation(t *testing.T) {
	s := findStrategy("pyramid_addon_signal")
	if !s.DeRisked() {
		t.Fatal("pyramid adapter must be de-risked")
	}
	sig := s.Evaluate(baseCtx("XAUUSDc", rangeBars(80, 3600, 1.2)))
	if sig.Direction != DirHold && sig.Confidence > 0.8 {
		t.Fatalf("range pyramid too aggressive %s %.2f", sig.Direction, sig.Confidence)
	}
}

func containsRegime(list []Regime, want Regime) bool {
	for _, r := range list {
		if r == want {
			return true
		}
	}
	return false
}
