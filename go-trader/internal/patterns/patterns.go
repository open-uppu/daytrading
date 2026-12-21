// Package patterns ports agents/chart_patterns.py for shadow, read-only scans.
package patterns

import (
	"math"
	"sort"
	"strings"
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
	Category   string  `json:"category,omitempty"`
	Status     string  `json:"status,omitempty"`
	Mitigated  bool    `json:"mitigated,omitempty"`
}

// PatternInfo describes one catalogued detector.
type PatternInfo struct {
	Name        string `json:"name"`
	EnglishName string `json:"english_name"`
	LabelTH     string `json:"label_th"`
	Category    string `json:"category"`
	DefaultBias string `json:"default_bias"`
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
	copied.Category = categoryOf(copied.Name)
	if copied.Status == "" {
		copied.Status = "confirmed"
	}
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
		Category:   categoryOf(name),
		Status:     "confirmed",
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

var catalog = []PatternInfo{
	{Name: "head_shoulders", EnglishName: "Head & Shoulders", LabelTH: "หัวไหล่", Category: "reversal", DefaultBias: "BEAR"},
	{Name: "inverse_head_shoulders", EnglishName: "Inverse Head & Shoulders", LabelTH: "หัวไหล่กลับหัว", Category: "reversal", DefaultBias: "BULL"},
	{Name: "double_top", EnglishName: "Double Top", LabelTH: "ยอดคู่", Category: "reversal", DefaultBias: "BEAR"},
	{Name: "double_bottom", EnglishName: "Double Bottom", LabelTH: "ก้นคู่", Category: "reversal", DefaultBias: "BULL"},
	{Name: "triple_top", EnglishName: "Triple Top", LabelTH: "สามยอด", Category: "reversal", DefaultBias: "BEAR"},
	{Name: "triple_bottom", EnglishName: "Triple Bottom", LabelTH: "สามก้น", Category: "reversal", DefaultBias: "BULL"},
	{Name: "cup_and_handle", EnglishName: "Cup & Handle", LabelTH: "ถ้วยมีหู", Category: "reversal", DefaultBias: "BULL"},
	{Name: "rounding_bottom", EnglishName: "Rounding Bottom", LabelTH: "ก้นกระทะ", Category: "reversal", DefaultBias: "BULL"},
	{Name: "rounding_top", EnglishName: "Rounding Top", LabelTH: "หลังเต่า", Category: "reversal", DefaultBias: "BEAR"},
	{Name: "broadening_formation", EnglishName: "Broadening / Megaphone", LabelTH: "โทรโข่ง", Category: "reversal", DefaultBias: "NEUTRAL"},
	{Name: "diamond_top", EnglishName: "Diamond Top", LabelTH: "เพชรกลับตัวลง", Category: "reversal", DefaultBias: "BEAR"},
	{Name: "diamond_bottom", EnglishName: "Diamond Bottom", LabelTH: "เพชรกลับตัวขึ้น", Category: "reversal", DefaultBias: "BULL"},
	{Name: "bull_flag", EnglishName: "Bull Flag", LabelTH: "ธงขาขึ้น", Category: "continuation", DefaultBias: "BULL"},
	{Name: "bear_flag", EnglishName: "Bear Flag", LabelTH: "ธงขาลง", Category: "continuation", DefaultBias: "BEAR"},
	{Name: "bull_pennant", EnglishName: "Bull Pennant", LabelTH: "ธงสามเหลี่ยมขาขึ้น", Category: "continuation", DefaultBias: "BULL"},
	{Name: "bear_pennant", EnglishName: "Bear Pennant", LabelTH: "ธงสามเหลี่ยมขาลง", Category: "continuation", DefaultBias: "BEAR"},
	{Name: "ascending_triangle", EnglishName: "Ascending Triangle", LabelTH: "สามเหลี่ยมขาขึ้น", Category: "continuation", DefaultBias: "BULL"},
	{Name: "descending_triangle", EnglishName: "Descending Triangle", LabelTH: "สามเหลี่ยมขาลง", Category: "continuation", DefaultBias: "BEAR"},
	{Name: "symmetrical_triangle", EnglishName: "Symmetrical Triangle", LabelTH: "สามเหลี่ยมสมมาตร", Category: "continuation", DefaultBias: "NEUTRAL"},
	{Name: "rising_wedge", EnglishName: "Rising Wedge", LabelTH: "ลิ่มขาขึ้น", Category: "continuation", DefaultBias: "BEAR"},
	{Name: "falling_wedge", EnglishName: "Falling Wedge", LabelTH: "ลิ่มขาลง", Category: "continuation", DefaultBias: "BULL"},
	{Name: "rectangle_channel", EnglishName: "Rectangle / Horizontal Channel", LabelTH: "กรอบสี่เหลี่ยม", Category: "continuation", DefaultBias: "NEUTRAL"},
	{Name: "doji", EnglishName: "Doji", LabelTH: "โดจิ", Category: "candlestick", DefaultBias: "NEUTRAL"},
	{Name: "dragonfly_doji", EnglishName: "Dragonfly Doji", LabelTH: "โดจิแมลงปอ", Category: "candlestick", DefaultBias: "BULL"},
	{Name: "gravestone_doji", EnglishName: "Gravestone Doji", LabelTH: "โดจิป้ายหลุมศพ", Category: "candlestick", DefaultBias: "BEAR"},
	{Name: "hammer", EnglishName: "Hammer", LabelTH: "ค้อน", Category: "candlestick", DefaultBias: "BULL"},
	{Name: "inverted_hammer", EnglishName: "Inverted Hammer", LabelTH: "ค้อนกลับหัว", Category: "candlestick", DefaultBias: "BULL"},
	{Name: "hanging_man", EnglishName: "Hanging Man", LabelTH: "คนแขวนคอ", Category: "candlestick", DefaultBias: "BEAR"},
	{Name: "shooting_star", EnglishName: "Shooting Star", LabelTH: "ดาวตก", Category: "candlestick", DefaultBias: "BEAR"},
	{Name: "bullish_marubozu", EnglishName: "Bullish Marubozu", LabelTH: "มารุโบซุขาขึ้น", Category: "candlestick", DefaultBias: "BULL"},
	{Name: "bearish_marubozu", EnglishName: "Bearish Marubozu", LabelTH: "มารุโบซุขาลง", Category: "candlestick", DefaultBias: "BEAR"},
	{Name: "spinning_top", EnglishName: "Spinning Top", LabelTH: "ลูกข่าง", Category: "candlestick", DefaultBias: "NEUTRAL"},
	{Name: "bullish_engulfing", EnglishName: "Bullish Engulfing", LabelTH: "กลืนกินขาขึ้น", Category: "candlestick", DefaultBias: "BULL"},
	{Name: "bearish_engulfing", EnglishName: "Bearish Engulfing", LabelTH: "กลืนกินขาลง", Category: "candlestick", DefaultBias: "BEAR"},
	{Name: "piercing_line", EnglishName: "Piercing Line", LabelTH: "แท่งเจาะทะลุขาขึ้น", Category: "candlestick", DefaultBias: "BULL"},
	{Name: "dark_cloud_cover", EnglishName: "Dark Cloud Cover", LabelTH: "เมฆดำปกคลุม", Category: "candlestick", DefaultBias: "BEAR"},
	{Name: "tweezer_top", EnglishName: "Tweezer Top", LabelTH: "คีมยอดคู่", Category: "candlestick", DefaultBias: "BEAR"},
	{Name: "tweezer_bottom", EnglishName: "Tweezer Bottom", LabelTH: "คีมก้นคู่", Category: "candlestick", DefaultBias: "BULL"},
	{Name: "bullish_harami", EnglishName: "Bullish Harami", LabelTH: "ฮารามิขาขึ้น", Category: "candlestick", DefaultBias: "BULL"},
	{Name: "bearish_harami", EnglishName: "Bearish Harami", LabelTH: "ฮารามิขาลง", Category: "candlestick", DefaultBias: "BEAR"},
	{Name: "inside_bar", EnglishName: "Inside Bar", LabelTH: "อินไซด์บาร์", Category: "candlestick", DefaultBias: "NEUTRAL"},
	{Name: "morning_star", EnglishName: "Morning Star", LabelTH: "ดาวรุ่ง", Category: "candlestick", DefaultBias: "BULL"},
	{Name: "evening_star", EnglishName: "Evening Star", LabelTH: "ดาวประจำเมือง", Category: "candlestick", DefaultBias: "BEAR"},
	{Name: "three_white_soldiers", EnglishName: "Three White Soldiers", LabelTH: "สามทหารขาขึ้น", Category: "candlestick", DefaultBias: "BULL"},
	{Name: "three_black_crows", EnglishName: "Three Black Crows", LabelTH: "อีกาดำสามตัว", Category: "candlestick", DefaultBias: "BEAR"},
	{Name: "bos_bull", EnglishName: "Break of Structure (Bull)", LabelTH: "ทำลายโครงสร้างขาขึ้น", Category: "smc", DefaultBias: "BULL"},
	{Name: "bos_bear", EnglishName: "Break of Structure (Bear)", LabelTH: "ทำลายโครงสร้างขาลง", Category: "smc", DefaultBias: "BEAR"},
	{Name: "choch_bull", EnglishName: "Change of Character (Bull)", LabelTH: "เปลี่ยนโครงสร้างเป็นขาขึ้น", Category: "smc", DefaultBias: "BULL"},
	{Name: "choch_bear", EnglishName: "Change of Character (Bear)", LabelTH: "เปลี่ยนโครงสร้างเป็นขาลง", Category: "smc", DefaultBias: "BEAR"},
	{Name: "fvg_bull", EnglishName: "Fair Value Gap (Bull)", LabelTH: "ช่องว่างราคาขาขึ้น", Category: "smc", DefaultBias: "BULL"},
	{Name: "fvg_bear", EnglishName: "Fair Value Gap (Bear)", LabelTH: "ช่องว่างราคาขาลง", Category: "smc", DefaultBias: "BEAR"},
	{Name: "liquidity_sweep_bull", EnglishName: "Liquidity Sweep (Bull)", LabelTH: "กวาดสภาพคล่องฝั่งล่าง", Category: "smc", DefaultBias: "BULL"},
	{Name: "liquidity_sweep_bear", EnglishName: "Liquidity Sweep (Bear)", LabelTH: "กวาดสภาพคล่องฝั่งบน", Category: "smc", DefaultBias: "BEAR"},
	{Name: "order_block_bull", EnglishName: "Order Block (Bull)", LabelTH: "ออร์เดอร์บล็อกขาขึ้น", Category: "smc", DefaultBias: "BULL"},
	{Name: "order_block_bear", EnglishName: "Order Block (Bear)", LabelTH: "ออร์เดอร์บล็อกขาลง", Category: "smc", DefaultBias: "BEAR"},
}

var catalogByName map[string]PatternInfo

func init() {
	catalogByName = make(map[string]PatternInfo, len(catalog))
	for _, item := range catalog {
		catalogByName[item.Name] = item
	}
}

// Catalog returns all 55 supported patterns in deterministic order.
func Catalog() []PatternInfo {
	out := make([]PatternInfo, len(catalog))
	copy(out, catalog)
	return out
}

func categoryOf(name string) string {
	if info, ok := catalogByName[name]; ok {
		return info.Category
	}
	return ""
}

func makeResult(name string, confidence float64) *Result {
	info, ok := catalogByName[name]
	if !ok {
		return nil
	}
	if !finite(confidence) {
		return nil
	}
	return &Result{
		Name:       name,
		LabelTH:    info.LabelTH,
		Bias:       info.DefaultBias,
		Confidence: roundN(clamp(confidence, 0, 1), 3),
		Category:   info.Category,
		Status:     "confirmed",
	}
}

// FormatAllTag joins detected pattern labels, or "" on empty/bad input.
func FormatAllTag(results []Result) (tag string) {
	defer func() {
		if recover() != nil {
			tag = ""
		}
	}()
	if len(results) == 0 {
		return ""
	}
	parts := make([]string, 0, len(results))
	for i := range results {
		label := trimSpace(results[i].LabelTH)
		bias := trimSpace(results[i].Bias)
		if label == "" || bias == "" {
			continue
		}
		parts = append(parts, label+" ("+bias+")")
	}
	if len(parts) == 0 {
		return ""
	}
	return "แพทเทิร์นทั้งหมด: " + strings.Join(parts, ", ")
}

// DetectAll runs all 55 detectors. Never panics.
func DetectAll(bars []Bar) (out []Result) {
	defer func() {
		if recover() != nil {
			out = nil
		}
	}()
	cleaned := cleanFiniteBars(bars)
	if len(cleaned) == 0 {
		return nil
	}
	for _, bar := range cleaned {
		if bar.High < bar.Low {
			return nil
		}
	}
	window := cleaned
	if len(window) > Lookback {
		window = window[len(window)-Lookback:]
	}

	var hits []Result
	hits = appendResults(hits, detectCandlesticks(window)...)
	if len(window) >= 3 {
		hits = appendResults(hits, detectFairValueGaps(window)...)
	}
	if len(window) >= 20 {
		hits = appendResults(hits, detectSMCStructures(window)...)
	}
	if len(window) >= MinBars {
		highs, lows, closes := splitOHLC(window)
		swingHighs, swingLows := fractalPivots(highs, lows, PivotWidth)
		if found := detectHeadShoulders(highs, lows, swingHighs, swingLows, false); found != nil {
			hits = append(hits, *found)
		}
		if found := detectHeadShoulders(highs, lows, swingHighs, swingLows, true); found != nil {
			hits = append(hits, *found)
		}
		if found := detectTriangle(highs, lows, swingHighs, swingLows); found != nil {
			hits = append(hits, *found)
		}
		if found := detectFlag(highs, lows, closes); found != nil {
			hits = append(hits, *found)
		}
		hits = appendResults(hits, detectClassicReversals(window, highs, lows, closes, swingHighs, swingLows)...)
		hits = appendResults(hits, detectClassicContinuations(window, highs, lows, closes, swingHighs, swingLows)...)
	}

	applyLifecycle(hits, window)
	return rankResults(hits)
}

func applyLifecycle(hits []Result, bars []Bar) {
	if len(hits) == 0 || len(bars) == 0 {
		return
	}
	last := bars[len(bars)-1]
	prevHigh, prevLow := last.High, last.Low
	if len(bars) >= 2 {
		prevHigh = bars[len(bars)-2].High
		prevLow = bars[len(bars)-2].Low
	}
	for i := range hits {
		if hits[i].Status == "" {
			hits[i].Status = "confirmed"
		}
		if hits[i].Mitigated {
			hits[i].Status = "invalidated"
			continue
		}
		switch hits[i].Name {
		case "head_shoulders", "double_top", "triple_top":
			if last.Close > last.Open && last.Close > prevHigh {
				hits[i].Status = "forming"
			}
		case "inverse_head_shoulders", "double_bottom", "triple_bottom":
			if last.Close < last.Open && last.Close < prevLow {
				hits[i].Status = "forming"
			}
		}
	}
}

func appendResults(dst []Result, items ...Result) []Result {
	for _, item := range items {
		if item.Name == "" || !finite(item.Confidence) {
			continue
		}
		dst = append(dst, item)
	}
	return dst
}

func rankResults(hits []Result) []Result {
	if len(hits) == 0 {
		return nil
	}
	best := make(map[string]Result, len(hits))
	order := make([]string, 0, len(hits))
	for _, item := range hits {
		prev, ok := best[item.Name]
		if !ok {
			best[item.Name] = item
			order = append(order, item.Name)
			continue
		}
		if prev.Mitigated && !item.Mitigated {
			best[item.Name] = item
			continue
		}
		if !prev.Mitigated && item.Mitigated {
			continue
		}
		if item.Confidence > prev.Confidence {
			best[item.Name] = item
		}
	}
	out := make([]Result, 0, len(order))
	for _, name := range order {
		out = append(out, best[name])
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Confidence != out[j].Confidence {
			return out[i].Confidence > out[j].Confidence
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func cleanFiniteBars(bars []Bar) []Bar {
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
	return cleaned
}

func splitOHLC(bars []Bar) ([]float64, []float64, []float64) {
	highs := make([]float64, len(bars))
	lows := make([]float64, len(bars))
	closes := make([]float64, len(bars))
	for i, bar := range bars {
		highs[i] = bar.High
		lows[i] = bar.Low
		closes[i] = bar.Close
	}
	return highs, lows, closes
}

func priceScale(bars []Bar) float64 {
	if len(bars) == 0 {
		return 1e-9
	}
	sum := 0.0
	for _, bar := range bars {
		sum += math.Abs(bar.Close)
	}
	return math.Max(sum/float64(len(bars)), 1e-9)
}

func relClose(a, b, scale, tol float64) bool {
	return math.Abs(a-b)/math.Max(math.Abs(scale), 1e-9) <= tol
}

func atr(bars []Bar, period int) float64 {
	if len(bars) == 0 {
		return 0
	}
	if period < 1 {
		period = 1
	}
	start := 0
	if len(bars) > period {
		start = len(bars) - period
	}
	sum := 0.0
	count := 0
	for i := start; i < len(bars); i++ {
		tr := bars[i].High - bars[i].Low
		if i > 0 {
			tr = math.Max(tr, math.Abs(bars[i].High-bars[i-1].Close))
			tr = math.Max(tr, math.Abs(bars[i].Low-bars[i-1].Close))
		}
		if finite(tr) && tr > 0 {
			sum += tr
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}

func linreg(values []float64) (slope, intercept, r2 float64) {
	n := len(values)
	if n < 2 {
		return 0, 0, 0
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
		return 0, yMean, 0
	}
	slope = num / den
	intercept = yMean - slope*xMean
	ssTot, ssRes := 0.0, 0.0
	for i, value := range values {
		fit := intercept + slope*float64(i)
		ssTot += (value - yMean) * (value - yMean)
		ssRes += (value - fit) * (value - fit)
	}
	if ssTot <= 0 {
		return slope, intercept, 1
	}
	return slope, intercept, clamp(1.0-ssRes/ssTot, 0, 1)
}

func quadreg(values []float64) (a, b, c, r2 float64) {
	n := len(values)
	if n < 5 {
		return 0, 0, 0, 0
	}
	// Fit y = a + b x + c x^2 with x in [0, 1].
	var sX, sX2, sX3, sX4, sY, sXY, sX2Y float64
	nf := float64(n - 1)
	for i, y := range values {
		x := float64(i) / nf
		x2 := x * x
		sX += x
		sX2 += x2
		sX3 += x2 * x
		sX4 += x2 * x2
		sY += y
		sXY += x * y
		sX2Y += x2 * y
	}
	N := float64(n)
	// Solve 3x3 normal equations.
	m := [3][4]float64{
		{N, sX, sX2, sY},
		{sX, sX2, sX3, sXY},
		{sX2, sX3, sX4, sX2Y},
	}
	if !solve3(&m) {
		return 0, 0, 0, 0
	}
	a, b, c = m[0][3], m[1][3], m[2][3]
	yMean := sY / N
	ssTot, ssRes := 0.0, 0.0
	for i, y := range values {
		x := float64(i) / nf
		fit := a + b*x + c*x*x
		ssTot += (y - yMean) * (y - yMean)
		ssRes += (y - fit) * (y - fit)
	}
	if ssTot <= 0 {
		return a, b, c, 1
	}
	return a, b, c, clamp(1.0-ssRes/ssTot, 0, 1)
}

func solve3(m *[3][4]float64) bool {
	for col := 0; col < 3; col++ {
		pivot := col
		best := math.Abs(m[col][col])
		for row := col + 1; row < 3; row++ {
			if math.Abs(m[row][col]) > best {
				best = math.Abs(m[row][col])
				pivot = row
			}
		}
		if best < 1e-12 {
			return false
		}
		if pivot != col {
			m[col], m[pivot] = m[pivot], m[col]
		}
		div := m[col][col]
		for j := col; j < 4; j++ {
			m[col][j] /= div
		}
		for row := 0; row < 3; row++ {
			if row == col {
				continue
			}
			factor := m[row][col]
			for j := col; j < 4; j++ {
				m[row][j] -= factor * m[col][j]
			}
		}
	}
	return finite(m[0][3]) && finite(m[1][3]) && finite(m[2][3])
}

func pivotValues(series []float64, idx []int) []float64 {
	out := make([]float64, 0, len(idx))
	for _, i := range idx {
		if i >= 0 && i < len(series) {
			out = append(out, series[i])
		}
	}
	return out
}

func lastN(idx []int, n int) []int {
	if n <= 0 || len(idx) < n {
		return nil
	}
	out := make([]int, n)
	copy(out, idx[len(idx)-n:])
	return out
}

func strictlyRising(values []float64) bool {
	if len(values) < 2 {
		return false
	}
	for i := 1; i < len(values); i++ {
		if !(values[i] > values[i-1]) {
			return false
		}
	}
	return true
}

func strictlyFalling(values []float64) bool {
	if len(values) < 2 {
		return false
	}
	for i := 1; i < len(values); i++ {
		if !(values[i] < values[i-1]) {
			return false
		}
	}
	return true
}

func nearlyFlat(values []float64, scale, tol float64) bool {
	if len(values) == 0 {
		return false
	}
	return spread(values)/math.Max(scale, 1e-9) <= tol
}
