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

func fixtureBars(t *testing.T, name string) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "python_parity.json"))
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Patterns map[string]struct {
			Bars []map[string]any `json:"bars"`
		} `json:"patterns"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	bars := payload.Patterns[name].Bars
	now := time.Now().Unix()
	for i := range bars {
		bars[i]["timestamp"] = now - int64((len(bars)-1-i)*900)
	}
	return bars
}

func TestScannerOncePrintsReadinessAndUsesGETOnly(t *testing.T) {
	var posts atomic.Int32
	xau := fixtureBars(t, "live_XAUUSDc")
	btc := fixtureBars(t, "live_BTCUSDc")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			posts.Add(1)
			http.Error(w, "no", 405)
			return
		}
		if r.URL.Path != "/api/mt5/bars" {
			http.NotFound(w, r)
			return
		}
		symbol := r.URL.Query().Get("symbol")
		bars := xau
		if strings.Contains(symbol, "BTC") {
			bars = btc
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"bars": bars})
	}))
	defer srv.Close()

	journal := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"--bridge", srv.URL,
		"--symbols", "XAUUSDc,BTCUSDc",
		"--timeframe", "M15",
		"--once",
		"--journal", journal,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d stderr %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "[ENTRY-READINESS]") || !strings.Contains(out, "XAU") || !strings.Contains(out, "BTC") {
		t.Fatalf("stdout %s stderr %s", out, stderr.String())
	}
	if !strings.Contains(out, "HOLD") {
		t.Fatalf("expected HOLD: %s", out)
	}
	if posts.Load() != 0 {
		t.Fatal("scanner issued non-GET")
	}
	if _, err := os.Stat(filepath.Join(journal, "entry_readiness.jsonl")); err == nil {
		t.Fatal("jsonl should be off by default")
	}
}

func TestScannerWriteJSONLAndRefuseJournalCent(t *testing.T) {
	bars := fixtureBars(t, "live_XAUUSDc")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"bars": bars})
	}))
	defer srv.Close()
	journal := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{"--bridge", srv.URL, "--symbols", "XAUUSDc", "--once", "--journal", journal, "--write-jsonl"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d %s", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(journal, "entry_readiness.jsonl")); err != nil {
		t.Fatal(err)
	}

	stderr.Reset()
	stdout.Reset()
	code = run([]string{"--bridge", srv.URL, "--once", "--journal", filepath.Join(journal, "journal_cent"), "--write-jsonl"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("fail-open exit %d", code)
	}
	if !strings.Contains(stderr.String(), "journal_cent") {
		t.Fatalf("expected refuse message, got %s", stderr.String())
	}
}

func TestScannerUsesChangedAtNotBarOpenForStale(t *testing.T) {
	bars := fixtureBars(t, "live_XAUUSDc")
	oldOpen := time.Now().Add(-10 * time.Minute).Unix()
	for i := range bars {
		bars[i]["timestamp"] = oldOpen - int64((len(bars)-1-i)*900)
	}
	fresh := float64(time.Now().Unix())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"bars":        bars,
			"received_at": fresh,
			"changed_at":  fresh,
		})
	}))
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	code := run([]string{"--bridge", srv.URL, "--symbols", "XAUUSDc", "--once", "--journal", t.TempDir()}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d stderr %s", code, stderr.String())
	}
	out := stdout.String()
	if strings.Contains(out, "ตลาดปิด") {
		t.Fatalf("fresh changed_at must not mark market closed: %s", out)
	}
	if !strings.Contains(out, "[ENTRY-READINESS]") {
		t.Fatalf("missing readiness line: %s", out)
	}
}

func TestScannerMarksStaleFromChangedAt(t *testing.T) {
	bars := fixtureBars(t, "live_XAUUSDc")
	stale := float64(time.Now().Add(-3 * time.Minute).Unix())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"bars":        bars,
			"received_at": stale,
			"changed_at":  stale,
		})
	}))
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	code := run([]string{"--bridge", srv.URL, "--symbols", "XAUUSDc", "--once", "--journal", t.TempDir()}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d stderr %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "ตลาดปิด") {
		t.Fatalf("stale changed_at should mark market closed: %s", stdout.String())
	}
}

func TestScannerPrintsPatternTagOnceOnReadinessLine(t *testing.T) {
	bars := fixtureBars(t, "live_XAUUSDc")
	fresh := float64(time.Now().Unix())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"bars":        bars,
			"received_at": fresh,
			"changed_at":  fresh,
		})
	}))
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	code := run([]string{"--bridge", srv.URL, "--symbols", "XAUUSDc", "--once", "--journal", t.TempDir()}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d stderr %s", code, stderr.String())
	}
	out := stdout.String()
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected one stdout line, got %d: %q", len(lines), out)
	}
	if !strings.HasPrefix(lines[0], "[ENTRY-READINESS]") {
		t.Fatalf("line %q", lines[0])
	}
	if strings.Count(out, "แพทเทิร์น:") != 1 {
		t.Fatalf("pattern tag should appear once on the readiness line: %s", out)
	}
	if !strings.Contains(lines[0], "แพทเทิร์น:") {
		t.Fatalf("pattern tag missing from readiness line: %s", lines[0])
	}
}

func TestScannerAllPatternsPrintsSecondaryLine(t *testing.T) {
	bars := fixtureBars(t, "live_XAUUSDc")
	fresh := float64(time.Now().Unix())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("non-GET %s", r.Method)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"bars":        bars,
			"received_at": fresh,
			"changed_at":  fresh,
		})
	}))
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	code := run([]string{"--bridge", srv.URL, "--symbols", "XAUUSDc", "--once", "--journal", t.TempDir(), "--all-patterns"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d stderr %s", code, stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected readiness + patterns lines, got %d: %q", len(lines), stdout.String())
	}
	if !strings.HasPrefix(lines[0], "[ENTRY-READINESS]") {
		t.Fatalf("first line %q", lines[0])
	}
	if strings.Count(lines[0], "แพทเทิร์น:") != 1 {
		t.Fatalf("classic tag should stay on readiness line: %s", lines[0])
	}
	if !strings.HasPrefix(lines[1], "[PATTERNS] XAUUSDc ") {
		t.Fatalf("secondary line %q", lines[1])
	}
}

func TestScannerBridgeErrorFailOpen(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", 500)
	}))
	defer srv.Close()
	var stdout, stderr bytes.Buffer
	code := run([]string{"--bridge", srv.URL, "--symbols", "XAUUSDc", "--once", "--journal", t.TempDir()}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("should fail open, exit %d", code)
	}
	if !strings.Contains(stderr.String(), "scanner") && !strings.Contains(stdout.String(), "[ENTRY-READINESS]") {
		t.Fatalf("stdout %s stderr %s", stdout.String(), stderr.String())
	}
}
