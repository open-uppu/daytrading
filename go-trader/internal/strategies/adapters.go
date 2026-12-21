package strategies

import (
	"fmt"
	"math"
)

func evalM1MicroMomentum(s namedStrategy, ctx MarketContext) Signal {
	if len(ctx.Bars) < 12 {
		return holdSignal(s, "need 12 bars")
	}
	closes := closesOf(ctx.Bars)
	ema9 := computeEMA(closes, 9)
	n := len(closes)
	up := closes[n-1] > closes[n-2] && closes[n-2] > closes[n-3] && closes[n-1] > ema9[n-1]
	down := closes[n-1] < closes[n-2] && closes[n-2] < closes[n-3] && closes[n-1] < ema9[n-1]
	if up {
		return fireSignal(s, DirBuy, 0.58, "de-risked micro momentum up")
	}
	if down {
		return fireSignal(s, DirSell, 0.58, "de-risked micro momentum down")
	}
	return holdSignal(s, "no micro momentum")
}

func evalPostNewsImpulse(s namedStrategy, ctx MarketContext) Signal {
	if ctx.NewsSpikeActive {
		return holdSignal(s, "news spike still active; no pre-news straddle")
	}
	if ctx.NewsCooldownBars <= 0 || ctx.NewsCooldownBars > 12 {
		return holdSignal(s, "no recent post-news cooldown window")
	}
	if len(ctx.Bars) < 16 {
		return holdSignal(s, "need 16 bars")
	}
	ret := pctReturn(ctx.Bars, 3)
	if ret > 0.0015 {
		return fireSignal(s, DirBuy, 0.60, fmt.Sprintf("post-news impulse up cooldown=%d", ctx.NewsCooldownBars))
	}
	if ret < -0.0015 {
		return fireSignal(s, DirSell, 0.60, fmt.Sprintf("post-news impulse down cooldown=%d", ctx.NewsCooldownBars))
	}
	return holdSignal(s, "post-news impulse muted")
}

func evalBoundedGrid(s namedStrategy, ctx MarketContext) Signal {
	if len(ctx.Bars) < 20 {
		return holdSignal(s, "need 20 bars")
	}
	window := ctx.Bars
	if len(window) > 40 {
		window = window[len(window)-40:]
	}
	high, low := donchian(window, len(window))
	span := high - low
	if span <= 0 {
		return holdSignal(s, "flat range")
	}
	last := window[len(window)-1].Close
	pos := (last - low) / span
	if pos <= 0.28 {
		return fireSignal(s, DirBuy, 0.55, "bounded grid lower band; no martingale")
	}
	if pos >= 0.72 {
		return fireSignal(s, DirSell, 0.55, "bounded grid upper band; no martingale")
	}
	return holdSignal(s, "grid mid-range")
}

func evalPyramidAddon(s namedStrategy, ctx MarketContext) Signal {
	if len(ctx.Bars) < 30 {
		return holdSignal(s, "need 30 bars")
	}
	closes := closesOf(ctx.Bars)
	ema20 := computeEMA(closes, 20)
	ema50 := computeEMA(closes, 50)
	n := len(ctx.Bars)
	hh := ctx.Bars[n-1].High > ctx.Bars[n-2].High && ctx.Bars[n-2].High > ctx.Bars[n-3].High
	ll := ctx.Bars[n-1].Low < ctx.Bars[n-2].Low && ctx.Bars[n-2].Low < ctx.Bars[n-3].Low
	if ema20[n-1] > ema50[n-1] && hh && closes[n-1] > ema20[n-1] {
		return fireSignal(s, DirBuy, 0.57, "trend continuation add-on; no all-in")
	}
	if ema20[n-1] < ema50[n-1] && ll && closes[n-1] < ema20[n-1] {
		return fireSignal(s, DirSell, 0.57, "trend continuation add-on; no all-in")
	}
	return holdSignal(s, "no confirmed pyramid continuation")
}

func evalSpreadFade(s namedStrategy, ctx MarketContext) Signal {
	normal := ctx.NormalSpread
	if normal <= 0 {
		normal = DefaultNormalSpread(ctx.Symbol)
	}
	if ctx.Spread > normal*SpreadFadeMultiplier {
		return holdSignal(s, "spread too wide for imbalance fade")
	}
	if len(ctx.Bars) < 8 {
		return holdSignal(s, "need 8 bars")
	}
	last := ctx.Bars[len(ctx.Bars)-1]
	atr := lastFinite(computeATR(ctx.Bars, 14))
	body := last.Close - last.Open
	if atr <= 0 {
		atr = math.Abs(body)
	}
	if body > atr*0.8 {
		return fireSignal(s, DirSell, 0.56, "fade upside spread/impulse imbalance")
	}
	if body < -atr*0.8 {
		return fireSignal(s, DirBuy, 0.56, "fade downside spread/impulse imbalance")
	}
	return holdSignal(s, "no fade imbalance")
}

func evalGoldBTCZScore(s namedStrategy, ctx MarketContext) Signal {
	if len(ctx.Bars) < 30 || len(ctx.SecondaryBars) < 30 {
		return holdSignal(s, "need both XAU and BTC bars")
	}
	n := len(ctx.Bars)
	if len(ctx.SecondaryBars) < n {
		n = len(ctx.SecondaryBars)
	}
	pri := ctx.Bars[len(ctx.Bars)-n:]
	sec := ctx.SecondaryBars[len(ctx.SecondaryBars)-n:]
	ratio := make([]float64, n)
	for i := 0; i < n; i++ {
		if sec[i].Close == 0 {
			return holdSignal(s, "invalid secondary close")
		}
		ratio[i] = pri[i].Close / sec[i].Close
	}
	look := 20
	window := ratio[n-look:]
	mean := 0.0
	for _, v := range window {
		mean += v
	}
	mean /= float64(look)
	var ss float64
	for _, v := range window {
		d := v - mean
		ss += d * d
	}
	sd := math.Sqrt(ss / float64(look))
	if sd == 0 {
		return holdSignal(s, "zero z-score variance")
	}
	z := (ratio[n-1] - mean) / sd
	if z >= 1.4 {
		return fireSignal(s, DirSell, 0.60, fmt.Sprintf("primary rich vs pair z=%.2f", z))
	}
	if z <= -1.4 {
		return fireSignal(s, DirBuy, 0.60, fmt.Sprintf("primary cheap vs pair z=%.2f", z))
	}
	return holdSignal(s, fmt.Sprintf("z-score %.2f inside band", z))
}
