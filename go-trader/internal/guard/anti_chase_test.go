package guard

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"daytrad/go-trader/internal/mt5client"
)

func TestComputeEMA20ExtensionATR(t *testing.T) {
	// Insufficient bars -> fail open
	if _, ok := ComputeEMA20ExtensionATR(make([]mt5client.Bar, 10)); ok {
		t.Fatalf("expected ok=false for <25 bars")
	}

	// Steady bars then sharp selloff -> negative extension beyond -1.75 ATR
	bars := make([]mt5client.Bar, 40)
	for i := 0; i < 36; i++ {
		bars[i] = mt5client.Bar{Open: 3600, High: 3602, Low: 3598, Close: 3600}
	}
	bars[36] = mt5client.Bar{Open: 3600, High: 3600, Low: 3594, Close: 3595}
	bars[37] = mt5client.Bar{Open: 3595, High: 3595, Low: 3589, Close: 3590}
	bars[38] = mt5client.Bar{Open: 3590, High: 3590, Low: 3584, Close: 3585}
	bars[39] = mt5client.Bar{Open: 3585, High: 3585, Low: 3578, Close: 3580}

	ext, ok := ComputeEMA20ExtensionATR(bars)
	if !ok {
		t.Fatalf("expected ok=true")
	}
	if ext >= -1.75 {
		t.Fatalf("expected sharp selloff extension < -1.75 ATR, got %.2f", ext)
	}

	// Calm mean-reverting bar near EMA -> |ext| <= 1.75
	calm := make([]mt5client.Bar, 40)
	for i := range calm {
		calm[i] = mt5client.Bar{Open: 3600, High: 3603, Low: 3597, Close: 3600 + float64(i%2)}
	}
	ext2, ok2 := ComputeEMA20ExtensionATR(calm)
	if !ok2 || math.Abs(ext2) > 1.75 {
		t.Fatalf("expected calm bars within 1.75 ATR, got ok=%v ext=%.2f", ok2, ext2)
	}
}

func TestSetAntiChaseBlockPreservesRealCooldown(t *testing.T) {
	dir := t.TempDir()
	cfg := DefaultConfig()
	now := time.Date(2026, 12, 23, 6, 0, 0, 0, time.UTC)
	rg, err := LoadOrInit(filepath.Join(dir, "risk_state.json"), cfg, now, 3800)
	if err != nil {
		t.Fatalf("LoadOrInit failed: %v", err)
	}

	// 1. Activate anti-chase block
	rg.SetAntiChaseBlock("XAUUSDc", true, -2.15, 30*time.Second, now)
	st := rg.State()
	e, ok := st.PostExitCooldowns["XAUUSD|ANY"]
	if !ok || !strings.HasPrefix(e.Reason, AntiChaseReasonPrefix) {
		t.Fatalf("expected ANTI_CHASE entry, got %+v", st.PostExitCooldowns)
	}

	// 2. Clear anti-chase block
	rg.SetAntiChaseBlock("XAUUSDc", false, -0.50, 30*time.Second, now.Add(5*time.Second))
	if _, exists := rg.State().PostExitCooldowns["XAUUSD|ANY"]; exists {
		t.Fatalf("expected ANTI_CHASE entry to be cleared")
	}

	// 3. Real post-exit cooldown must NOT be overwritten or cleared by anti-chase
	rg.mu.Lock()
	rg.state.PostExitCooldowns["XAUUSD|ANY"] = CooldownEntry{
		Symbol:    "XAUUSD",
		Strategy:  "ANY",
		Ticket:    999,
		Reason:    "PEAK_GIVEBACK",
		CreatedAt: now.Format(time.RFC3339),
		ExpiresAt: now.Add(5 * time.Minute).Format(time.RFC3339),
	}
	rg.mu.Unlock()

	rg.SetAntiChaseBlock("XAUUSD", true, -2.20, 30*time.Second, now)
	if got := rg.State().PostExitCooldowns["XAUUSD|ANY"].Reason; got != "PEAK_GIVEBACK" {
		t.Fatalf("real cooldown was clobbered on set: %s", got)
	}
	rg.SetAntiChaseBlock("XAUUSD", false, -0.20, 30*time.Second, now)
	if got := rg.State().PostExitCooldowns["XAUUSD|ANY"].Reason; got != "PEAK_GIVEBACK" {
		t.Fatalf("real cooldown was clobbered on clear: %s", got)
	}
}
