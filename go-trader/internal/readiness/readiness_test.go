package readiness

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type fixtureFile struct {
	Patterns map[string]liveCase `json:"patterns"`
}

type liveCase struct {
	Bars     []map[string]any `json:"bars"`
	Snapshot map[string]float64 `json:"snapshot"`
	Scored   map[string]any     `json:"scored"`
	FullLast map[string]float64 `json:"full_last"`
}

func loadParity(t *testing.T) fixtureFile {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	path := filepath.Join(filepath.Dir(file), "..", "..", "fixtures", "python_parity.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var payload fixtureFile
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	return payload
}

func barsFromMaps(rows []map[string]any) []Bar {
	out := make([]Bar, 0, len(rows))
	for _, row := range rows {
		out = append(out, Bar{
			Timestamp: row["timestamp"],
			Open:      asFloat(row["open"]),
			High:      asFloat(row["high"]),
			Low:       asFloat(row["low"]),
			Close:     asFloat(row["close"]),
			Volume:    asFloat(row["volume"]),
		})
	}
	return out
}

func asFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	default:
		return math.NaN()
	}
}

func almost(t *testing.T, name string, got, want, eps float64) {
	t.Helper()
	if math.Abs(got-want) > eps {
		t.Fatalf("%s: got %.12f want %.12f", name, got, want)
	}
}

func TestSnapshotAndScoreParityLiveBars(t *testing.T) {
	payload := loadParity(t)
	for _, name := range []string{"live_XAUUSDc", "live_BTCUSDc"} {
		cse := payload.Patterns[name]
		if len(cse.Bars) == 0 {
			t.Fatalf("%s missing bars", name)
		}
		bars := barsFromMaps(cse.Bars)
		snap := SnapshotFromBars(bars)
		if snap == nil {
			t.Fatalf("%s snapshot nil", name)
		}
		almost(t, name+" close", snap.Close, cse.Snapshot["close"], 1e-9)
		almost(t, name+" ema20", snap.EMA20, cse.Snapshot["ema20"], 1e-8)
		almost(t, name+" ema50", snap.EMA50, cse.Snapshot["ema50"], 1e-8)
		almost(t, name+" ema200", snap.EMA200, cse.Snapshot["ema200"], 1e-8)
		almost(t, name+" prev_ema20", snap.PrevEMA20, cse.Snapshot["prev_ema20"], 1e-8)
		almost(t, name+" prev_ema50", snap.PrevEMA50, cse.Snapshot["prev_ema50"], 1e-8)
		almost(t, name+" rsi", snap.RSI, cse.Snapshot["rsi"], 1e-8)
		almost(t, name+" atr", snap.ATR, cse.Snapshot["atr"], 1e-8)

		scored := ComputeStrategyReadiness(snap)
		if scored.Bias != cse.Scored["bias"] {
			t.Fatalf("%s bias %s != %v", name, scored.Bias, cse.Scored["bias"])
		}
		wantPct := int(cse.Scored["readiness_pct"].(float64))
		if scored.ReadinessPct == nil || *scored.ReadinessPct != wantPct {
			t.Fatalf("%s pct %v != %d", name, scored.ReadinessPct, wantPct)
		}
		if scored.PassedCount != int(cse.Scored["passed_count"].(float64)) {
			t.Fatalf("%s passed_count", name)
		}

		ema20, ema50, atr, rsi, closePx, ok := LastFullIndicators(bars)
		if !ok {
			t.Fatalf("%s full indicators missing", name)
		}
		almost(t, name+" full ema20", ema20, cse.FullLast["ema_20"], 1e-8)
		almost(t, name+" full ema50", ema50, cse.FullLast["ema_50"], 1e-8)
		almost(t, name+" full atr", atr, cse.FullLast["atr_14"], 1e-8)
		almost(t, name+" full rsi", rsi, cse.FullLast["rsi_14"], 1e-8)
		almost(t, name+" full close", closePx, cse.FullLast["close"], 1e-9)
	}
}

func TestReadinessPctHalfEven(t *testing.T) {
	if got := ReadinessPct(0, 6); got == nil || *got != 0 {
		t.Fatalf("0/6 = %v", got)
	}
	if got := ReadinessPct(4, 6); got == nil || *got != 67 {
		t.Fatalf("4/6 = %v", got)
	}
	if got := ReadinessPct(6, 6); got == nil || *got != 100 {
		t.Fatalf("6/6 = %v", got)
	}
	if ReadinessPct(0, 0) != nil {
		t.Fatal("0/0 should be nil")
	}
	if got := ReadinessPct(1, 8); got == nil || *got != 12 {
		t.Fatalf("1/8 half-even want 12, got %v", got)
	}
	if got := ReadinessPct(5, 8); got == nil || *got != 62 {
		t.Fatalf("5/8 want 62, got %v", got)
	}
}

func buySnapshot() Snapshot {
	return Snapshot{Close: 2650, EMA20: 2648, EMA50: 2640, EMA200: 2600, PrevEMA20: 2639, PrevEMA50: 2640, RSI: 55, ATR: 8}
}

func sellSnapshot() Snapshot {
	return Snapshot{Close: 2550, EMA20: 2552, EMA50: 2560, EMA200: 2600, PrevEMA20: 2561, PrevEMA50: 2560, RSI: 45, ATR: 8}
}

func TestBuyAndSellStrategyFlags(t *testing.T) {
	buy := buySnapshot()
	buy.PrevEMA20, buy.PrevEMA50, buy.EMA20, buy.EMA50 = 2645, 2640, 2648, 2640
	got := ComputeStrategyReadiness(&buy)
	if got.Bias != "BUY" || strings.Join(got.PassedConditions, ",") != "macro_trend,rsi_confirm" {
		t.Fatalf("buy score %+v", got)
	}
	if got.ReadinessPct == nil || *got.ReadinessPct != 67 {
		t.Fatalf("buy pct %v", got.ReadinessPct)
	}

	sell := sellSnapshot()
	sell.PrevEMA20, sell.PrevEMA50, sell.EMA20, sell.EMA50 = 2555, 2560, 2552, 2560
	got = ComputeStrategyReadiness(&sell)
	if got.Bias != "SELL" || strings.Join(got.MissingConditions, ",") != "mtf_cross" {
		t.Fatalf("sell score %+v", got)
	}

	full := buySnapshot()
	got = ComputeStrategyReadiness(&full)
	if got.ReadinessPct == nil || *got.ReadinessPct != 100 {
		t.Fatalf("full buy %+v", got)
	}
}

func TestFormatLogLineExact(t *testing.T) {
	pct := 33
	now := time.Date(2026, 12, 21, 5, 53, 0, 0, bangkok)
	line := FormatLogLine(
		"BTCUSDc", "SELL", &pct, 2, 6,
		[]string{"macro_trend", "news"},
		[]string{"mtf_cross", "rsi_confirm", "sr_obstacle", "chase"},
		"HOLD", now, "", "",
	)
	want := "[ENTRY-READINESS] 05:53 BTC SELL 33% (2/6) | ✓เทรนด์ ✓ข่าว ✗โมเมนตัม ✗RSI ✗แนวรับ/ต้าน ✗ไล่ราคา | HOLD | ขาด โมเมนตัม, RSI, แนวรับ/ต้าน, ไล่ราคา"
	if line != want {
		t.Fatalf("got  %q\nwant %q", line, want)
	}
}

func TestFormatLogLineRadarAndPattern(t *testing.T) {
	pct := 67
	now := time.Date(2026, 12, 21, 6, 0, 0, 0, bangkok)
	line := FormatLogLine("XAUUSDc", "BUY", &pct, 4, 6, []string{"macro_trend"}, []string{"mtf_cross"}, "HOLD", now, "⚠ข่าวด่วน: FOMC", "แพทเทิร์น: หัวไหล่ (BEAR)")
	if !strings.Contains(line, "⚠ข่าวด่วน: FOMC") || !strings.Contains(line, "แพทเทิร์น: หัวไหล่ (BEAR)") {
		t.Fatalf("missing extras: %s", line)
	}
	if strings.Contains(line, "\n") {
		t.Fatal("line must be single-line")
	}
	if ShortSymbol("XAUUSDc") != "XAU" || ShortSymbol("BTCUSD") != "BTC" || ShortSymbol("ETHUSDc") != "ETH" {
		t.Fatal("short symbol mismatch")
	}
}

func TestJSONLEnsureASCIIAndNullNonFinite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "entry_readiness.jsonl")
	record := map[string]any{
		"symbol":        "XAUUSD",
		"chart_pattern": map[string]any{"label_th": "หัวไหล่"},
		"atr":           math.NaN(),
		"close":         math.Inf(1),
	}
	if err := AppendJSONL(path, record); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "หัวไหล่") {
		t.Fatalf("expected \\u escapes, got %s", text)
	}
	if !strings.Contains(text, `\u0e2b`) && !strings.Contains(strings.ToLower(text), `\u0e2b`) {
		// Thai ห is U+0E2B
		if !strings.Contains(text, `\u`) {
			t.Fatalf("no unicode escapes: %s", text)
		}
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["atr"] != nil || parsed["close"] != nil {
		t.Fatalf("non-finite should be null: %+v", parsed)
	}
}

func TestRadarNoteFailOpen(t *testing.T) {
	root := t.TempDir()
	specialist := filepath.Join(root, "xauusd")
	if err := os.Mkdir(specialist, 0o755); err != nil {
		t.Fatal(err)
	}
	if ReadRadarNote(specialist, "XAUUSD", time.Now()) != "" {
		t.Fatal("missing file should fail open")
	}
	signal := filepath.Join(root, "x_radar_signal.json")
	if err := os.WriteFile(signal, []byte("{not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ReadRadarNote(specialist, "XAUUSDc", time.Now()) != "" {
		t.Fatal("bad json should fail open")
	}

	writeSignal := func(status, headline string, expires time.Time) {
		payload := map[string]any{
			"expires_at": expires.UTC().Format("2006-01-02T15:04:05Z"),
			"pairs": map[string]any{
				"XAUUSDc": map[string]any{"status": status, "headline": headline},
			},
		}
		raw, _ := json.Marshal(payload)
		if err := os.WriteFile(signal, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	writeSignal("pause", "FOMC emergency gold halt", now.Add(-30*time.Second))
	if ReadRadarNote(specialist, "XAU", now) != "" {
		t.Fatal("expired note should be ignored")
	}
	writeSignal("normal", "quiet", now.Add(10*time.Minute))
	if ReadRadarNote(specialist, "XAUUSD", now) != "" {
		t.Fatal("normal status should be ignored")
	}
	long := "FOMC emergency gold halt " + strings.Repeat("x", 80)
	writeSignal("caution", long, now.Add(10*time.Minute))
	note := ReadRadarNote(specialist, "XAUUSDc", now)
	if !strings.HasPrefix(note, "⚠ข่าวด่วน: ") {
		t.Fatalf("note %q", note)
	}
	headline := strings.TrimPrefix(note, "⚠ข่าวด่วน: ")
	if len([]rune(headline)) > 70 {
		t.Fatalf("headline too long: %d", len([]rune(headline)))
	}
}

func TestLiveGatesM15DisablesEntryQuality(t *testing.T) {
	payload := loadParity(t)
	bars := barsFromMaps(payload.Patterns["live_XAUUSDc"].Bars)
	cfg := DefaultGateConfig("M15")
	passed, missing, notes := EvaluateLiveGates(cfg, "BUY", bars, "WAITING_FOR_SETUP", "shadow scan")
	if notes["entry_quality"] != "disabled" {
		t.Fatalf("entry_quality note %q", notes["entry_quality"])
	}
	if notes["spread"] != "not_evaluated" || notes["ml"] != "not_evaluated" {
		t.Fatalf("spread/ml notes %+v", notes)
	}
	foundNews := false
	for _, item := range passed {
		if item == "news" {
			foundNews = true
		}
	}
	if !foundNews {
		t.Fatalf("news should pass on WAITING_FOR_SETUP, passed=%v missing=%v", passed, missing)
	}
}

func TestNewsBlackoutAndLocked(t *testing.T) {
	cfg := DefaultGateConfig("M15")
	_, missing, _ := EvaluateLiveGates(cfg, "BUY", nil, "NEWS_BLACKOUT_ACTIVE", "")
	if len(missing) == 0 || missing[0] != "news" {
		t.Fatalf("blackout missing %v", missing)
	}
	_, _, notes := EvaluateLiveGates(cfg, "BUY", nil, "LOCKED", "")
	if notes["news"] != "not_evaluated" {
		t.Fatalf("locked news note %q", notes["news"])
	}
}

func TestEmitMarketClosedAndJSONLSchema(t *testing.T) {
	dir := t.TempDir()
	rec := Emit(EmitInput{
		JournalDir:      dir,
		Symbol:          "XAUUSDc",
		Timeframe:       "M15",
		Strategy:        "MTF_Momentum_Cross_D",
		Status:          "MARKET_CLOSED",
		Reason:          "MARKET_CLOSED",
		Decision:        "HOLD",
		EarlyExitReason: "MARKET_CLOSED",
		DataStale:       true,
		WriteJSONL:      true,
		Now:             time.Date(2026, 12, 21, 6, 0, 0, 0, bangkok),
	})
	if rec == nil {
		t.Fatal("emit returned nil")
	}
	if rec.Payload["readiness_pct"] != nil {
		t.Fatalf("expected n/a, got %v", rec.Payload["readiness_pct"])
	}
	missing, _ := rec.Payload["missing_conditions"].([]string)
	if len(missing) != 1 || missing[0] != "market_closed" {
		t.Fatalf("missing %v", rec.Payload["missing_conditions"])
	}
	raw, err := os.ReadFile(filepath.Join(dir, "entry_readiness.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"ts", "symbol", "timeframe", "strategy", "bias", "readiness_pct", "passed_count", "total_count", "passed_conditions", "missing_conditions", "decision", "reason"} {
		if _, ok := stored[key]; !ok {
			t.Fatalf("missing key %s", key)
		}
	}
}

func TestEmitShadowScanAppliesGates(t *testing.T) {
	payload := loadParity(t)
	bars := barsFromMaps(payload.Patterns["live_XAUUSDc"].Bars)
	rec := Emit(EmitInput{
		JournalDir: t.TempDir(),
		Symbol:     "XAUUSDc",
		Timeframe:  "M15",
		Strategy:   "shadow",
		Bars:       bars,
		Status:     "WAITING_FOR_SETUP",
		Reason:     "shadow scan",
		Decision:   "HOLD",
		ApplyGates: true,
		GateConfig: DefaultGateConfig("M15"),
		Now:        time.Date(2026, 12, 21, 6, 32, 0, 0, bangkok),
	})
	if rec == nil || rec.Score.ReadinessPct == nil {
		t.Fatal("expected scored record")
	}
	if rec.Score.TotalCount < 6 {
		t.Fatalf("expected ~6 gates, got %d (%v / %v)", rec.Score.TotalCount, rec.Score.PassedConditions, rec.Score.MissingConditions)
	}
	if !strings.HasPrefix(rec.Line, "[ENTRY-READINESS]") {
		t.Fatalf("line %s", rec.Line)
	}
	if rec.Payload["decision"] != "HOLD" || rec.Payload["reason"] != "shadow scan" {
		t.Fatalf("payload %+v", rec.Payload)
	}
}

func TestChaseAndSRHelpers(t *testing.T) {
	if chaseBlockReason("BUY", 110, 100, 4, 2.0) == "" {
		t.Fatal("expected chase block")
	}
	if chaseBlockReason("BUY", 101, 100, 4, 2.0) != "" {
		t.Fatal("did not expect chase block")
	}
}
