package guard

import (
	"sync"
	"time"

	"daytrad/go-trader/internal/mt5client"
)

// SwingProvider supplies the most recent confirmed swing high/low for a symbol.
type SwingProvider interface {
	Swings(symbol string, now time.Time) (high, low float64)
}

// BarSwingProvider reads M30 bars (falling back to M15 bars) from the MT5 bridge (GET only) with a short cache.
type BarSwingProvider struct {
	client *mt5client.Client
	n      int
	ttl    time.Duration

	mu    sync.Mutex
	cache map[string]swingCacheEntry
}

type swingCacheEntry struct {
	high, low float64
	at        time.Time
}

func NewBarSwingProvider(bridgeURL string, n int) *BarSwingProvider {
	if n < 1 {
		n = 2
	}
	return &BarSwingProvider{
		client: mt5client.New(bridgeURL),
		n:      n,
		ttl:    20 * time.Second,
		cache:  map[string]swingCacheEntry{},
	}
}

func (b *BarSwingProvider) Swings(symbol string, now time.Time) (float64, float64) {
	sym := CanonicalSymbol(symbol)
	b.mu.Lock()
	if e, ok := b.cache[sym]; ok && now.Sub(e.at) < b.ttl {
		b.mu.Unlock()
		return e.high, e.low
	}
	b.mu.Unlock()

	bars, _, err := b.client.Bars(sym, "M30")
	if err != nil || len(bars) < 2*b.n+2 {
		// The live EA uploads M5 + M15 only, so M30 is usually empty: use M15 swings.
		bars, _, err = b.client.Bars(sym, "M15")
	}
	if err != nil || len(bars) < 2*b.n+2 {
		return 0, 0
	}
	// Drop the still-forming last bar so only closed bars form pivots.
	bars = bars[:len(bars)-1]
	highs := make([]float64, len(bars))
	lows := make([]float64, len(bars))
	for i, bar := range bars {
		highs[i] = bar.High
		lows[i] = bar.Low
	}
	h, l := ConfirmedSwing(highs, lows, b.n)
	b.mu.Lock()
	b.cache[sym] = swingCacheEntry{high: h, low: l, at: now}
	b.mu.Unlock()
	return h, l
}
