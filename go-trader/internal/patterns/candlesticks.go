package patterns

import "math"

type candleGeom struct {
	open, high, low, close  float64
	body, rng, upper, lower float64
	bull, bear              bool
}

func geom(bar Bar) candleGeom {
	body := math.Abs(bar.Close - bar.Open)
	rng := bar.High - bar.Low
	upper := bar.High - math.Max(bar.Open, bar.Close)
	lower := math.Min(bar.Open, bar.Close) - bar.Low
	if upper < 0 {
		upper = 0
	}
	if lower < 0 {
		lower = 0
	}
	return candleGeom{
		open: bar.Open, high: bar.High, low: bar.Low, close: bar.Close,
		body: body, rng: rng, upper: upper, lower: lower,
		bull: bar.Close > bar.Open, bear: bar.Close < bar.Open,
	}
}

func detectCandlesticks(bars []Bar) []Result {
	if len(bars) == 0 {
		return nil
	}
	var out []Result
	last := geom(bars[len(bars)-1])
	trend := trendDir(bars)
	out = appendResults(out, detectSingleCandle(last, trend)...)
	if len(bars) >= 2 {
		prev := geom(bars[len(bars)-2])
		out = appendResults(out, detectTwoCandle(prev, last, trend)...)
	}
	if len(bars) >= 3 {
		a := geom(bars[len(bars)-3])
		b := geom(bars[len(bars)-2])
		c := last
		out = appendResults(out, detectThreeCandle(a, b, c)...)
	}
	return out
}

func trendDir(bars []Bar) int {
	if len(bars) < 8 {
		return 0
	}
	prev := bars[len(bars)-8].Close
	last := bars[len(bars)-1].Close
	scale := math.Max(math.Abs(prev), 1e-9)
	chg := (last - prev) / scale
	if chg >= 0.008 {
		return 1
	}
	if chg <= -0.008 {
		return -1
	}
	return 0
}

func detectSingleCandle(c candleGeom, trend int) []Result {
	if c.rng <= 0 {
		return nil
	}
	var out []Result
	bodyRatio := c.body / c.rng
	upperRatio := c.upper / c.rng
	lowerRatio := c.lower / c.rng

	isDoji := bodyRatio <= 0.10
	if isDoji {
		out = appendResultPtr(out, makeResult("doji", 0.70+math.Min(0.2, 0.10-bodyRatio)))
	}
	if isDoji && lowerRatio >= 0.60 && upperRatio <= 0.12 {
		out = appendResultPtr(out, makeResult("dragonfly_doji", 0.74+math.Min(0.2, lowerRatio-0.60)))
	}
	if isDoji && upperRatio >= 0.60 && lowerRatio <= 0.12 {
		out = appendResultPtr(out, makeResult("gravestone_doji", 0.74+math.Min(0.2, upperRatio-0.60)))
	}

	hammerShape := bodyRatio <= 0.35 && c.lower >= 2*math.Max(c.body, c.rng*0.02) && c.upper <= math.Max(c.body, c.rng*0.12) && lowerRatio >= 0.50
	invShape := bodyRatio <= 0.35 && c.upper >= 2*math.Max(c.body, c.rng*0.02) && c.lower <= math.Max(c.body, c.rng*0.12) && upperRatio >= 0.50

	if hammerShape {
		if trend > 0 {
			out = appendResultPtr(out, makeResult("hanging_man", 0.72))
		} else {
			out = appendResultPtr(out, makeResult("hammer", 0.72+math.Min(0.15, lowerRatio-0.50)))
		}
	}
	if invShape {
		if trend > 0 {
			out = appendResultPtr(out, makeResult("shooting_star", 0.72))
		} else {
			out = appendResultPtr(out, makeResult("inverted_hammer", 0.72+math.Min(0.15, upperRatio-0.50)))
		}
	}
	if c.bull && bodyRatio >= 0.90 {
		out = appendResultPtr(out, makeResult("bullish_marubozu", 0.70+math.Min(0.2, bodyRatio-0.90)))
	}
	if c.bear && bodyRatio >= 0.90 {
		out = appendResultPtr(out, makeResult("bearish_marubozu", 0.70+math.Min(0.2, bodyRatio-0.90)))
	}
	if bodyRatio > 0.10 && bodyRatio <= 0.35 && upperRatio >= 0.20 && lowerRatio >= 0.20 {
		out = appendResultPtr(out, makeResult("spinning_top", 0.66))
	}
	return out
}

func detectTwoCandle(prev, last candleGeom, trend int) []Result {
	var out []Result
	if prev.rng <= 0 || last.rng <= 0 {
		return nil
	}
	if prev.bear && last.bull && last.open <= prev.close && last.close >= prev.open && last.body > prev.body {
		out = appendResultPtr(out, makeResult("bullish_engulfing", 0.74))
	}
	if prev.bull && last.bear && last.open >= prev.close && last.close <= prev.open && last.body > prev.body {
		out = appendResultPtr(out, makeResult("bearish_engulfing", 0.74))
	}
	prevMid := (prev.open + prev.close) / 2
	if prev.bear && last.bull && last.open < prev.close && last.close > prevMid && last.close < prev.open {
		out = appendResultPtr(out, makeResult("piercing_line", 0.72))
	}
	if prev.bull && last.bear && last.open > prev.close && last.close < prevMid && last.close > prev.open {
		out = appendResultPtr(out, makeResult("dark_cloud_cover", 0.72))
	}
	scale := math.Max(math.Abs(prev.close), 1e-9)
	if relClose(prev.high, last.high, scale, 0.0018) && prev.bull && last.bear && (trend >= 0) {
		out = appendResultPtr(out, makeResult("tweezer_top", 0.70))
	}
	if relClose(prev.low, last.low, scale, 0.0018) && prev.bear && last.bull && (trend <= 0) {
		out = appendResultPtr(out, makeResult("tweezer_bottom", 0.70))
	}
	if prev.bear && last.bull && last.body < prev.body*0.6 && last.open >= prev.close && last.close <= prev.open {
		out = appendResultPtr(out, makeResult("bullish_harami", 0.70))
	}
	if prev.bull && last.bear && last.body < prev.body*0.6 && last.open <= prev.close && last.close >= prev.open {
		out = appendResultPtr(out, makeResult("bearish_harami", 0.70))
	}
	if last.high < prev.high && last.low > prev.low {
		out = appendResultPtr(out, makeResult("inside_bar", 0.68))
	}
	return out
}

func detectThreeCandle(a, b, c candleGeom) []Result {
	var out []Result
	if a.rng <= 0 || b.rng <= 0 || c.rng <= 0 {
		return nil
	}
	aMid := (a.open + a.close) / 2
	if a.bear && a.body/a.rng >= 0.45 && b.body <= a.body*0.45 && c.bull && c.close > aMid {
		out = appendResultPtr(out, makeResult("morning_star", 0.76))
	}
	if a.bull && a.body/a.rng >= 0.45 && b.body <= a.body*0.45 && c.bear && c.close < aMid {
		out = appendResultPtr(out, makeResult("evening_star", 0.76))
	}
	if a.bull && b.bull && c.bull &&
		b.close > a.close && c.close > b.close &&
		b.open >= math.Min(a.open, a.close) && b.open <= math.Max(a.open, a.close) &&
		c.open >= math.Min(b.open, b.close) && c.open <= math.Max(b.open, b.close) &&
		a.upper/a.rng <= 0.25 && b.upper/b.rng <= 0.25 && c.upper/c.rng <= 0.25 {
		out = appendResultPtr(out, makeResult("three_white_soldiers", 0.78))
	}
	if a.bear && b.bear && c.bear &&
		b.close < a.close && c.close < b.close &&
		b.open <= math.Max(a.open, a.close) && b.open >= math.Min(a.open, a.close) &&
		c.open <= math.Max(b.open, b.close) && c.open >= math.Min(b.open, b.close) &&
		a.lower/a.rng <= 0.25 && b.lower/b.rng <= 0.25 && c.lower/c.rng <= 0.25 {
		out = appendResultPtr(out, makeResult("three_black_crows", 0.78))
	}
	return out
}

func appendResultPtr(dst []Result, item *Result) []Result {
	if item == nil {
		return dst
	}
	return append(dst, *item)
}
