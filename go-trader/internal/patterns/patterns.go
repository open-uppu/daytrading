// Package patterns ports agents/chart_patterns.py for shadow, read-only scans.
package patterns

import (
	"math"
)

const (
	MinBars    = 30
	Lookback   = 120
	PivotWidth = 2
	threshold  = 0.55
)

// Bar is one OHLC candle. Extra JSON fields are ignored by callers.
type Bar struct {
	Open  float64
	High  float64
	Low   float64
	Close float64
}

// Result is a detected chart pattern.
type Result struct {
	Name       string  `json:"name"`
	LabelTH    string  `json:"label_th"`
	Bias       string  `json:"bias"`
	Confidence float64 `json:"confidence"`
}

var patternMeta = map[string][2]string{
	"head_shoulders":         {"หัวไหล่", "BEAR"},
	"inverse_head_shoulders": {"หัวไหล่กลับหัว", "BULL"},
	"bull_flag":              {"ธงขาขึ้น", "BULL"},
	"bear_flag":              {"ธงขาลง", "BEAR"},
	"ascending_triangle":     {"สามเหลี่ยมขาขึ้น", "BULL"},
	"descending_triangle":    {"สามเหลี่ยมขาลง", "BEAR"},
	"symmetrical_triangle":   {"สามเหลี่ยมสมมาตร", "NEUTRAL"},
}

// FormatTag returns "แพทเทิร์น: <label_th> (<bias>)" or "" on bad input.
func FormatTag(result *Result) (tag string) {
	defer func() {
		if recover() != nil {
			tag = ""
		}
	}()
	if result == nil {
		return ""
	}
	label := trimSpace(result.LabelTH)
	bias := trimSpace(result.Bias)
	if label == "" || bias == "" {
		return ""
	}
	return "แพทเทิร์น: " + label + " (" + bias + ")"
}

// Detect returns the highest-confidence pattern, or nil. Never panics.
func Detect(bars []Bar) (out *Result) {
	defer func() {
		if recover() != nil {
			out = nil
		}
	}()
	framed := prepareOHLC(bars)
	if framed == nil {
		return nil
	}
	highs := make([]float64, len(framed))
	lows := make([]float64, len(framed))
	closes := make([]float64, len(framed))
	for i, bar := range framed {
		highs[i] = bar.High
		lows[i] = bar.Low
		closes[i] = bar.Close
	}
	swingHighs, swingLows := fractalPivots(highs, lows, PivotWidth)
	var candidates []Result
	if found := detectHeadShoulders(highs, lows, swingHighs, swingLows, false); found != nil {
		candidates = append(candidates, *found)
	}
	if found := detectHeadShoulders(highs, lows, swingHighs, swingLows, true); found != nil {
		candidates = append(candidates, *found)
	}
	if found := detectTriangle(highs, lows, swingHighs, swingLows); found != nil {
		candidates = append(candidates, *found)
	}
	if found := detectFlag(highs, lows, closes); found != nil {
		candidates = append(candidates, *found)
	}
	if len(candidates) == 0 {
		return nil
	}
	best := candidates[0]
	for _, item := range candidates[1:] {
		if item.Confidence > best.Confidence {
			best = item
		}
	}
	if best.Confidence < threshold {
		return nil
	}
	copied := best
	return &copied
}

func prepareOHLC(bars []Bar) []Bar {
	if len(bars) == 0 {
		return nil
	}
	cleaned := make([]Bar, 0, len(bars))
	for _, bar := range bars {
		if !finite(bar.Open) || !finite(bar.High) || !finite(bar.Low) || !finite(bar.Close) {
			continue
		}
		cleaned = append(cleaned, bar)
	}
	if len(cleaned) < MinBars {
		return nil
	}
	if len(cleaned) > Lookback {
		cleaned = cleaned[len(cleaned)-Lookback:]
	}
	for _, bar := range cleaned {
		if bar.High < bar.Low {
			return nil
		}
	}
	return cleaned
}

func fractalPivots(highs, lows []float64, width int) ([]int, []int) {
	var swingHighs, swingLows []int
	n := len(highs)
	for i := width; i < n-width; i++ {
		highWindow := highs[i-width : i+width+1]
		lowWindow := lows[i-width : i+width+1]
		if highs[i] >= maxSlice(highWindow) && highs[i] > maxSlice(highs[i-width:i]) && highs[i] >= maxSlice(highs[i+1:i+width+1]) {
			swingHighs = append(swingHighs, i)
		}
		if lows[i] <= minSlice(lowWindow) && lows[i] < minSlice(lows[i-width:i]) && lows[i] <= minSlice(lows[i+1:i+width+1]) {
			swingLows = append(swingLows, i)
		}
	}
	return swingHighs, swingLows
}

func result(name string, confidence float64) *Result {
	meta := patternMeta[name]
	return &Result{
		Name:       name,
		LabelTH:    meta[0],
		Bias:       meta[1],
		Confidence: roundN(clamp(confidence, 0, 1), 3),
	}
}

func detectHeadShoulders(highs, lows []float64, swingHighs, swingLows []int, inverse bool) *Result {
	peaks := swingHighs
	troughs := swingLows
	series := highs
	if inverse {
		peaks = swingLows
		troughs = swingHighs
		series = lows
	}
	if len(peaks) < 3 || len(troughs) < 2 {
		return nil
	}
	leftI, headI, rightI := peaks[len(peaks)-3], peaks[len(peaks)-2], peaks[len(peaks)-1]
	left, head, right := series[leftI], series[headI], series[rightI]
	if inverse {
		if !(head < left && head < right) {
			return nil
		}
	} else if !(head > left && head > right) {
		return nil
	}
	var betweenLeft, betweenRight []int
	for _, idx := range troughs {
		if leftI < idx && idx < headI {
			betweenLeft = append(betweenLeft, idx)
		}
		if headI < idx && idx < rightI {
			betweenRight = append(betweenRight, idx)
		}
	}
	if len(betweenLeft) == 0 || len(betweenRight) == 0 {
		return nil
	}
	neckSeries := lows
	if inverse {
		neckSeries = highs
	}
	neckA := neckSeries[betweenLeft[len(betweenLeft)-1]]
	neckB := neckSeries[betweenRight[0]]
	neck := mean([]float64{neckA, neckB})
	headHeight := math.Abs(head - neck)
	if headHeight <= 0 {
		return nil
	}
	shoulderGap := math.Abs(left - right)
	if shoulderGap/headHeight > 0.45 {
		return nil
	}
	if math.Abs(left-neck)/headHeight < 0.25 || math.Abs(right-neck)/headHeight < 0.25 {
		return nil
	}
	if math.Abs(neckA-neckB)/headHeight > 0.45 {
		return nil
	}
	prominence := math.Min(math.Abs(head-left), math.Abs(head-right)) / headHeight
	symmetry := 1.0 - math.Min(1.0, shoulderGap/headHeight)
	confidence := 0.55 + 0.25*math.Min(1.0, prominence) + 0.20*symmetry
	name := "head_shoulders"
	if inverse {
		name = "inverse_head_shoulders"
	}
	return result(name, confidence)
}

func lastPivots(indices []int, count int) []int {
	if len(indices) < count {
		return nil
	}
	out := make([]int, count)
	copy(out, indices[len(indices)-count:])
	return out
}

func detectTriangle(highs, lows []float64, swingHighs, swingLows []int) *Result {
	highIdx := lastPivots(swingHighs, 3)
	lowIdx := lastPivots(swingLows, 3)
	if highIdx == nil || lowIdx == nil {
		return nil
	}
	highVals := []float64{highs[highIdx[0]], highs[highIdx[1]], highs[highIdx[2]]}
	lowVals := []float64{lows[lowIdx[0]], lows[lowIdx[1]], lows[lowIdx[2]]}
	priceScale := math.Max(mean(append(append([]float64{}, highVals...), lowVals...)), 1e-9)
	highSpan := spread(highVals)
	lowSpan := spread(lowVals)
	highsFlat := highSpan/priceScale <= 0.012
	lowsFlat := lowSpan/priceScale <= 0.012
	lowsRising := lowVals[0] < lowVals[1] && lowVals[1] < lowVals[2]
	highsFalling := highVals[0] > highVals[1] && highVals[1] > highVals[2]
	highsRising := highVals[0] < highVals[1] && highVals[1] < highVals[2]
	lowsFalling := lowVals[0] > lowVals[1] && lowVals[1] > lowVals[2]
	converging := (highVals[2] - lowVals[2]) < (highVals[0]-lowVals[0])*0.92

	if highsFlat && lowsRising && !lowsFlat {
		confidence := 0.62 + math.Min(0.3, (lowVals[2]-lowVals[0])/priceScale*4.0)
		return result("ascending_triangle", confidence)
	}
	if lowsFlat && highsFalling && !highsFlat {
		confidence := 0.62 + math.Min(0.3, (highVals[0]-highVals[2])/priceScale*4.0)
		return result("descending_triangle", confidence)
	}
	if highsFalling && lowsRising && converging && !highsFlat && !lowsFlat {
		shrink := 1.0 - ((highVals[2] - lowVals[2]) / math.Max(highVals[0]-lowVals[0], 1e-9))
		confidence := 0.60 + math.Min(0.3, math.Max(0.0, shrink))
		return result("symmetrical_triangle", confidence)
	}
	if highsRising || lowsFalling {
		return nil
	}
	return nil
}

func slope(values []float64) float64 {
	n := len(values)
	if n < 2 {
		return 0
	}
	xMean := float64(n-1) / 2.0
	yMean := mean(values)
	num, den := 0.0, 0.0
	for i, value := range values {
		dx := float64(i) - xMean
		num += dx * (value - yMean)
		den += dx * dx
	}
	if den == 0 {
		return 0
	}
	return num / den
}

func detectFlag(highs, lows, closes []float64) *Result {
	n := len(closes)
	if n < 36 {
		return nil
	}
	split := int(float64(n) * 0.62)
	if split < 16 || n-split < 10 {
		return nil
	}
	pole := closes[:split]
	flag := closes[split:]
	poleMove := pole[len(pole)-1] - pole[0]
	poleRange := maxSlice(highs[:split]) - minSlice(lows[:split])
	flagRange := maxSlice(highs[split:]) - minSlice(lows[split:])
	if poleRange <= 0 || flagRange <= 0 {
		return nil
	}
	if math.Abs(poleMove)/math.Max(math.Abs(pole[0]), 1e-9) < 0.08 {
		return nil
	}
	if flagRange > poleRange*0.55 {
		return nil
	}
	retrace := math.Abs(flag[len(flag)-1]-pole[len(pole)-1]) / math.Abs(poleMove)
	if retrace > 0.55 {
		return nil
	}
	flagSlope := slope(flag)
	poleSlope := slope(pole)
	if poleMove > 0 && poleSlope > 0 && flagSlope <= poleSlope*0.15 {
		confidence := 0.60 + math.Min(0.3, math.Abs(poleMove)/poleRange*0.3)
		return result("bull_flag", confidence)
	}
	if poleMove < 0 && poleSlope < 0 && flagSlope >= poleSlope*0.15 {
		confidence := 0.60 + math.Min(0.3, math.Abs(poleMove)/poleRange*0.3)
		return result("bear_flag", confidence)
	}
	return nil
}

func mean(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sum := 0.0
	for _, v := range values {
		sum += v
	}
	return sum / float64(len(values))
}

func spread(values []float64) float64 {
	return maxSlice(values) - minSlice(values)
}

func maxSlice(values []float64) float64 {
	m := values[0]
	for _, v := range values[1:] {
		if v > m {
			m = v
		}
	}
	return m
}

func minSlice(values []float64) float64 {
	m := values[0]
	for _, v := range values[1:] {
		if v < m {
			m = v
		}
	}
	return m
}

func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func clamp(v, lo, hi float64) float64 {
	return math.Max(lo, math.Min(hi, v))
}

func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}

// roundN matches Python 3 round-half-even.
func roundN(value float64, digits int) float64 {
	pow := math.Pow(10, float64(digits))
	return roundHalfEven(value*pow) / pow
}

func roundHalfEven(value float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return value
	}
	sign := 1.0
	if value < 0 {
		sign = -1
		value = -value
	}
	floor := math.Floor(value)
	frac := value - floor
	switch {
	case frac > 0.5:
		floor++
	case frac < 0.5:
		// keep floor
	default:
		if math.Mod(floor, 2) != 0 {
			floor++
		}
	}
	return sign * floor
}
