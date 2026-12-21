package strategies

import (
	"fmt"

	"daytrad/go-trader/internal/patterns"
)

func evalSRBounce(s namedStrategy, ctx MarketContext) Signal {
	if len(ctx.Bars) < 20 {
		return holdSignal(s, "need 20 bars")
	}
	look := ctx.Bars
	if len(look) > 40 {
		look = look[len(look)-40:]
	}
	high, low := donchian(look[:len(look)-1], len(look)-1)
	last := look[len(look)-1]
	atr := lastFinite(computeATR(ctx.Bars, 14))
	if atr <= 0 {
		atr = (high - low) / 8
	}
	nearSupport := last.Low <= low+atr*0.35
	nearResist := last.High >= high-atr*0.35
	bullReject := last.Close > last.Open && (last.Close-last.Low) > (last.High-last.Close)
	bearReject := last.Close < last.Open && (last.High-last.Close) > (last.Close-last.Low)
	if nearSupport && (bullReject || last.Close > low) {
		return fireSignal(s, DirBuy, 0.63, fmt.Sprintf("bounce from demand %.4f", low))
	}
	if nearResist && (bearReject || last.Close < high) {
		return fireSignal(s, DirSell, 0.63, fmt.Sprintf("reject supply %.4f", high))
	}
	return holdSignal(s, "no S/R bounce")
}

func evalSMCICT(s namedStrategy, ctx MarketContext) Signal {
	pbars := make([]patterns.Bar, 0, len(ctx.Bars))
	for _, b := range ctx.Bars {
		pbars = append(pbars, patterns.Bar{Open: b.Open, High: b.High, Low: b.Low, Close: b.Close})
	}
	hits := patterns.DetectAll(pbars)
	var bull, bear *patterns.Result
	for i := range hits {
		hit := hits[i]
		if hit.Mitigated {
			continue
		}
		switch hit.Name {
		case "fvg_bull", "order_block_bull", "liquidity_sweep_bull":
			if bull == nil || hit.Confidence > bull.Confidence {
				copied := hit
				bull = &copied
			}
		case "fvg_bear", "order_block_bear", "liquidity_sweep_bear":
			if bear == nil || hit.Confidence > bear.Confidence {
				copied := hit
				bear = &copied
			}
		}
	}
	if bull != nil && (bear == nil || bull.Confidence >= bear.Confidence) {
		return fireSignal(s, DirBuy, bull.Confidence, "unmitigated "+bull.Name)
	}
	if bear != nil {
		return fireSignal(s, DirSell, bear.Confidence, "unmitigated "+bear.Name)
	}
	return holdSignal(s, "no unmitigated FVG/OB/sweep")
}

func evalBollingerRSI(s namedStrategy, ctx MarketContext) Signal {
	if len(ctx.Bars) < 21 {
		return holdSignal(s, "need 21 bars")
	}
	closes := closesOf(ctx.Bars)
	_, upper, lower, _ := bollinger(closes, 20, 2.0)
	rsi := computeRSI(closes, 14)
	last := closes[len(closes)-1]
	r := rsi[len(rsi)-1]
	if last <= lower && r < 35 {
		return fireSignal(s, DirBuy, 0.68, fmt.Sprintf("BB lower + RSI %.1f", r))
	}
	if last >= upper && r > 65 {
		return fireSignal(s, DirSell, 0.68, fmt.Sprintf("BB upper + RSI %.1f", r))
	}
	return holdSignal(s, "no BB/RSI extreme")
}

func evalVWAPMeanRev(s namedStrategy, ctx MarketContext) Signal {
	if len(ctx.Bars) < 20 {
		return holdSignal(s, "need 20 bars")
	}
	window := ctx.Bars
	if len(window) > 40 {
		window = window[len(window)-40:]
	}
	vw := vwap(window)
	atr := lastFinite(computeATR(ctx.Bars, 14))
	last := ctx.Bars[len(ctx.Bars)-1].Close
	if atr <= 0 {
		atr = maxAbs(last) * 0.001
	}
	if last < vw-atr*0.8 {
		return fireSignal(s, DirBuy, 0.61, fmt.Sprintf("close %.4f below VWAP %.4f", last, vw))
	}
	if last > vw+atr*0.8 {
		return fireSignal(s, DirSell, 0.61, fmt.Sprintf("close %.4f above VWAP %.4f", last, vw))
	}
	return holdSignal(s, "near VWAP")
}
