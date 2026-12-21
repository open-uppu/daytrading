package strategies

type namedStrategy struct {
	id       string
	family   string
	regimes  []Regime
	derisked bool
	eval     func(namedStrategy, MarketContext) Signal
}

func (s namedStrategy) ID() string               { return s.id }
func (s namedStrategy) Family() string           { return s.family }
func (s namedStrategy) AllowedRegimes() []Regime { return append([]Regime(nil), s.regimes...) }
func (s namedStrategy) DeRisked() bool           { return s.derisked }
func (s namedStrategy) Evaluate(ctx MarketContext) (sig Signal) {
	defer func() {
		if recover() != nil {
			sig = holdSignal(s, "evaluate fail-open")
		}
	}()
	ctx.Bars = cleanBars(ctx.Bars)
	ctx.SecondaryBars = cleanBars(ctx.SecondaryBars)
	if len(ctx.Bars) < 8 {
		return holdSignal(s, "insufficient bars")
	}
	return s.eval(s, ctx)
}

func trendRegimes() []Regime {
	return []Regime{RegimeTrending}
}

func rangeRegimes() []Regime {
	return []Regime{RegimeSidewaysRanging}
}

func breakoutRegimes() []Regime {
	return []Regime{RegimeBreakoutSqueeze}
}

// AllStrategies returns the 16 world strategy families in catalog order.
func AllStrategies() []Strategy {
	items := []namedStrategy{
		{id: "ema_mtf_trend", family: "trend", regimes: trendRegimes(), eval: evalEMAMTFTrend},
		{id: "donchian_turtle", family: "trend", regimes: trendRegimes(), eval: evalDonchianTurtle},
		{id: "cross_asset_momentum", family: "trend", regimes: trendRegimes(), eval: evalCrossAssetMomentum},
		{id: "swing_carry_h4d1", family: "trend", regimes: trendRegimes(), eval: evalSwingCarry},
		{id: "sr_supply_demand_bounce", family: "meanrev", regimes: rangeRegimes(), eval: evalSRBounce},
		{id: "smc_ict_sweep_fvg", family: "meanrev", regimes: rangeRegimes(), eval: evalSMCICT},
		{id: "bollinger_rsi_mean_rev", family: "meanrev", regimes: rangeRegimes(), eval: evalBollingerRSI},
		{id: "vwap_mean_rev", family: "meanrev", regimes: rangeRegimes(), eval: evalVWAPMeanRev},
		{id: "atr_squeeze_breakout", family: "breakout", regimes: breakoutRegimes(), eval: evalATRSqueezeBreakout},
		{id: "opening_range_breakout", family: "breakout", regimes: breakoutRegimes(), eval: evalOpeningRangeBreakout},
		{id: "m1_micro_momentum", family: "adapter", regimes: []Regime{RegimeTrending, RegimeBreakoutSqueeze}, derisked: true, eval: evalM1MicroMomentum},
		{id: "post_news_impulse", family: "adapter", regimes: []Regime{RegimeTrending, RegimeBreakoutSqueeze}, derisked: true, eval: evalPostNewsImpulse},
		{id: "bounded_grid_reversion", family: "adapter", regimes: rangeRegimes(), derisked: true, eval: evalBoundedGrid},
		{id: "pyramid_addon_signal", family: "adapter", regimes: trendRegimes(), derisked: true, eval: evalPyramidAddon},
		{id: "spread_imbalance_fade", family: "adapter", regimes: []Regime{RegimeSidewaysRanging, RegimeTrending}, derisked: true, eval: evalSpreadFade},
		{id: "gold_btc_zscore_arb", family: "adapter", regimes: []Regime{RegimeSidewaysRanging, RegimeTrending}, derisked: true, eval: evalGoldBTCZScore},
	}
	out := make([]Strategy, len(items))
	for i := range items {
		out[i] = items[i]
	}
	return out
}
