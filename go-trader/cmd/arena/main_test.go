package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fixtureBars(n int, start, step float64) []map[string]any {
	out := make([]map[string]any, n)
	now := time.Now().Unix()
	price := start
	for i := 0; i < n; i++ {
		o := price
		c := price + step
		h := c + 0.4
		l := o - 0.3
		if step < 0 {
			h = o + 0.3
			l = c - 0.4
		}
		out[i] = map[string]any{
			"timestamp": now - int64((n-1-i)*900),
			"open":      o,
			"high":      h,
			"low":       l,
			"close":     c,
			"volume":    100,
		}
		price = c
	}
	return out
}

func TestArenaOnceReadOnlyPrintsBothSymbols(t *testing.T) {
	var posts atomic.Int32
	var sawBars, sawQuotes atomic.Int32
	xau := fixtureBars(90, 3500, 2.2)
	btc := fixtureBars(90, 44000, 18)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			posts.Add(1)
			http.Error(w, "no", 405)
			return
		}
		switch r.URL.Path {
		case "/api/mt5/bars":
			sawBars.Add(1)
			bars := xau
			if strings.Contains(r.URL.Query().Get("symbol"), "BTC") {
				bars = btc
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"bars": bars})
		case "/api/mt5/quotes":
			sawQuotes.Add(1)
			spread := 0.2
			if strings.Contains(r.URL.Query().Get("symbol"), "BTC") {
				spread = 8.0
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"symbol": r.URL.Query().Get("symbol"), "bid": 1.0, "ask": 1.1, "spread": spread})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	journal := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"--once",
		"--bridge", srv.URL,
		"--symbols", "XAUUSDc,BTCUSDc",
		"--timeframe", "M15",
		"--journal", journal,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d stderr %s", code, stderr.String())
	}
	out := stdout.String()
	for _, needle := range []string{"XAUUSDc", "BTCUSDc", "Regime", "Consensus", "1.2%"} {
		if !strings.Contains(out, needle) {
			t.Fatalf("missing %q in output:\n%s\nstderr:\n%s", needle, out, stderr.String())
		}
	}
	if posts.Load() != 0 {
		t.Fatal("arena issued a non-GET request")
	}
	if sawBars.Load() < 2 || sawQuotes.Load() < 2 {
		t.Fatalf("expected bars+quotes for both symbols, bars=%d quotes=%d", sawBars.Load(), sawQuotes.Load())
	}
}

func TestArenaFailOpenOnBridgeError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", 503)
	}))
	defer srv.Close()
	var stdout, stderr bytes.Buffer
	code := run([]string{"--once", "--bridge", srv.URL, "--journal", t.TempDir()}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("fail-open exit %d", code)
	}
	if !strings.Contains(stdout.String()+stderr.String(), "HOLD") && !strings.Contains(stderr.String(), "arena") {
		t.Fatalf("expected fail-open HOLD or error, stdout=%s stderr=%s", stdout.String(), stderr.String())
	}
}

func TestArenaNeverWritesJournalCent(t *testing.T) {
	xau := fixtureBars(60, 3500, 1.0)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/mt5/quotes" {
			_ = json.NewEncoder(w).Encode(map[string]any{"spread": 0.2})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"bars": xau})
	}))
	defer srv.Close()
	root := t.TempDir()
	cent := filepath.Join(root, "journal_cent")
	if err := os.Mkdir(cent, 0o755); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"--once", "--bridge", srv.URL, "--symbols", "XAUUSDc", "--journal", cent}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	entries, err := os.ReadDir(cent)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("arena wrote into journal_cent: %v", entries)
	}
}

func TestArenaReadsRadarFailOpen(t *testing.T) {
	xau := fixtureBars(80, 3500, 2.0)
	btc := fixtureBars(80, 44000, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/mt5/quotes" {
			_ = json.NewEncoder(w).Encode(map[string]any{"spread": 0.2})
			return
		}
		bars := xau
		if strings.Contains(r.URL.Query().Get("symbol"), "BTC") {
			bars = btc
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"bars": bars})
	}))
	defer srv.Close()
	journal := t.TempDir()
	raw := []byte(`{"expires_at":"2099-01-01T00:00:00Z","pairs":{"XAUUSDc":{"status":"pause","severity":"high","headline":"FOMC"}}}`)
	if err := os.WriteFile(filepath.Join(journal, "x_radar_signal.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"--once", "--bridge", srv.URL, "--symbols", "XAUUSDc", "--journal", journal}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "NEWS_OR_WIDE_SPREAD_PAUSE") && !strings.Contains(out, "HOLD") {
		t.Fatalf("news pause should surface:\n%s", out)
	}
}

func arenaFixtureServer(t *testing.T) *httptest.Server {
	t.Helper()
	xau := fixtureBars(90, 3500, 2.2)
	btc := fixtureBars(90, 44000, 18)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "no", 405)
			return
		}
		switch r.URL.Path {
		case "/api/mt5/bars":
			bars := xau
			if strings.Contains(r.URL.Query().Get("symbol"), "BTC") {
				bars = btc
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"bars": bars})
		case "/api/mt5/quotes":
			spread := 0.2
			if strings.Contains(r.URL.Query().Get("symbol"), "BTC") {
				spread = 8.0
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"symbol": r.URL.Query().Get("symbol"), "bid": 1.0, "ask": 1.1, "spread": spread})
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestArenaOnceOutWritesAtomicJSON(t *testing.T) {
	srv := arenaFixtureServer(t)
	defer srv.Close()

	root := t.TempDir()
	outPath := filepath.Join(root, "nested", "go_arena_signal.json")
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"--once",
		"--bridge", srv.URL,
		"--symbols", "XAUUSDc,BTCUSDc",
		"--timeframe", "M15",
		"--journal", t.TempDir(),
		"--out", outPath,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d stderr %s", code, stderr.String())
	}
	if _, err := os.Stat(outPath); err != nil {
		t.Fatalf("expected snapshot file: %v stderr=%s", err, stderr.String())
	}
	if _, err := os.Stat(outPath + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("leftover tmp file: %v", err)
	}
	matches, err := filepath.Glob(filepath.Join(filepath.Dir(outPath), "*.tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("leftover tmp files: %v", matches)
	}
}

func TestArenaOutJSONSchemaFieldsAndTypes(t *testing.T) {
	srv := arenaFixtureServer(t)
	defer srv.Close()

	outPath := filepath.Join(t.TempDir(), "go_arena_signal.json")
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"--once",
		"--bridge", srv.URL,
		"--symbols", "XAUUSDc,BTCUSDc",
		"--journal", t.TempDir(),
		"--out", outPath,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d stderr %s", code, stderr.String())
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("invalid json: %v body=%s", err, raw)
	}
	ts, ok := payload["ts"].(string)
	if !ok || ts == "" {
		t.Fatalf("ts must be non-empty string, got %#v", payload["ts"])
	}
	if _, err := time.Parse(time.RFC3339, ts); err != nil {
		t.Fatalf("ts not RFC3339: %q (%v)", ts, err)
	}
	symbols, ok := payload["symbols"].(map[string]any)
	if !ok {
		t.Fatalf("symbols must be object, got %#v", payload["symbols"])
	}
	for _, name := range []string{"XAUUSDc", "BTCUSDc"} {
		row, ok := symbols[name].(map[string]any)
		if !ok {
			t.Fatalf("%s missing or not object: %#v", name, symbols[name])
		}
		if _, ok := row["regime"].(string); !ok {
			t.Fatalf("%s regime type %T", name, row["regime"])
		}
		if _, ok := row["consensus_direction"].(string); !ok {
			t.Fatalf("%s consensus_direction type %T", name, row["consensus_direction"])
		}
		if _, ok := row["confidence"].(float64); !ok {
			t.Fatalf("%s confidence type %T", name, row["confidence"])
		}
		if _, ok := row["veto_reason"].(string); !ok {
			t.Fatalf("%s veto_reason type %T", name, row["veto_reason"])
		}
		if _, ok := row["active_count"].(float64); !ok {
			t.Fatalf("%s active_count type %T", name, row["active_count"])
		}
		if _, ok := row["gated_count"].(float64); !ok {
			t.Fatalf("%s gated_count type %T", name, row["gated_count"])
		}
		risk, ok := row["risk_cap_pct"].(float64)
		if !ok {
			t.Fatalf("%s risk_cap_pct type %T", name, row["risk_cap_pct"])
		}
		if risk != 0.012 {
			t.Fatalf("%s risk_cap_pct=%v want 0.012", name, risk)
		}
	}
}

func TestArenaOnceOutExitsZero(t *testing.T) {
	srv := arenaFixtureServer(t)
	defer srv.Close()
	outPath := filepath.Join(t.TempDir(), "once.json")
	var stdout, stderr bytes.Buffer
	code := run([]string{"--once", "--bridge", srv.URL, "--journal", t.TempDir(), "--out", outPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("--once --out exit %d stderr %s", code, stderr.String())
	}
	if _, err := os.Stat(outPath); err != nil {
		t.Fatalf("snapshot missing: %v", err)
	}
}
