package patterns

import "math"

func detectClassicContinuations(bars []Bar, highs, lows, closes []float64, swingHighs, swingLows []int) []Result {
	var out []Result
	if found := detectPennant(highs, lows, closes, true); found != nil {
		out = append(out, *found)
	}
	if found := detectPennant(highs, lows, closes, false); found != nil {
		out = append(out, *found)
	}
	if found := detectWedge(highs, lows, swingHighs, swingLows, true); found != nil {
		out = append(out, *found)
	}
	if found := detectWedge(highs, lows, swingHighs, swingLows, false); found != nil {
		out = append(out, *found)
	}
	if found := detectRectangle(highs, lows, swingHighs, swingLows); found != nil {
		out = append(out, *found)
	}
	_ = bars
	return out
}

func detectPennant(highs, lows, closes []float64, bull bool) *Result {
	n := len(closes)
	if n < 36 {
		return nil
	}
	split := int(float64(n) * 0.62)
	if split < 16 || n-split < 10 {
		return nil
	}
	pole := closes[:split]
	flagHighs := highs[split:]
	flagLows := lows[split:]
	poleMove := pole[len(pole)-1] - pole[0]
	poleRange := maxSlice(highs[:split]) - minSlice(lows[:split])
	flagRange := maxSlice(flagHighs) - minSlice(flagLows)
	if poleRange <= 0 || flagRange <= 0 {
		return nil
	}
	if math.Abs(poleMove)/math.Max(math.Abs(pole[0]), 1e-9) < 0.08 {
		return nil
	}
	if flagRange > poleRange*0.55 {
		return nil
	}
	half := len(flagHighs) / 2
	if half < 3 {
		return nil
	}
	early := maxSlice(flagHighs[:half]) - minSlice(flagLows[:half])
	late := maxSlice(flagHighs[half:]) - minSlice(flagLows[half:])
	if early <= 0 || late >= early*0.85 {
		return nil
	}
	if bull {
		if !(poleMove > 0 && slope(pole) > 0) {
			return nil
		}
		confidence := 0.60 + math.Min(0.25, math.Abs(poleMove)/poleRange*0.25) + math.Min(0.1, 1-late/early)
		return makeResult("bull_pennant", confidence)
	}
	if !(poleMove < 0 && slope(pole) < 0) {
		return nil
	}
	confidence := 0.60 + math.Min(0.25, math.Abs(poleMove)/poleRange*0.25) + math.Min(0.1, 1-late/early)
	return makeResult("bear_pennant", confidence)
}

func detectWedge(highs, lows []float64, swingHighs, swingLows []int, rising bool) *Result {
	highIdx := lastN(swingHighs, 3)
	lowIdx := lastN(swingLows, 3)
	if highIdx == nil || lowIdx == nil {
		return nil
	}
	highVals := pivotValues(highs, highIdx)
	lowVals := pivotValues(lows, lowIdx)
	highSlope, _, _ := linreg(highVals)
	lowSlope, _, _ := linreg(lowVals)
	startRange := highVals[0] - lowVals[0]
	endRange := highVals[2] - lowVals[2]
	if startRange <= 0 || endRange <= 0 || endRange >= startRange*0.92 {
		return nil
	}
	if rising {
		if !(highSlope > 0 && lowSlope > 0 && lowSlope > highSlope) {
			return nil
		}
		if !strictlyRising(highVals) || !strictlyRising(lowVals) {
			return nil
		}
		confidence := 0.61 + math.Min(0.25, 1-endRange/startRange)
		return makeResult("rising_wedge", confidence)
	}
	if !(highSlope < 0 && lowSlope < 0 && highSlope < lowSlope) {
		return nil
	}
	if !strictlyFalling(highVals) || !strictlyFalling(lowVals) {
		return nil
	}
	confidence := 0.61 + math.Min(0.25, 1-endRange/startRange)
	return makeResult("falling_wedge", confidence)
}

func detectRectangle(highs, lows []float64, swingHighs, swingLows []int) *Result {
	highIdx := lastN(swingHighs, 3)
	lowIdx := lastN(swingLows, 3)
	if highIdx == nil || lowIdx == nil {
		return nil
	}
	highVals := pivotValues(highs, highIdx)
	lowVals := pivotValues(lows, lowIdx)
	scale := math.Max(mean(append(append([]float64{}, highVals...), lowVals...)), 1e-9)
	if !nearlyFlat(highVals, scale, 0.012) || !nearlyFlat(lowVals, scale, 0.012) {
		return nil
	}
	channel := mean(highVals) - mean(lowVals)
	if channel/scale < 0.015 {
		return nil
	}
	confidence := 0.62 + math.Min(0.2, channel/scale)
	return makeResult("rectangle_channel", confidence)
}
