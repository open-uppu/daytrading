package strategies

import (
	"math"
	"time"
)

func trendBars(n int, start, step float64) []Bar {
	bars := make([]Bar, n)
	price := start
	now := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	for i := 0; i < n; i++ {
		o := price
		c := price + step
		h := math.Max(o, c) + math.Abs(step)*0.25
		l := math.Min(o, c) - math.Abs(step)*0.25
		bars[i] = Bar{
			Timestamp: now.Add(time.Duration(i) * 15 * time.Minute).Unix(),
			Open:      o,
			High:      h,
			Low:       l,
			Close:     c,
			Volume:    100 + float64(i),
		}
		price = c
	}
	return bars
}

func rangeBars(n int, mid, amp float64) []Bar {
	bars := make([]Bar, n)
	now := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	for i := 0; i < n; i++ {
		wave := math.Sin(float64(i) * math.Pi / 4)
		c := mid + amp*wave
		o := mid + amp*math.Sin(float64(i-1)*math.Pi/4)
		h := math.Max(o, c) + amp*0.15
		l := math.Min(o, c) - amp*0.15
		bars[i] = Bar{
			Timestamp: now.Add(time.Duration(i) * 15 * time.Minute).Unix(),
			Open:      o,
			High:      h,
			Low:       l,
			Close:     c,
			Volume:    80,
		}
	}
	return bars
}

func squeezeThenBreakout(n int, mid float64) []Bar {
	bars := make([]Bar, n)
	now := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	for i := 0; i < n-3; i++ {
		c := mid + 0.04*math.Sin(float64(i))
		bars[i] = Bar{
			Timestamp: now.Add(time.Duration(i) * 15 * time.Minute).Unix(),
			Open:      mid,
			High:      mid + 0.08,
			Low:       mid - 0.08,
			Close:     c,
			Volume:    50,
		}
	}
	// Expanding upside breakout bars.
	base := n - 3
	bars[base] = Bar{Timestamp: now.Add(time.Duration(base) * 15 * time.Minute).Unix(), Open: mid, High: mid + 0.9, Low: mid - 0.05, Close: mid + 0.8, Volume: 140}
	bars[base+1] = Bar{Timestamp: now.Add(time.Duration(base+1) * 15 * time.Minute).Unix(), Open: mid + 0.8, High: mid + 1.8, Low: mid + 0.7, Close: mid + 1.7, Volume: 180}
	bars[base+2] = Bar{Timestamp: now.Add(time.Duration(base+2) * 15 * time.Minute).Unix(), Open: mid + 1.7, High: mid + 2.8, Low: mid + 1.6, Close: mid + 2.6, Volume: 220}
	return bars
}

func baseCtx(symbol string, bars []Bar) MarketContext {
	return MarketContext{
		Symbol:        symbol,
		Bars:          bars,
		Spread:        DefaultNormalSpread(symbol) * 0.8,
		NormalSpread:  DefaultNormalSpread(symbol),
		AccountEquity: 1000,
		Now:           time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC),
	}
}

func fvgBullBars() []Bar {
	src := make([]Bar, 40)
	price := 100.0
	now := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	for i := 0; i < 40; i++ {
		o := price
		c := price + 0.4
		src[i] = Bar{Timestamp: now.Add(time.Duration(i) * 15 * time.Minute).Unix(), Open: o, High: c + 0.2, Low: o - 0.15, Close: c, Volume: 90}
		price = c
	}
	n := len(src)
	src[n-3] = Bar{Timestamp: src[n-3].Timestamp, Open: 120, High: 121, Low: 119.5, Close: 120.5, Volume: 90}
	src[n-2] = Bar{Timestamp: src[n-2].Timestamp, Open: 122, High: 124, Low: 121.8, Close: 123.5, Volume: 90}
	src[n-1] = Bar{Timestamp: src[n-1].Timestamp, Open: 124, High: 126, Low: 123.2, Close: 125.5, Volume: 90}
	return src
}

func findStrategy(id string) Strategy {
	for _, s := range AllStrategies() {
		if s.ID() == id {
			return s
		}
	}
	return nil
}
