package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestRadarOnceWritesSignal(t *testing.T) {
	ff := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<weeklyevents><event><title>CPI m/m</title><country>USD</country><date>12-21-2026</date><time>8:30am</time><impact>High</impact></event></weeklyevents>`))
	}))
	defer ff.Close()
	cd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<rss><channel></channel></rss>`))
	}))
	defer cd.Close()
	t.Setenv("X_RADAR_FF_URL", ff.URL)
	t.Setenv("X_RADAR_COINDESK_URL", cd.URL)

	dir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{"--once", "--journal", dir, "--port", "8096"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d stderr %s", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "x_radar_signal.json")); err != nil {
		t.Fatal(err)
	}
}
