package strategies

import (
	"math"
	"strings"
)

func normalizeSymbol(symbol string) string {
	token := strings.ToUpper(strings.TrimSpace(symbol))
	switch token {
	case "XAUUSDC", "XAUUSD", "XAU":
		return "XAUUSDc"
	case "BTCUSDC", "BTCUSD", "BTC":
		return "BTCUSDc"
	default:
		return strings.TrimSpace(symbol)
	}
}

func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func closesOf(bars []Bar) []float64 {
	out := make([]float64, len(bars))
	for i, b := range bars {
		out[i] = b.Close
	}
	return out
}

func computeEMA(values []float64, span int) []float64 {
	out := make([]float64, len(values))
	if len(values) == 0 || span <= 0 {
		return out
	}
	alpha := 2.0 / (float64(span) + 1.0)
	out[0] = values[0]
	for i := 1; i < len(values); i++ {
		out[i] = alpha*values[i] + (1.0-alpha)*out[i-1]
	}
	return out
}

func trueRange(bars []Bar) []float64 {
	tr := make([]float64, len(bars))
	for i, bar := range bars {
		hl := bar.High - bar.Low
		if i == 0 {
			tr[i] = hl
			continue
		}
		prev := bars[i-1].Close
		tr[i] = math.Max(hl, math.Max(math.Abs(bar.High-prev), math.Abs(bar.Low-prev)))
	}
	return tr
}

func rollingMean(values []float64, period int) []float64 {
	out := make([]float64, len(values))
	for i := range out {
		out[i] = math.NaN()
	}
	if period <= 0 {
		return out
	}
	sum := 0.0
	for i, v := range values {
		sum += v
		if i >= period {
			sum -= values[i-period]
		}
		if i >= period-1 {
			out[i] = sum / float64(period)
		}
	}
	return out
}

func lastFinite(values []float64) float64 {
	for i := len(values) - 1; i >= 0; i-- {
		if finite(values[i]) {
			return values[i]
		}
	}
	return 0
}

func computeATR(bars []Bar, period int) []float64 {
	return rollingMean(trueRange(bars), period)
}

func computeRSI(closes []float64, period int) []float64 {
	n := len(closes)
	gain := make([]float64, n)
	loss := make([]float64, n)
	for i := 1; i < n; i++ {
		delta := closes[i] - closes[i-1]
		if delta > 0 {
			gain[i] = delta
		} else if delta < 0 {
			loss[i] = -delta
		}
	}
	avgGain := rollingMean(gain, period)
	avgLoss := rollingMean(loss, period)
	rsi := make([]float64, n)
	for i := range rsi {
		rsi[i] = 50
		if !finite(avgGain[i]) || !finite(avgLoss[i]) {
			continue
		}
		denom := avgLoss[i]
		if denom == 0 {
			denom = 0.00001
		}
		rs := avgGain[i] / denom
		rsi[i] = 100 - (100 / (1 + rs))
	}
	return rsi
}

func computeADX(bars []Bar, period int) float64 {
	n := len(bars)
	if n < period+2 || period <= 0 {
		return 0
	}
	plusDM := make([]float64, n)
	minusDM := make([]float64, n)
	tr := trueRange(bars)
	for i := 1; i < n; i++ {
		up := bars[i].High - bars[i-1].High
		down := bars[i-1].Low - bars[i].Low
		if up > down && up > 0 {
			plusDM[i] = up
		}
		if down > up && down > 0 {
			minusDM[i] = down
		}
	}
	atr := rollingMean(tr, period)
	pDM := rollingMean(plusDM, period)
	mDM := rollingMean(minusDM, period)
	dx := make([]float64, n)
	for i := range dx {
		dx[i] = math.NaN()
		if !finite(atr[i]) || atr[i] == 0 || !finite(pDM[i]) || !finite(mDM[i]) {
			continue
		}
		pDI := 100 * pDM[i] / atr[i]
		mDI := 100 * mDM[i] / atr[i]
		sum := pDI + mDI
		if sum == 0 {
			dx[i] = 0
			continue
		}
		dx[i] = 100 * math.Abs(pDI-mDI) / sum
	}
	sum := 0.0
	count := 0
	start := n - period
	if start < 0 {
		start = 0
	}
	for i := start; i < n; i++ {
		if finite(dx[i]) {
			sum += dx[i]
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}

func bollinger(closes []float64, period int, k float64) (mid, upper, lower, width float64) {
	if len(closes) < period || period <= 0 {
		return 0, 0, 0, 0
	}
	window := closes[len(closes)-period:]
	sum := 0.0
	for _, v := range window {
		sum += v
	}
	mid = sum / float64(period)
	var ss float64
	for _, v := range window {
		d := v - mid
		ss += d * d
	}
	sd := math.Sqrt(ss / float64(period))
	upper = mid + k*sd
	lower = mid - k*sd
	if mid != 0 {
		width = (upper - lower) / math.Abs(mid)
	}
	return mid, upper, lower, width
}

func bbWidthSeries(closes []float64, period int, k float64) []float64 {
	out := make([]float64, len(closes))
	for i := range out {
		if i+1 < period {
			continue
		}
		_, _, _, w := bollinger(closes[:i+1], period, k)
		out[i] = w
	}
	return out
}

func donchian(bars []Bar, period int) (high, low float64) {
	if len(bars) == 0 {
		return 0, 0
	}
	start := 0
	if len(bars) > period {
		start = len(bars) - period
	}
	high = bars[start].High
	low = bars[start].Low
	for i := start; i < len(bars); i++ {
		if bars[i].High > high {
			high = bars[i].High
		}
		if bars[i].Low < low {
			low = bars[i].Low
		}
	}
	return high, low
}

func vwap(bars []Bar) float64 {
	var pv, vol float64
	for _, b := range bars {
		typical := (b.High + b.Low + b.Close) / 3
		v := b.Volume
		if v <= 0 {
			v = 1
		}
		pv += typical * v
		vol += v
	}
	if vol == 0 {
		return 0
	}
	return pv / vol
}

func pctReturn(bars []Bar, lookback int) float64 {
	if len(bars) <= lookback || lookback <= 0 {
		return 0
	}
	prev := bars[len(bars)-1-lookback].Close
	if prev == 0 {
		return 0
	}
	return (bars[len(bars)-1].Close - prev) / math.Abs(prev)
}

func holdSignal(s Strategy, reason string) Signal {
	return Signal{
		StrategyID:     s.ID(),
		Family:         s.Family(),
		Direction:      DirHold,
		Confidence:     0,
		AllowedRegimes: s.AllowedRegimes(),
		DeRisked:       s.DeRisked(),
		Reason:         reason,
	}
}

func fireSignal(s Strategy, dir Direction, conf float64, reason string) Signal {
	if s.DeRisked() && conf > 0.72 {
		conf = 0.72
	}
	return Signal{
		StrategyID:     s.ID(),
		Family:         s.Family(),
		Direction:      dir,
		Confidence:     clamp(conf, 0, 1),
		AllowedRegimes: s.AllowedRegimes(),
		DeRisked:       s.DeRisked(),
		Reason:         reason,
	}
}

func cleanBars(bars []Bar) []Bar {
	out := make([]Bar, 0, len(bars))
	for _, b := range bars {
		if !finite(b.Open) || !finite(b.High) || !finite(b.Low) || !finite(b.Close) {
			continue
		}
		if b.High < b.Low {
			continue
		}
		out = append(out, b)
	}
	return out
}

func spreadRatio(spread, normal float64) float64 {
	if normal <= 0 {
		return 0
	}
	if spread < 0 {
		spread = 0
	}
	return spread / normal
}
