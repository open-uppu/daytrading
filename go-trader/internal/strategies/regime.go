package strategies

import "fmt"

const (
	adxTrendMin     = 22.0
	emaSepATRMin    = 0.25
	emaSlopeATRMin  = 0.08
	squeezeLookback = 12
)

// Classify maps live bars, spread, and news into one of four regimes.
func Classify(ctx MarketContext) (report RegimeReport) {
	defer func() {
		if recover() != nil {
			report = RegimeReport{Regime: RegimeSidewaysRanging, Reason: "classifier fail-open"}
		}
	}()
	normal := ctx.NormalSpread
	if normal <= 0 {
		normal = DefaultNormalSpread(ctx.Symbol)
	}
	ratio := spreadRatio(ctx.Spread, normal)
	report.SpreadRatio = ratio
	report.NewsSpikeActive = ctx.NewsSpikeActive

	if ctx.NewsSpikeActive {
		report.Regime = RegimeNewsPause
		report.Reason = "news spike active"
		return report
	}
	if ctx.Spread > normal*SpreadCapMultiplier {
		report.Regime = RegimeNewsPause
		report.Reason = fmt.Sprintf("spread %.4f > cap %.4f", ctx.Spread, normal*SpreadCapMultiplier)
		return report
	}

	bars := cleanBars(ctx.Bars)
	if len(bars) < 30 {
		report.Regime = RegimeSidewaysRanging
		report.Reason = "insufficient bars; default ranging"
		return report
	}

	closes := closesOf(bars)
	ema20 := computeEMA(closes, 20)
	ema50 := computeEMA(closes, 50)
	atr := lastFinite(computeATR(bars, 14))
	if atr <= 0 {
		atr = 1e-9
	}
	adx := computeADX(bars, 14)
	slope := 0.0
	if len(ema20) >= 6 {
		slope = (ema20[len(ema20)-1] - ema20[len(ema20)-6]) / atr
	}
	sep := 0.0
	if len(ema20) > 0 && len(ema50) > 0 {
		sep = (ema20[len(ema20)-1] - ema50[len(ema50)-1]) / atr
	}
	widths := bbWidthSeries(closes, 20, 2.0)
	curWidth := lastFinite(widths)
	avgWidth := 0.0
	count := 0
	start := len(widths) - 20
	if start < 0 {
		start = 0
	}
	for i := start; i < len(widths); i++ {
		if widths[i] > 0 {
			avgWidth += widths[i]
			count++
		}
	}
	bbRatio := 1.0
	if count > 0 && avgWidth > 0 {
		bbRatio = curWidth / (avgWidth / float64(count))
	}

	report.ADX = adx
	report.EMASlope = slope
	report.BBWidthRatio = bbRatio

	if isBreakoutSqueeze(bars, closes, widths, atr) {
		report.Regime = RegimeBreakoutSqueeze
		report.Reason = fmt.Sprintf("squeeze breakout bbRatio=%.3f adx=%.1f", bbRatio, adx)
		return report
	}

	alignedUp := sep >= emaSepATRMin && slope >= emaSlopeATRMin
	alignedDown := sep <= -emaSepATRMin && slope <= -emaSlopeATRMin
	if adx >= adxTrendMin && (alignedUp || alignedDown) {
		report.Regime = RegimeTrending
		report.Reason = fmt.Sprintf("EMA alignment sep=%.3f slope=%.3f adx=%.1f", sep, slope, adx)
		return report
	}

	report.Regime = RegimeSidewaysRanging
	report.Reason = fmt.Sprintf("range-bound adx=%.1f slope=%.3f bbRatio=%.3f", adx, slope, bbRatio)
	return report
}

func isBreakoutSqueeze(bars []Bar, closes, widths []float64, atr float64) bool {
	n := len(bars)
	if n < 30 || atr <= 0 {
		return false
	}
	compEnd := n - 3
	compStart := compEnd - squeezeLookback
	if compStart < 20 {
		compStart = 20
	}
	minW := 0.0
	minSet := false
	avg := 0.0
	avgN := 0
	histStart := n - 40
	if histStart < 20 {
		histStart = 20
	}
	for i := histStart; i < compEnd; i++ {
		if widths[i] <= 0 {
			continue
		}
		avg += widths[i]
		avgN++
	}
	if avgN == 0 {
		return false
	}
	avg /= float64(avgN)
	for i := compStart; i < compEnd; i++ {
		if widths[i] <= 0 {
			continue
		}
		if !minSet || widths[i] < minW {
			minW = widths[i]
			minSet = true
		}
	}
	if !minSet || minW <= 0 {
		return false
	}
	curW := widths[n-1]
	if curW <= 0 {
		curW = lastFinite(widths)
	}
	compressedVsHistory := avg > 0 && minW <= avg*0.85
	compressedVsNow := curW >= minW*1.8
	if !compressedVsHistory && !compressedVsNow {
		return false
	}
	_, upper, lower, _ := bollinger(closes[:compEnd], 20, 2.0)
	last := bars[n-1]
	priorHigh, priorLow := donchian(bars[:n-1], 10)
	broke := last.Close > upper || last.Close < lower || last.Close > priorHigh || last.Close < priorLow
	expanding := (last.High-last.Low) >= atr*0.6 || curW >= minW*1.8
	return broke && expanding
}
