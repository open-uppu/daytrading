package guard

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"daytrad/go-trader/internal/mt5client"
)

const AntiChaseReasonPrefix = "ANTI_CHASE_EMA20_EXT"

// ComputeEMA20ExtensionATR computes (lastClose - EMA20) / ATR14 on a series of bars.
// Returns ok=false (fail-open) when bars are insufficient or ATR is non-positive.
func ComputeEMA20ExtensionATR(bars []mt5client.Bar) (float64, bool) {
	if len(bars) < 25 {
		return 0, false
	}
	const k20 = 2.0 / 21.0
	ema := bars[0].Close
	var atr float64
	for i := 1; i < len(bars); i++ {
		c := bars[i].Close
		ema = c*k20 + ema*(1.0-k20)
		tr := math.Max(
			bars[i].High-bars[i].Low,
			math.Max(
				math.Abs(bars[i].High-bars[i-1].Close),
				math.Abs(bars[i].Low-bars[i-1].Close),
			),
		)
		if i < 14 {
			atr += tr / 13.0
		} else if i == 14 {
			atr = (atr*13.0 + tr) / 14.0
		} else {
			atr = (atr*13.0 + tr) / 14.0
		}
	}
	if atr <= 0 || math.IsNaN(atr) || math.IsInf(atr, 0) {
		return 0, false
	}
	ext := (bars[len(bars)-1].Close - ema) / atr
	if math.IsNaN(ext) || math.IsInf(ext, 0) {
		return 0, false
	}
	return ext, true
}

type antiChaseCacheEntry struct {
	at      time.Time
	blocked bool
	extATR  float64
	ok      bool
}

// AntiChaseMonitor checks M15 EMA20 extension (in ATR units) for watched symbols
// using read-only GET /api/mt5/bars with a short TTL cache. Fails open on errors.
type AntiChaseMonitor struct {
	client    *mt5client.Client
	maxExtATR float64
	ttl       time.Duration

	mu    sync.Mutex
	cache map[string]antiChaseCacheEntry
}

func NewAntiChaseMonitor(bridgeURL string, maxExtATR float64) *AntiChaseMonitor {
	return &AntiChaseMonitor{
		client:    mt5client.New(bridgeURL),
		maxExtATR: maxExtATR,
		ttl:       10 * time.Second,
		cache:     map[string]antiChaseCacheEntry{},
	}
}

func (m *AntiChaseMonitor) Evaluate(symbol string, now time.Time) (blocked bool, extATR float64, ok bool) {
	if m == nil || m.maxExtATR <= 0 {
		return false, 0, false
	}
	sym := CanonicalSymbol(symbol)
	m.mu.Lock()
	if e, found := m.cache[sym]; found && now.Sub(e.at) < m.ttl {
		m.mu.Unlock()
		return e.blocked, e.extATR, e.ok
	}
	m.mu.Unlock()

	bars, _, err := m.client.Bars(sym, "M15")
	if err != nil {
		m.mu.Lock()
		m.cache[sym] = antiChaseCacheEntry{at: now, blocked: false, ok: false}
		m.mu.Unlock()
		return false, 0, false
	}
	ext, valid := ComputeEMA20ExtensionATR(bars)
	blk := valid && math.Abs(ext) > m.maxExtATR
	m.mu.Lock()
	m.cache[sym] = antiChaseCacheEntry{at: now, blocked: blk, extATR: ext, ok: valid}
	m.mu.Unlock()
	return blk, ext, valid
}

// SetAntiChaseBlock updates the in-memory PostExitCooldowns map for "<SYM>|ANY"
// when M15 EMA20 extension exceeds the configured threshold. It never overwrites
// a longer real post-exit cooldown and only clears entries it created.
func (rg *RiskGate) SetAntiChaseBlock(symbol string, blocked bool, extATR float64, ttl time.Duration, now time.Time) {
	sym := CanonicalSymbol(symbol)
	if sym == "" {
		return
	}
	key := sym + "|ANY"

	rg.mu.Lock()
	defer rg.mu.Unlock()
	if rg.state.PostExitCooldowns == nil {
		rg.state.PostExitCooldowns = map[string]CooldownEntry{}
	}
	existing, hasExisting := rg.state.PostExitCooldowns[key]
	isOwn := hasExisting && strings.HasPrefix(existing.Reason, AntiChaseReasonPrefix)

	if !blocked {
		if isOwn {
			delete(rg.state.PostExitCooldowns, key)
		}
		return
	}

	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	newExp := now.UTC().Add(ttl)
	if hasExisting && !isOwn {
		if curExp, err := time.Parse(time.RFC3339, existing.ExpiresAt); err == nil && curExp.After(newExp) {
			return
		}
	}
	rg.state.PostExitCooldowns[key] = CooldownEntry{
		Symbol:    sym,
		Strategy:  "ANY",
		Ticket:    0,
		Reason:    fmt.Sprintf("%s(%.2fATR)", AntiChaseReasonPrefix, extATR),
		CreatedAt: now.UTC().Format(time.RFC3339),
		ExpiresAt: newExp.Format(time.RFC3339),
	}
}
