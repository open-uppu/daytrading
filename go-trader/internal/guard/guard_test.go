package guard

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSevenPlusThreeIntraSessionTransitionAndLatch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "risk_state.json")
	cfg := DefaultConfig()
	// 08:00 ICT = 01:00 UTC (ASIA session)
	t0 := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)

	rg, err := LoadOrInit(path, cfg, t0, 1000.0)
	if err != nil {
		t.Fatalf("LoadOrInit: %v", err)
	}

	// -6.5% -> still Normal (Tier 1)
	st, closeAll := rg.Evaluate(t0.Add(time.Minute), 935.0, 935.0, 0.4)
	if closeAll || st.Tier != 1 || st.SessionStrictLatched || st.SessionLatched {
		t.Fatalf("expected Tier 1 normal at -6.5%%, got tier=%d strict=%v latched=%v", st.Tier, st.SessionStrictLatched, st.SessionLatched)
	}

	// -7.01% -> latched into Strict (Tier 2)
	st, closeAll = rg.Evaluate(t0.Add(2*time.Minute), 929.9, 929.9, 0.4)
	if closeAll || st.Tier != 2 || !st.SessionStrictLatched || st.SessionLatched {
		t.Fatalf("expected Tier 2 strict latch at -7.01%%, got tier=%d strict=%v latched=%v", st.Tier, st.SessionStrictLatched, st.SessionLatched)
	}

	// Bounce back to -5.0% -> MUST STAY Tier 2 Strict (never unlatch on equity bounce)
	st, _ = rg.Evaluate(t0.Add(3*time.Minute), 950.0, 950.0, 0.4)
	if st.Tier != 2 || !st.SessionStrictLatched {
		t.Fatalf("expected strict latch to persist on bounce to -5%%, got tier=%d strict=%v", st.Tier, st.SessionStrictLatched)
	}

	// -10.0% -> session latched closed until next 8h boundary
	st, _ = rg.Evaluate(t0.Add(4*time.Minute), 900.0, 900.0, 0.4)
	if !st.SessionLatched || st.Tier != 2 {
		t.Fatalf("expected session latched at -10%%, got latched=%v tier=%d", st.SessionLatched, st.Tier)
	}
	allowed, reason, _ := rg.CheckEntry("XAUUSDc", "PAT55", "BUY", nil, 3, 5.0, t0.Add(5*time.Minute))
	if allowed {
		t.Fatalf("expected entry blocked while session latched, got allowed (%s)", reason)
	}

	// Roll over to LONDON session at 15:00 ICT = 08:00 UTC -> session latch resets.
	// Daily worst is still -10%, which now equals DAILY_STRICT_PCT, so Tier 2 remains.
	tLondon := time.Date(2026, 12, 22, 8, 0, 5, 0, time.UTC)
	st, _ = rg.Evaluate(tLondon, 900.0, 900.0, 0.4)
	if st.ActiveSession != "LONDON" || st.SessionLatched || st.SessionStrictLatched || !st.DailyStrictLatched || st.Tier != 2 {
		t.Fatalf("expected LONDON session reset with daily-strict Tier 2 at 15:00 ICT, got sess=%s latched=%v strict=%v daily_strict=%v tier=%d", st.ActiveSession, st.SessionLatched, st.SessionStrictLatched, st.DailyStrictLatched, st.Tier)
	}
}

func TestDaily2011To1989LatchAndRestartPersistence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "risk_state.json")
	cfg := DefaultConfig()
	t0 := time.Date(2026, 12, 22, 2, 0, 0, 0, time.UTC)

	rg, err := LoadOrInit(path, cfg, t0, 1000.0)
	if err != nil {
		t.Fatalf("LoadOrInit: %v", err)
	}

	// Hit -10.11% equity loss (daily strict is 10%, hard cap is 15%)
	st, _ := rg.Evaluate(t0.Add(time.Minute), 920.0, 898.9, 0.3)
	if !st.DailyStrictLatched || st.Tier != 2 {
		t.Fatalf("expected daily strict latch at -10.11%%, got strict=%v tier=%d", st.DailyStrictLatched, st.Tier)
	}

	// Equity bounces to -9.89% -> MUST NOT UNLATCH
	st, _ = rg.Evaluate(t0.Add(2*time.Minute), 901.1, 901.1, 0.3)
	if !st.DailyStrictLatched || st.Tier != 2 {
		t.Fatalf("daily strict latch unlatched on bounce to -9.89%%!")
	}

	// Simulate process restart in NY_LATE session (23:00 ICT = 16:00 UTC):
	// Daily strict latch MUST survive restart and remain Tier 2 even in a new session!
	tNY := time.Date(2026, 12, 22, 16, 5, 0, 0, time.UTC)
	rg2, err := LoadOrInit(path, cfg, tNY, 901.1)
	if err != nil {
		t.Fatalf("reload LoadOrInit: %v", err)
	}
	st2, _ := rg2.Evaluate(tNY, 901.1, 901.1, 0.3)
	if st2.ActiveSession != "NY_LATE" || !st2.DailyStrictLatched || st2.Tier != 2 {
		t.Fatalf("expected daily strict latch persisted after restart into NY_LATE, got sess=%s strict=%v tier=%d", st2.ActiveSession, st2.DailyStrictLatched, st2.Tier)
	}

	// Next bot day at 07:00 ICT (00:00 UTC next day) -> resets cleanly to Tier 1
	tNextDay := time.Date(2026, 12, 23, 0, 0, 5, 0, time.UTC)
	st3, _ := rg2.Evaluate(tNextDay, 901.1, 901.1, 0.3)
	if st3.BotDate != "2026-12-23" || st3.DailyStrictLatched || st3.DailyHardLocked || st3.Tier != 1 {
		t.Fatalf("expected clean reset on next bot day, got %+v", st3)
	}
}

func TestTier3HardDailyLock15Pct(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "risk_state.json")
	cfg := DefaultConfig()
	t0 := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

	rg, _ := LoadOrInit(path, cfg, t0, 1000.0)
	st, closeAll := rg.Evaluate(t0.Add(time.Minute), 850.0, 849.0, 0.2)
	if !closeAll || !st.DailyHardLocked || st.Tier != 3 {
		t.Fatalf("expected Tier 3 hard lock & closeAll at -15.1%%, got closeAll=%v lock=%v tier=%d", closeAll, st.DailyHardLocked, st.Tier)
	}

	// Second tick should NOT re-trigger closeAll, but MUST stay Tier 3 even after bounce
	st2, closeAll2 := rg.Evaluate(t0.Add(2*time.Minute), 750.0, 750.0, 0.2)
	if closeAll2 || st2.Tier != 3 || !st2.DailyHardLocked {
		t.Fatalf("expected persistent Tier 3 without repeat closeAll, got closeAll2=%v tier=%d", closeAll2, st2.Tier)
	}
	allowed, _, _ := rg.CheckEntry("BTCUSDc", "F2", "SELL", nil, 4, 5.0, t0.Add(3*time.Minute))
	if allowed {
		t.Fatalf("expected entry blocked in Tier 3")
	}
}

func TestTier2TwoEnginesNoStackingAndCrossSymbolCap(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "risk_state.json")
	cfg := DefaultConfig()
	t0 := time.Date(2026, 12, 22, 2, 0, 0, 0, time.UTC)

	rg, _ := LoadOrInit(path, cfg, t0, 1000.0)
	// Push into Tier 2 via -7.5% intra-session loss (remaining session budget = 2.5% -> test with 2.0% proposed risk for cap test)
	rg.Evaluate(t0.Add(time.Minute), 925.0, 925.0, 0.2)

	// 1 engine -> rejected
	ok, reason, _ := rg.CheckEntry("XAUUSDc", "PAT55", "BUY", nil, 1, 2.0, t0.Add(2*time.Minute))
	if ok {
		t.Fatalf("expected rejection with 1 engine in Tier 2, got allowed (%s)", reason)
	}

	// 2 engines + existing XAUUSD position -> rejected (no stacking)
	openXau := []Position{{Ticket: 1, Symbol: "XAUUSDc", Type: "BUY"}}
	ok, reason, _ = rg.CheckEntry("XAUUSDc", "PAT55", "BUY", openXau, 2, 2.0, t0.Add(2*time.Minute))
	if ok {
		t.Fatalf("expected no-stacking rejection in Tier 2, got allowed (%s)", reason)
	}

	// 2 engines, no open position, risk <= remaining budget -> allowed with riskScale=1.0
	ok, reason, scale := rg.CheckEntry("BTCUSDc", "F2", "SELL", nil, 2, 2.0, t0.Add(2*time.Minute))
	if !ok || scale != 1.0 {
		t.Fatalf("expected allowed with scale 1.0, got ok=%v reason=%s scale=%.2f", ok, reason, scale)
	}

	// Cross-symbol same-direction risk cap: fresh session (10% budget), 2 open BUY trades (10% risk) -> 3rd BUY blocked!
	tLondon := time.Date(2026, 12, 22, 8, 5, 0, 0, time.UTC)
	rg.Evaluate(tLondon, 925.0, 925.0, 0.2)
	twoBuys := []Position{
		{Ticket: 10, Symbol: "XAUUSDc", Type: "BUY"},
		{Ticket: 11, Symbol: "BTCUSDc", Type: "BUY"},
	}
	ok, reason, _ = rg.CheckEntry("BTCUSDc", "F2", "BUY", twoBuys, 2, 5.0, tLondon.Add(time.Minute))
	if ok {
		t.Fatalf("expected cross-symbol same-dir cap rejection, got allowed (%s)", reason)
	}
}

func TestFourStepProfitLockLadderAndNoNaiveDrawdownCut(t *testing.T) {
	cfg := DefaultConfig()
	t0 := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	pos := Position{Ticket: 4711789383, Symbol: "BTCUSDc", Type: "SELL", Magic: 888915, Comment: "BTCUSD_PAT55"}
	tr := NewTradeTracker(pos, t0)

	// Normal swing down to -2.2% -> MUST NOT trigger naive close!
	pos.Profit = -22.0
	if dec := EvaluatePosition(pos, tr, 1000.0, t0.Add(5*time.Minute), false, cfg); dec != nil {
		t.Fatalf("unexpected naive drawdown cut at -2.2%%: %+v", dec)
	}

	// Step 1: MFE +3.6% -> tighten SL floor to -1.5%
	pos.Profit = 36.0
	dec := EvaluatePosition(pos, tr, 1000.0, t0.Add(10*time.Minute), false, cfg)
	if dec == nil || dec.Action != ActionModifySL || dec.StepReached != 1 || dec.FloorPct != -1.5 {
		t.Fatalf("expected Step 1 modify to -1.5%%, got %+v", dec)
	}

	// Step 2: MFE +5.5% -> lock floor +1.5%
	pos.Profit = 55.0
	dec = EvaluatePosition(pos, tr, 1000.0, t0.Add(15*time.Minute), false, cfg)
	if dec == nil || dec.Action != ActionModifySL || dec.StepReached != 2 || dec.FloorPct != 1.5 {
		t.Fatalf("expected Step 2 modify to +1.5%%, got %+v", dec)
	}

	// Step 3: MFE +8.2% -> lock floor +5.0%
	pos.Profit = 82.0
	dec = EvaluatePosition(pos, tr, 1000.0, t0.Add(20*time.Minute), false, cfg)
	if dec == nil || dec.Action != ActionModifySL || dec.StepReached != 3 || dec.FloorPct != 5.0 {
		t.Fatalf("expected Step 3 modify to +5.0%%, got %+v", dec)
	}

	// Step 4: MFE +10.44% -> trail floor at 70% = +7.308%
	pos.Profit = 104.4
	dec = EvaluatePosition(pos, tr, 1000.0, t0.Add(25*time.Minute), false, cfg)
	if dec == nil || dec.Action != ActionModifySL || dec.StepReached != 4 || dec.FloorPct < 7.30 || dec.FloorPct > 7.32 {
		t.Fatalf("expected Step 4 trail floor ~7.308%%, got %+v", dec)
	}

	// Pullback to +7.0% -> triggers PROFIT_LOCK_STEP_4 CLOSE!
	pos.Profit = 70.0
	dec = EvaluatePosition(pos, tr, 1000.0, t0.Add(30*time.Minute), false, cfg)
	if dec == nil || dec.Action != ActionClose || dec.Reason != "PROFIT_LOCK_STEP_4" {
		t.Fatalf("expected Step 4 close on pullback below floor, got %+v", dec)
	}
}

func TestSidewaysTimeDecayM15vsH1(t *testing.T) {
	cfg := DefaultConfig()
	t0 := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)

	// M15 trade held with peak MFE +0.3% and current -0.5%.
	posM15 := Position{Ticket: 101, Symbol: "XAUUSDc", Magic: 888915, Profit: 3.0}
	trM15 := NewTradeTracker(posM15, t0)
	_ = EvaluatePosition(posM15, trM15, 1000.0, t0.Add(10*time.Minute), false, cfg)
	posM15.Profit = -5.0
	if dec := EvaluatePosition(posM15, trM15, 1000.0, t0.Add(45*time.Minute), false, cfg); dec != nil {
		t.Fatalf("M15 must not tighten at 45m, got %+v", dec)
	}
	if dec := EvaluatePosition(posM15, trM15, 1000.0, t0.Add(60*time.Minute), false, cfg); dec != nil {
		t.Fatalf("M15 must not exit at 60m, got %+v", dec)
	}
	decTight := EvaluatePosition(posM15, trM15, 1000.0, t0.Add(180*time.Minute), false, cfg)
	if decTight == nil || decTight.Action != ActionModifySL {
		t.Fatalf("expected M15 time-decay tighten at 180m, got %+v", decTight)
	}
	decExit := EvaluatePosition(posM15, trM15, 1000.0, t0.Add(240*time.Minute), false, cfg)
	if decExit == nil || decExit.Action != ActionClose {
		t.Fatalf("expected M15 time-decay exit at 240m, got %+v", decExit)
	}

	// H1 trade held 90m -> MUST NOT exit yet (needs 240m)
	posH1 := Position{Ticket: 102, Symbol: "XAUUSDc", Magic: 888960, Profit: -2.0}
	trH1 := NewTradeTracker(posH1, t0)
	if dec := EvaluatePosition(posH1, trH1, 1000.0, t0.Add(90*time.Minute), false, cfg); dec != nil {
		t.Fatalf("H1 trade should not decay at 90m, got %+v", dec)
	}
	if dec := EvaluatePosition(posH1, trH1, 1000.0, t0.Add(245*time.Minute), false, cfg); dec == nil || dec.Action != ActionClose {
		t.Fatalf("expected H1 time-decay exit at 245m, got %+v", dec)
	}
}

func TestPostExitCooldownAndFailClosedStaleData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "risk_state.json")
	cfg := DefaultConfig()
	t0 := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)

	rg, _ := LoadOrInit(path, cfg, t0, 1000.0)
	rg.Evaluate(t0, 1000.0, 1000.0, 0.3)

	// Record post-exit cooldown for XAUUSD|PAT55 for 15 min
	if err := rg.RecordPostExitCooldown("XAUUSDc", "PAT55", 555, "SIDEWAYS_TIME_DECAY", t0, 15*time.Minute); err != nil {
		t.Fatalf("RecordPostExitCooldown: %v", err)
	}
	ok, reason, _ := rg.CheckEntry("XAUUSDc", "PAT55", "BUY", nil, 2, 5.0, t0.Add(5*time.Minute))
	if ok {
		t.Fatalf("expected cooldown block, got allowed (%s)", reason)
	}
	// Different strategy on same symbol is allowed
	ok, reason, _ = rg.CheckEntry("XAUUSDc", "F2", "BUY", nil, 2, 5.0, t0.Add(5*time.Minute))
	if !ok {
		t.Fatalf("expected different strategy allowed, got blocked: %s", reason)
	}
	// After 16m cooldown expires -> allowed
	ok, reason, _ = rg.CheckEntry("XAUUSDc", "PAT55", "BUY", nil, 2, 5.0, t0.Add(16*time.Minute))
	if !ok {
		t.Fatalf("expected allowed after cooldown expiry, got: %s", reason)
	}

	// Fail-closed on stale data (>2s)
	st, _ := rg.Evaluate(t0.Add(17*time.Minute), 1000.0, 1000.0, 3.5)
	if !st.DataStale {
		t.Fatalf("expected DataStale=true when age=3.5s")
	}
	ok, _, _ = rg.CheckEntry("BTCUSDc", "F2", "SELL", nil, 2, 5.0, t0.Add(17*time.Minute))
	if ok {
		t.Fatalf("expected entry blocked on stale data")
	}
}

func TestPostExitCooldownDefaultFiveMinutes(t *testing.T) {
	if got := DefaultConfig().PostExitCooldownSec; got != 300 {
		t.Fatalf("default PostExitCooldownSec=%d, want 300", got)
	}

	t.Setenv("GUARD_POST_EXIT_COOLDOWN_SEC", "")
	if got := LoadConfigFromEnv().PostExitCooldownSec; got != 300 {
		t.Fatalf("LoadConfigFromEnv default PostExitCooldownSec=%d, want 300", got)
	}
	t.Setenv("GUARD_POST_EXIT_COOLDOWN_SEC", "300")
	if got := LoadConfigFromEnv().PostExitCooldownSec; got != 300 {
		t.Fatalf("env GUARD_POST_EXIT_COOLDOWN_SEC=300 loaded %d", got)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "risk_state.json")
	cfg := DefaultConfig()
	t0 := time.Date(2026, 12, 22, 15, 37, 10, 0, time.UTC)

	rg, err := LoadOrInit(path, cfg, t0, 1000.0)
	if err != nil {
		t.Fatalf("LoadOrInit: %v", err)
	}
	rg.Evaluate(t0, 1000.0, 1000.0, 0.3)

	if err := rg.RecordPostExitCooldown("XAUUSDc", "UNKNOWN", 4718571423, "PEAK_GIVEBACK_CLOSE", t0, 0); err != nil {
		t.Fatalf("RecordPostExitCooldown: %v", err)
	}
	st := rg.State()
	entry, ok := st.PostExitCooldowns["XAUUSD|UNKNOWN"]
	if !ok {
		t.Fatalf("missing XAUUSD|UNKNOWN cooldown: %+v", st.PostExitCooldowns)
	}
	wantExp := t0.Add(5 * time.Minute).UTC().Format(time.RFC3339)
	if entry.ExpiresAt != wantExp {
		t.Fatalf("expires_at=%s, want %s (now+5m)", entry.ExpiresAt, wantExp)
	}

	allowed, reason, _ := rg.CheckEntry("XAUUSDc", "UNKNOWN", "BUY", nil, 2, 5.0, t0.Add(4*time.Minute+59*time.Second))
	if allowed {
		t.Fatalf("expected 5m cooldown still blocking at 4m59s, got allowed (%s)", reason)
	}
	allowed, reason, _ = rg.CheckEntry("XAUUSDc", "UNKNOWN", "BUY", nil, 2, 5.0, t0.Add(5*time.Minute))
	if !allowed {
		t.Fatalf("expected entry released at 5m expiry, got blocked: %s", reason)
	}
}

func TestConcurrentDuplicateClosePrevention(t *testing.T) {
	cfg := DefaultConfig()
	cfg.JournalDir = t.TempDir()
	cfg.ShadowMode = true
	exec := NewOrderExecutor(cfg)

	pos := Position{Ticket: 99999, Symbol: "BTCUSDc", Profit: 55.0}
	now := time.Now().UTC()

	var accepted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if exec.ClosePosition(pos, "PROFIT_LOCK_STEP_2", nil, now) {
				accepted.Add(1)
			}
		}()
	}
	wg.Wait()

	if accepted.Load() != 1 {
		t.Fatalf("expected exactly 1 close accepted under 16 concurrent callers, got %d", accepted.Load())
	}
	if exec.TicketStateOf(pos.Ticket) != StateCloseRequested {
		t.Fatalf("expected state CLOSE_REQUESTED, got %s", exec.TicketStateOf(pos.Ticket))
	}
	exec.MarkClosed(pos.Ticket)
	if exec.TicketStateOf(pos.Ticket) != StateClosed {
		t.Fatalf("expected state CLOSED, got %s", exec.TicketStateOf(pos.Ticket))
	}
}

func TestMonitorPoolConcurrentDispatch(t *testing.T) {
	cfg := DefaultConfig()
	cfg.PartialTP.Enabled = false // legacy 4-step ladder path
	cfg.JournalDir = t.TempDir()
	cfg.ShadowMode = true
	now := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)

	gate, _ := LoadOrInit(filepath.Join(cfg.JournalDir, "risk_state.json"), cfg, now, 1000.0)
	exec := NewOrderExecutor(cfg)
	pool := NewMonitorPool(cfg, exec, gate)
	defer pool.Stop()

	ctx := context.Background()
	// Push MFE to +6% then drop to +1% -> worker should trigger Step 2 close
	pool.Dispatch(ctx, Snapshot{
		Seq:        1,
		FetchedAt:  now,
		DataAgeSec: 0.2,
		Account: AccountPayload{
			Balance: 1000, Equity: 1060, Connected: true,
			OpenPositions: []Position{{Ticket: 777, Symbol: "BTCUSDc", Type: "SELL", Profit: 60, Magic: 888915, Comment: "BTCUSD_PAT55"}},
		},
	}, 1000.0)
	time.Sleep(30 * time.Millisecond)

	pool.Dispatch(ctx, Snapshot{
		Seq:        2,
		FetchedAt:  now.Add(time.Second),
		DataAgeSec: 0.2,
		Account: AccountPayload{
			Balance: 1000, Equity: 1010, Connected: true,
			OpenPositions: []Position{{Ticket: 777, Symbol: "BTCUSDc", Type: "SELL", Profit: 10, Magic: 888915, Comment: "BTCUSD_PAT55"}},
		},
	}, 1000.0)
	time.Sleep(50 * time.Millisecond)

	if exec.TicketStateOf(777) != StateCloseRequested {
		t.Fatalf("expected ticket 777 CLOSE_REQUESTED by concurrent worker, got %s", exec.TicketStateOf(777))
	}
}

func TestRiskStateJSONIncludesNewsBlackoutFields(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "risk_state.json")
	cfg := DefaultConfig()
	now := time.Date(2026, 12, 23, 13, 30, 0, 0, time.UTC)
	gate, err := LoadOrInit(path, cfg, now, 1000.0)
	if err != nil {
		t.Fatal(err)
	}
	until := now.Add(30 * time.Minute).Format(time.RFC3339)
	gate.SetNewsBlackout(true, "Core PCE Price Index m/m + Final GDP q/q", until, []string{"NewsEvent_Directional"}, "live")
	gate.Evaluate(now, 1000.0, 1000.0, 0.2)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"news_blackout_active", "news_blackout_event", "news_blackout_until_utc", "news_exempt_engines"} {
		if _, ok := payload[key]; !ok {
			t.Fatalf("missing %s in %s", key, string(raw))
		}
	}
	if payload["news_blackout_active"] != true {
		t.Fatalf("active=%v", payload["news_blackout_active"])
	}
	if !strings.Contains(fmtString(payload["news_blackout_event"]), "Core PCE") {
		t.Fatalf("event=%v", payload["news_blackout_event"])
	}
	exempt, _ := payload["news_exempt_engines"].([]any)
	if len(exempt) != 1 || exempt[0] != "NewsEvent_Directional" {
		t.Fatalf("exempt=%v", payload["news_exempt_engines"])
	}
}

func fmtString(v any) string {
	s, _ := v.(string)
	return s
}
