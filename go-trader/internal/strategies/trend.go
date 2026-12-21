package strategies

import "fmt"

func evalEMAMTFTrend(s namedStrategy, ctx MarketContext) Signal {
	if len(ctx.Bars) < 50 {
		return holdSignal(s, "need 50 bars")
	}
	closes := closesOf(ctx.Bars)
	ema20 := computeEMA(closes, 20)
	ema50 := computeEMA(closes, 50)
	ema200 := computeEMA(closes, 200)
	last := len(closes) - 1
	slope := ema20[last] - ema20[last-3]
	if ema20[last] > ema50[last] && closes[last] >= ema200[last] && slope > 0 {
		conf := 0.62 + clamp((ema20[last]-ema50[last])/maxAbs(closes[last])*40, 0, 0.25)
		return fireSignal(s, DirBuy, conf, fmt.Sprintf("EMA20>EMA50 close>=EMA200 slope=%.4f", slope))
	}
	if ema20[last] < ema50[last] && closes[last] <= ema200[last] && slope < 0 {
		conf := 0.62 + clamp((ema50[last]-ema20[last])/maxAbs(closes[last])*40, 0, 0.25)
		return fireSignal(s, DirSell, conf, fmt.Sprintf("EMA20<EMA50 close<=EMA200 slope=%.4f", slope))
	}
	return holdSignal(s, "no MTF EMA alignment")
}

func evalDonchianTurtle(s namedStrategy, ctx MarketContext) Signal {
	if len(ctx.Bars) < 22 {
		return holdSignal(s, "need 22 bars")
	}
	prior := ctx.Bars[:len(ctx.Bars)-1]
	high, low := donchian(prior, 20)
	last := ctx.Bars[len(ctx.Bars)-1]
	if last.Close > high {
		return fireSignal(s, DirBuy, 0.70, fmt.Sprintf("close %.4f broke 20-bar high %.4f", last.Close, high))
	}
	if last.Close < low {
		return fireSignal(s, DirSell, 0.70, fmt.Sprintf("close %.4f broke 20-bar low %.4f", last.Close, low))
	}
	return holdSignal(s, "inside Donchian channel")
}

func evalCrossAssetMomentum(s namedStrategy, ctx MarketContext) Signal {
	if len(ctx.SecondaryBars) < 12 || len(ctx.Bars) < 12 {
		return holdSignal(s, "need primary and secondary bars")
	}
	sec := pctReturn(ctx.SecondaryBars, 10)
	pri := pctReturn(ctx.Bars, 10)
	if sec > 0.004 && pri > -0.001 {
		return fireSignal(s, DirBuy, 0.60+clamp(sec*8, 0, 0.2), fmt.Sprintf("secondary mom %.4f primary %.4f", sec, pri))
	}
	if sec < -0.004 && pri < 0.001 {
		return fireSignal(s, DirSell, 0.60+clamp(-sec*8, 0, 0.2), fmt.Sprintf("secondary mom %.4f primary %.4f", sec, pri))
	}
	return holdSignal(s, "cross-asset momentum muted")
}

func evalSwingCarry(s namedStrategy, ctx MarketContext) Signal {
	if len(ctx.Bars) < 50 {
		return holdSignal(s, "need 50 bars")
	}
	last := ctx.Bars[len(ctx.Bars)-1].Close
	h4 := ctx.Bars[len(ctx.Bars)-16].Close
	d1Look := 48
	if len(ctx.Bars) > 96 {
		d1Look = 96
	}
	d1 := ctx.Bars[len(ctx.Bars)-d1Look].Close
	if last > h4 && last > d1 {
		return fireSignal(s, DirBuy, 0.64, "H4/D1 swing carry up")
	}
	if last < h4 && last < d1 {
		return fireSignal(s, DirSell, 0.64, "H4/D1 swing carry down")
	}
	return holdSignal(s, "H4/D1 swing mixed")
}

func maxAbs(v float64) float64 {
	if v < 0 {
		return -v
	}
	if v == 0 {
		return 1e-9
	}
	return v
}
