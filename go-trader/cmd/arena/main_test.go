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
