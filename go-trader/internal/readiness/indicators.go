package readiness

import "math"

// Bar is one OHLCV candle used by readiness scoring.
type Bar struct {
	Timestamp any
	Open      float64
	High      float64
	Low       float64
	Close     float64
	Volume    float64
}

// Indicators holds the last-bar values used by Strategy D.
type Indicators struct {
	Close    float64
	EMA20    float64
	EMA50    float64
	EMA200   float64
	PrevEMA20 float64
	PrevEMA50 float64
	RSI      float64
	ATR      float64
}

func computeEMA(values []float64, span int) []float64 {
	out := make([]float64, len(values))
	if len(values) == 0 {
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

func bfill(values []float64) []float64 {
	out := append([]float64(nil), values...)
	next := math.NaN()
	for i := len(out) - 1; i >= 0; i-- {
		if finite(out[i]) {
			next = out[i]
			continue
		}
		if finite(next) {
			out[i] = next
		}
	}
	return out
}

func computeATR(bars []Bar, period int) []float64 {
	tr := trueRange(bars)
	atr := bfill(rollingMean(tr, period))
	if len(atr) == 0 {
		return atr
	}
	if !finite(atr[len(atr)-1]) {
		mean := 0.0
		for _, v := range tr {
			mean += v
		}
		if len(tr) > 0 {
			mean /= float64(len(tr))
		}
		for i := range atr {
			if !finite(atr[i]) {
				atr[i] = mean
			}
		}
	}
	return atr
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
		rsi[i] = math.NaN()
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
	rsi = bfill(rsi)
	for i := range rsi {
		if !finite(rsi[i]) {
			rsi[i] = 50
		}
	}
	return rsi
}

type framed struct {
	bars   []Bar
	ema20  []float64
	ema50  []float64
	ema200 []float64
	atr    []float64
	rsi    []float64
}

func computeAll(bars []Bar) framed {
	closes := make([]float64, len(bars))
	for i, bar := range bars {
		closes[i] = bar.Close
	}
	return framed{
		bars:   bars,
		ema20:  computeEMA(closes, 20),
		ema50:  computeEMA(closes, 50),
		ema200: computeEMA(closes, 200),
		atr:    computeATR(bars, 14),
		rsi:    computeRSI(closes, 14),
	}
}

func lastIndicators(f framed) (Indicators, bool) {
	n := len(f.bars)
	if n < 2 {
		return Indicators{}, false
	}
	ind := Indicators{
		Close:     f.bars[n-1].Close,
		EMA20:     f.ema20[n-1],
		EMA50:     f.ema50[n-1],
		EMA200:    f.ema200[n-1],
		PrevEMA20: f.ema20[n-2],
		PrevEMA50: f.ema50[n-2],
		RSI:       f.rsi[n-1],
		ATR:       f.atr[n-1],
	}
	if !finite(ind.Close) || !finite(ind.EMA20) || !finite(ind.EMA50) || !finite(ind.EMA200) ||
		!finite(ind.PrevEMA20) || !finite(ind.PrevEMA50) || !finite(ind.RSI) || !finite(ind.ATR) {
		return Indicators{}, false
	}
	return ind, true
}

func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func finitePtr(v float64) *float64 {
	if !finite(v) {
		return nil
	}
	copied := v
	return &copied
}
