package patterns

import "math"

func detectClassicReversals(bars []Bar, highs, lows, closes []float64, swingHighs, swingLows []int) []Result {
	var out []Result
	if found := detectDoubleTop(highs, lows, swingHighs, swingLows); found != nil {
		out = append(out, *found)
	}
	if found := detectDoubleBottom(highs, lows, swingHighs, swingLows); found != nil {
		out = append(out, *found)
	}
	if found := detectTripleTop(highs, lows, swingHighs, swingLows); found != nil {
		out = append(out, *found)
	}
	if found := detectTripleBottom(highs, lows, swingHighs, swingLows); found != nil {
		out = append(out, *found)
	}
	if found := detectCupAndHandle(closes); found != nil {
		out = append(out, *found)
	}
	if found := detectRounding(closes, false); found != nil {
		out = append(out, *found)
	}
	if found := detectRounding(closes, true); found != nil {
		out = append(out, *found)
	}
	if found := detectBroadening(highs, lows, swingHighs, swingLows); found != nil {
		out = append(out, *found)
	}
	if found := detectDiamond(highs, lows, closes, true); found != nil {
		out = append(out, *found)
	}
	if found := detectDiamond(highs, lows, closes, false); found != nil {
		out = append(out, *found)
	}
	_ = bars
	return out
}

func detectDoubleTop(highs, lows []float64, swingHighs, swingLows []int) *Result {
	peaks := lastN(swingHighs, 2)
	if peaks == nil {
		return nil
	}
	left, right := peaks[0], peaks[1]
	if right-left < 4 {
		return nil
	}
	h1, h2 := highs[left], highs[right]
	scale := math.Max((h1+h2)/2, 1e-9)
	if !relClose(h1, h2, scale, 0.018) {
		return nil
	}
	trough := minSlice(lows[left : right+1])
	depth := (math.Min(h1, h2) - trough) / scale
	if depth < 0.025 {
		return nil
	}
	if len(swingLows) == 0 {
		return nil
	}
	hasTrough := false
	for _, idx := range swingLows {
		if left < idx && idx < right {
			hasTrough = true
			break
		}
	}
	if !hasTrough {
		return nil
	}
	confidence := 0.62 + math.Min(0.25, depth*2) + math.Min(0.1, 0.018-math.Abs(h1-h2)/scale)
	return makeResult("double_top", confidence)
}

func detectDoubleBottom(highs, lows []float64, swingHighs, swingLows []int) *Result {
	troughs := lastN(swingLows, 2)
	if troughs == nil {
		return nil
	}
	left, right := troughs[0], troughs[1]
	if right-left < 4 {
		return nil
	}
	l1, l2 := lows[left], lows[right]
	scale := math.Max((math.Abs(l1)+math.Abs(l2))/2, 1e-9)
	if !relClose(l1, l2, scale, 0.018) {
		return nil
	}
	peak := maxSlice(highs[left : right+1])
	height := (peak - math.Max(l1, l2)) / scale
	if height < 0.025 {
		return nil
	}
	hasPeak := false
	for _, idx := range swingHighs {
		if left < idx && idx < right {
			hasPeak = true
			break
		}
	}
	if !hasPeak {
		return nil
	}
	confidence := 0.62 + math.Min(0.25, height*2) + math.Min(0.1, 0.018-math.Abs(l1-l2)/scale)
	return makeResult("double_bottom", confidence)
}

func detectTripleTop(highs, lows []float64, swingHighs, swingLows []int) *Result {
	peaks := lastN(swingHighs, 3)
	if peaks == nil {
		return nil
	}
	vals := []float64{highs[peaks[0]], highs[peaks[1]], highs[peaks[2]]}
	scale := math.Max(mean(vals), 1e-9)
	if !nearlyFlat(vals, scale, 0.02) {
		return nil
	}
	trough := minSlice(lows[peaks[0] : peaks[2]+1])
	depth := (minSlice(vals) - trough) / scale
	if depth < 0.02 {
		return nil
	}
	between := 0
	for _, idx := range swingLows {
		if peaks[0] < idx && idx < peaks[2] {
			between++
		}
	}
	if between < 2 {
		return nil
	}
	confidence := 0.64 + math.Min(0.25, depth*2)
	return makeResult("triple_top", confidence)
}

func detectTripleBottom(highs, lows []float64, swingHighs, swingLows []int) *Result {
	troughs := lastN(swingLows, 3)
	if troughs == nil {
		return nil
	}
	vals := []float64{lows[troughs[0]], lows[troughs[1]], lows[troughs[2]]}
	scale := math.Max(mean([]float64{math.Abs(vals[0]), math.Abs(vals[1]), math.Abs(vals[2])}), 1e-9)
	if !nearlyFlat(vals, scale, 0.02) {
		return nil
	}
	peak := maxSlice(highs[troughs[0] : troughs[2]+1])
	height := (peak - maxSlice(vals)) / scale
	if height < 0.02 {
		return nil
	}
	between := 0
	for _, idx := range swingHighs {
		if troughs[0] < idx && idx < troughs[2] {
			between++
		}
	}
	if between < 2 {
		return nil
	}
	confidence := 0.64 + math.Min(0.25, height*2)
	return makeResult("triple_bottom", confidence)
}

func detectCupAndHandle(closes []float64) *Result {
	n := len(closes)
	if n < 36 {
		return nil
	}
	handleLen := n / 6
	if handleLen < 6 {
		handleLen = 6
	}
	if handleLen > 16 {
		handleLen = 16
	}
	cup := closes[:n-handleLen]
	handle := closes[n-handleLen:]
	if len(cup) < 24 {
		return nil
	}
	_, _, c, r2 := quadreg(cup)
	if r2 < 0.72 || c <= 0 {
		return nil
	}
	left := cup[0]
	right := cup[len(cup)-1]
	low := minSlice(cup)
	scale := math.Max(math.Abs(mean(cup)), 1e-9)
	if !relClose(left, right, scale, 0.04) {
		return nil
	}
	depth := (math.Min(left, right) - low) / scale
	if depth < 0.04 {
		return nil
	}
	handleLow := minSlice(handle)
	handleDrop := (right - handleLow) / math.Max(right-low, 1e-9)
	if handleDrop < 0.08 || handleDrop > 0.55 {
		return nil
	}
	if handle[len(handle)-1] < handleLow {
		return nil
	}
	confidence := 0.60 + math.Min(0.2, r2-0.72) + math.Min(0.15, depth)
	return makeResult("cup_and_handle", confidence)
}

func detectRounding(closes []float64, top bool) *Result {
	if len(closes) < 30 {
		return nil
	}
	_, _, c, r2 := quadreg(closes)
	if r2 < 0.78 {
		return nil
	}
	scale := math.Max(math.Abs(mean(closes)), 1e-9)
	if top {
		if c >= 0 {
			return nil
		}
		peak := maxSlice(closes)
		if (peak-closes[0])/scale < 0.03 || (peak-closes[len(closes)-1])/scale < 0.03 {
			return nil
		}
		confidence := 0.60 + math.Min(0.25, r2-0.7) + math.Min(0.1, math.Abs(c)/scale)
		return makeResult("rounding_top", confidence)
	}
	if c <= 0 {
		return nil
	}
	low := minSlice(closes)
	if (closes[0]-low)/scale < 0.03 || (closes[len(closes)-1]-low)/scale < 0.03 {
		return nil
	}
	confidence := 0.60 + math.Min(0.25, r2-0.7) + math.Min(0.1, math.Abs(c)/scale)
	return makeResult("rounding_bottom", confidence)
}

func detectBroadening(highs, lows []float64, swingHighs, swingLows []int) *Result {
	highIdx := lastN(swingHighs, 3)
	lowIdx := lastN(swingLows, 3)
	if highIdx == nil || lowIdx == nil {
		return nil
	}
	highVals := pivotValues(highs, highIdx)
	lowVals := pivotValues(lows, lowIdx)
	if !strictlyRising(highVals) || !strictlyFalling(lowVals) {
		return nil
	}
	startRange := highVals[0] - lowVals[0]
	endRange := highVals[2] - lowVals[2]
	if startRange <= 0 || endRange <= startRange*1.15 {
		return nil
	}
	expand := endRange / startRange
	confidence := 0.60 + math.Min(0.3, (expand-1.15)*0.4)
	return makeResult("broadening_formation", confidence)
}

func detectDiamond(highs, lows, closes []float64, top bool) *Result {
	n := len(closes)
	if n < 36 {
		return nil
	}
	mid := n / 2
	leftHighs, leftLows := highs[:mid], lows[:mid]
	rightHighs, rightLows := highs[mid:], lows[mid:]
	lsH, _, _ := linreg(leftHighs)
	lsL, _, _ := linreg(leftLows)
	rsH, _, _ := linreg(rightHighs)
	rsL, _, _ := linreg(rightLows)
	leftBroad := lsH > 0 && lsL < 0
	rightContract := rsH < 0 && rsL > 0
	if !leftBroad || !rightContract {
		return nil
	}
	scale := math.Max(math.Abs(mean(closes)), 1e-9)
	leftRange := maxSlice(leftHighs) - minSlice(leftLows)
	rightRange := maxSlice(rightHighs) - minSlice(rightLows)
	if leftRange <= 0 || rightRange >= leftRange*0.95 {
		return nil
	}
	if top {
		if closes[0] >= closes[mid] {
			return nil
		}
		if (maxSlice(highs)-closes[0])/scale < 0.03 {
			return nil
		}
		return makeResult("diamond_top", 0.62+math.Min(0.2, (leftRange-rightRange)/scale))
	}
	if closes[0] <= closes[mid] {
		return nil
	}
	if (closes[0]-minSlice(lows))/scale < 0.03 {
		return nil
	}
	return makeResult("diamond_bottom", 0.62+math.Min(0.2, (leftRange-rightRange)/scale))
}
