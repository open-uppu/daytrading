package strategies

import "fmt"

func evalATRSqueezeBreakout(s namedStrategy, ctx MarketContext) Signal {
	if len(ctx.Bars) < 30 {
		return holdSignal(s, "need 30 bars")
	}
	closes := closesOf(ctx.Bars)
	widths := bbWidthSeries(closes, 20, 2.0)
	atr := lastFinite(computeATR(ctx.Bars, 14))
	if !isBreakoutSqueeze(ctx.Bars, closes, widths, atr) {
		// Still allow a clean band break after recent compression.
		n := len(closes)
		_, upper, lower, _ := bollinger(closes[:n-1], 20, 2.0)
		last := ctx.Bars[n-1]
		compressed := false
		avg := 0.0
		c := 0
		for i := n - 15; i < n-3; i++ {
			if i >= 0 && widths[i] > 0 {
				avg += widths[i]
				c++
			}
		}
		if c > 0 {
			avg /= float64(c)
			compressed = avg > 0 && widths[n-4] > 0 && widths[n-4] <= avg*0.85
		}
		if compressed && last.Close > upper {
			return fireSignal(s, DirBuy, 0.71, "squeeze upside band break")
		}
		if compressed && last.Close < lower {
			return fireSignal(s, DirSell, 0.71, "squeeze downside band break")
		}
		return holdSignal(s, "no squeeze breakout")
	}
	_, upper, lower, _ := bollinger(closes[:len(closes)-1], 20, 2.0)
	last := ctx.Bars[len(ctx.Bars)-1]
	if last.Close >= upper || last.Close > ctx.Bars[len(ctx.Bars)-2].High {
		return fireSignal(s, DirBuy, 0.74, fmt.Sprintf("ATR squeeze breakout up close=%.4f", last.Close))
	}
	if last.Close <= lower || last.Close < ctx.Bars[len(ctx.Bars)-2].Low {
		return fireSignal(s, DirSell, 0.74, fmt.Sprintf("ATR squeeze breakout down close=%.4f", last.Close))
	}
	return holdSignal(s, "squeeze without directional close")
}

func evalOpeningRangeBreakout(s namedStrategy, ctx MarketContext) Signal {
	if len(ctx.Bars) < 12 {
		return holdSignal(s, "need 12 bars")
	}
	window := ctx.Bars
	if len(window) > 32 {
		window = window[len(window)-32:]
	}
	orBars := 4
	high, low := donchian(window[:orBars], orBars)
	last := window[len(window)-1]
	if last.Close > high {
		return fireSignal(s, DirBuy, 0.66, fmt.Sprintf("ORB high %.4f broken", high))
	}
	if last.Close < low {
		return fireSignal(s, DirSell, 0.66, fmt.Sprintf("ORB low %.4f broken", low))
	}
	return holdSignal(s, "inside opening range")
}
