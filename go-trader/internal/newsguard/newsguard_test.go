package newsguard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func cpiEvent() Event {
	return Event{
		Title:   "CPI m/m",
		Country: "USD",
		Impact:  "High",
		Date:    "2026-12-23T08:30:00-05:00",
	}
}

func cpiTime() time.Time {
	t, err := time.Parse(time.RFC3339, "2026-12-23T08:30:00-05:00")
	if err != nil {
		panic(err)
	}
	return t
}

func newTestGuard(t *testing.T, events []Event, fetchedAt time.Time) *Guard {
	t.Helper()
	dir := t.TempDir()
	cfg := DefaultConfig()
	cfg.CachePath = filepath.Join(dir, "news_calendar_cache.json")
	if err := writeCacheAtomic(cfg.CachePath, fetchedAt, events); err != nil {
		t.Fatalf("seed cache: %v", err)
	}
	g := New(cfg)
	if err := g.LoadCache(fetchedAt); err != nil {
		t.Fatalf("LoadCache: %v", err)
	}
	return g
}

func TestWindowBoundariesInclusive(t *testing.T) {
	eventAt := cpiTime()
	g := newTestGuard(t, []Event{cpiEvent()}, eventAt)
	window := 30 * time.Minute

	cases := []struct {
		name    string
		now     time.Time
		blocked bool
	}{
		{"before", eventAt.Add(-window - time.Second), false},
		{"exactly_at_start", eventAt.Add(-window), true},
		{"inside", eventAt, true},
		{"exactly_at_end", eventAt.Add(window), true},
		{"after", eventAt.Add(window + time.Second), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			blocked, event, remaining := g.IsEngineBlocked("F2_M30_Donchian", tc.now)
			if blocked != tc.blocked {
				t.Fatalf("blocked=%v want %v event=%q remaining=%s", blocked, tc.blocked, event, remaining)
			}
			st := g.Status(tc.now)
			if st.Active != tc.blocked {
				t.Fatalf("Status.Active=%v want %v", st.Active, tc.blocked)
			}
			if tc.blocked {
				if event != "CPI m/m" {
					t.Fatalf("event=%q", event)
				}
				if remaining != eventAt.Add(window).Sub(tc.now) {
					t.Fatalf("remaining=%s want %s", remaining, eventAt.Add(window).Sub(tc.now))
				}
				if !st.Until.Equal(eventAt.Add(window).UTC()) {
					t.Fatalf("until=%s", st.Until)
				}
			}
		})
	}
}

func TestFiltersIgnoreNonQualifyingEvents(t *testing.T) {
	eventAt := cpiTime()
	events := []Event{
		{Title: "CPI m/m", Country: "EUR", Impact: "High", Date: eventAt.Format(time.RFC3339)},
		{Title: "CPI m/m", Country: "USD", Impact: "Medium", Date: eventAt.Format(time.RFC3339)},
		{Title: "CPI m/m", Country: "USD", Impact: "Low", Date: eventAt.Format(time.RFC3339)},
		{Title: "Bank Holiday", Country: "USD", Impact: "Holiday", Date: eventAt.Format(time.RFC3339)},
		{Title: "Crude Oil Inventories", Country: "USD", Impact: "High", Date: eventAt.Format(time.RFC3339)},
		{Title: "Final GDP q/q", Country: "GBP", Impact: "High", Date: eventAt.Format(time.RFC3339)},
	}
	g := newTestGuard(t, events, eventAt)
	blocked, event, _ := g.IsEngineBlocked("D1_H4_H1_SystemB", eventAt)
	if blocked {
		t.Fatalf("expected no blackout, got event=%q", event)
	}
	if g.Status(eventAt).Active {
		t.Fatal("Status should be inactive")
	}
}

func TestKeywordMatchesUSDHighTitles(t *testing.T) {
	eventAt := cpiTime()
	titles := []string{
		"Fed Chair Speaks",
		"FOMC Statement",
		"Federal Funds Rate",
		"CPI m/m",
		"Core CPI m/m",
		"NFP",
		"Non-Farm Employment Change",
		"PPI m/m",
		"Core PPI m/m",
		"PCE Price Index m/m",
		"Core PCE Price Index m/m",
		"Final GDP q/q",
		"Powell Speaks",
		"Retail Sales m/m",
		"Unemployment Rate",
	}
	for _, title := range titles {
		t.Run(title, func(t *testing.T) {
			g := newTestGuard(t, []Event{{
				Title: title, Country: "USD", Impact: "High", Date: eventAt.Format(time.RFC3339),
			}}, eventAt)
			blocked, event, _ := g.IsEngineBlocked("Patterns55_MultiTF", eventAt)
			if !blocked {
				t.Fatalf("expected block for %q", title)
			}
			if event != title {
				t.Fatalf("event=%q want %q", event, title)
			}
		})
	}
}

func TestNewsEventDirectionalExemptDuringBlackout(t *testing.T) {
	eventAt := cpiTime()
	g := newTestGuard(t, []Event{
		cpiEvent(),
		{Title: "FOMC Statement", Country: "USD", Impact: "High", Date: eventAt.Add(10 * time.Minute).Format(time.RFC3339)},
	}, eventAt)

	for _, engine := range []string{"NewsEvent_Directional", "newsevent_directional", "NEWS_DIR", "news_dir"} {
		blocked, event, remaining := g.IsEngineBlocked(engine, eventAt)
		if blocked || event != "" || remaining != 0 {
			t.Fatalf("%s should be allowed, got blocked=%v event=%q remaining=%s", engine, blocked, event, remaining)
		}
	}

	for _, engine := range []string{"F2_M30_Donchian", "D1_H4_H1_SystemB", "Patterns55_MultiTF", "SomeOtherEngine"} {
		blocked, event, remaining := g.IsEngineBlocked(engine, eventAt)
		if !blocked {
			t.Fatalf("%s should be blocked", engine)
		}
		if event == "" {
			t.Fatalf("%s missing event name", engine)
		}
		if remaining <= 0 {
			t.Fatalf("%s remaining=%s", engine, remaining)
		}
	}

	st := g.Status(eventAt)
	if !st.Active {
		t.Fatal("expected active blackout")
	}
	if len(st.ExemptEngines) != 1 || st.ExemptEngines[0] != "NewsEvent_Directional" {
		t.Fatalf("exempt=%v", st.ExemptEngines)
	}
}

func TestOverlappingWindowsMerge(t *testing.T) {
	first := cpiTime()
	second := first.Add(20 * time.Minute)
	g := newTestGuard(t, []Event{
		{Title: "CPI m/m", Country: "USD", Impact: "High", Date: first.Format(time.RFC3339)},
		{Title: "Core PCE Price Index m/m", Country: "USD", Impact: "High", Date: second.Format(time.RFC3339)},
	}, first)

	now := first.Add(10 * time.Minute)
	st := g.Status(now)
	if !st.Active {
		t.Fatal("expected merged blackout")
	}
	wantUntil := second.Add(30 * time.Minute).UTC()
	if !st.Until.Equal(wantUntil) {
		t.Fatalf("merged until=%s want %s", st.Until, wantUntil)
	}
	if !strings.Contains(st.Event, "CPI m/m") || !strings.Contains(st.Event, "Core PCE Price Index m/m") {
		t.Fatalf("merged event=%q", st.Event)
	}
}

func TestCacheFallbackOnHTTPErrorAnd429(t *testing.T) {
	eventAt := cpiTime()
	for _, status := range []int{http.StatusInternalServerError, http.StatusTooManyRequests} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				_, _ = w.Write([]byte("nope"))
			}))
			defer srv.Close()

			dir := t.TempDir()
			cfg := DefaultConfig()
			cfg.CachePath = filepath.Join(dir, "news_calendar_cache.json")
			cfg.CalendarURL = srv.URL
			if err := writeCacheAtomic(cfg.CachePath, eventAt, []Event{cpiEvent()}); err != nil {
				t.Fatal(err)
			}
			g := New(cfg)
			g.SetHTTPClient(srv.Client())
			var logs []string
			g.SetLogger(func(format string, args ...any) {
				logs = append(logs, format)
			})
			if err := g.LoadCache(eventAt); err != nil {
				t.Fatal(err)
			}
			if err := g.Refresh(context.Background(), eventAt); err == nil {
				t.Fatal("expected refresh error")
			}
			blocked, event, _ := g.IsEngineBlocked("F2_M30_Donchian", eventAt)
			if !blocked || event != "CPI m/m" {
				t.Fatalf("cache fallback failed blocked=%v event=%q", blocked, event)
			}
			if g.Status(eventAt).Source != "cache" {
				t.Fatalf("source=%q", g.Status(eventAt).Source)
			}
		})
	}
}

func TestStaleCacheFailOpenAndFailClosed(t *testing.T) {
	eventAt := cpiTime()
	staleFetched := eventAt.Add(-8 * 24 * time.Hour)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	t.Run("fail_open", func(t *testing.T) {
		dir := t.TempDir()
		cfg := DefaultConfig()
		cfg.CachePath = filepath.Join(dir, "news_calendar_cache.json")
		cfg.CalendarURL = srv.URL
		cfg.FailClosed = false
		if err := writeCacheAtomic(cfg.CachePath, staleFetched, []Event{cpiEvent()}); err != nil {
			t.Fatal(err)
		}
		g := New(cfg)
		g.SetHTTPClient(srv.Client())
		var warned bool
		g.SetLogger(func(format string, args ...any) {
			if strings.Contains(format, "fail-open") || strings.Contains(format, "older") {
				warned = true
			}
		})
		_ = g.LoadCache(eventAt)
		_ = g.Refresh(context.Background(), eventAt)
		blocked, _, _ := g.IsEngineBlocked("F2_M30_Donchian", eventAt)
		if blocked {
			t.Fatal("fail-open should not block")
		}
		st := g.Status(eventAt)
		if st.Active || st.Source != "none" {
			t.Fatalf("status=%+v", st)
		}
		if !warned {
			t.Fatal("expected warning log")
		}
	})

	t.Run("fail_closed", func(t *testing.T) {
		dir := t.TempDir()
		cfg := DefaultConfig()
		cfg.CachePath = filepath.Join(dir, "news_calendar_cache.json")
		cfg.CalendarURL = srv.URL
		cfg.FailClosed = true
		if err := writeCacheAtomic(cfg.CachePath, staleFetched, []Event{cpiEvent()}); err != nil {
			t.Fatal(err)
		}
		g := New(cfg)
		g.SetHTTPClient(srv.Client())
		_ = g.LoadCache(eventAt)
		_ = g.Refresh(context.Background(), eventAt)
		blocked, event, _ := g.IsEngineBlocked("F2_M30_Donchian", eventAt)
		if !blocked {
			t.Fatal("fail-closed should block non-exempt engines")
		}
		if event != calendarUnavailableEvt {
			t.Fatalf("event=%q", event)
		}
		blockedNews, _, _ := g.IsEngineBlocked("NewsEvent_Directional", eventAt)
		if blockedNews {
			t.Fatal("NewsEvent_Directional must stay exempt even when fail-closed")
		}
		if !g.Status(eventAt).Active {
			t.Fatal("fail-closed status should be active")
		}
	})
}

func TestAtomicCacheRoundTripAndBareArray(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "news_calendar_cache.json")
	fetched := cpiTime().UTC()
	events := []Event{cpiEvent(), {Title: "Final GDP q/q", Country: "USD", Impact: "High", Date: cpiEvent().Date}}
	if err := writeCacheAtomic(path, fetched, events); err != nil {
		t.Fatal(err)
	}
	gotAt, gotEvents, err := readCacheFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !gotAt.Equal(fetched) {
		t.Fatalf("fetched_at=%s want %s", gotAt, fetched)
	}
	if len(gotEvents) != 2 || gotEvents[0].Title != "CPI m/m" {
		t.Fatalf("events=%v", gotEvents)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var wrapped cacheFile
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		t.Fatal(err)
	}
	if wrapped.FetchedAtUTC == "" || len(wrapped.Events) != 2 {
		t.Fatalf("wrapped=%+v", wrapped)
	}

	barePath := filepath.Join(dir, "bare.json")
	bare, _ := json.Marshal(events)
	if err := os.WriteFile(barePath, bare, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.CachePath = barePath
	g := New(cfg)
	if err := g.LoadCache(time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	blocked, event, _ := g.IsEngineBlocked("F2_M30_Donchian", cpiTime())
	if !blocked || !strings.Contains(event, "CPI m/m") {
		t.Fatalf("bare array cache blocked=%v event=%q", blocked, event)
	}
}

func TestLiveFetchWritesCacheAndSourceLive(t *testing.T) {
	eventAt := cpiTime()
	payload, _ := json.Marshal([]Event{cpiEvent()})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Errorf("missing User-Agent")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfg := DefaultConfig()
	cfg.CachePath = filepath.Join(dir, "news_calendar_cache.json")
	cfg.CalendarURL = srv.URL
	g := New(cfg)
	g.SetHTTPClient(srv.Client())
	if err := g.Refresh(context.Background(), eventAt); err != nil {
		t.Fatal(err)
	}
	if g.Status(eventAt).Source != "live" {
		t.Fatalf("source=%q", g.Status(eventAt).Source)
	}
	if _, err := os.Stat(cfg.CachePath); err != nil {
		t.Fatal(err)
	}
	blocked, event, _ := g.IsEngineBlocked("D1_H4_H1_SystemB", eventAt)
	if !blocked || event != "CPI m/m" {
		t.Fatalf("blocked=%v event=%q", blocked, event)
	}
}

func TestRefreshTimeoutDoesNotStall(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("[]"))
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfg := DefaultConfig()
	cfg.CachePath = filepath.Join(dir, "news_calendar_cache.json")
	cfg.CalendarURL = srv.URL
	cfg.HTTPTimeout = 200 * time.Millisecond
	g := New(cfg)
	g.SetHTTPClient(&http.Client{Timeout: cfg.HTTPTimeout})
	start := time.Now()
	err := g.Refresh(context.Background(), time.Now().UTC())
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected timeout")
	}
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("refresh stalled for %s", elapsed)
	}
}

func TestConcurrentStatusAndIsEngineBlocked(t *testing.T) {
	g := newTestGuard(t, []Event{cpiEvent()}, cpiTime())
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_ = g.Status(cpiTime())
				_, _, _ = g.IsEngineBlocked("F2_M30_Donchian", cpiTime())
				_, _, _ = g.IsEngineBlocked("NewsEvent_Directional", cpiTime())
			}
		}()
	}
	wg.Wait()
}

func TestLoadConfigFromEnv(t *testing.T) {
	t.Setenv("NEWS_GUARD_REFRESH_MIN", "15")
	t.Setenv("NEWS_GUARD_WINDOW_MIN", "45")
	t.Setenv("NEWS_GUARD_CACHE_MAX_AGE_H", "24")
	t.Setenv("NEWS_GUARD_FAIL_CLOSED", "true")
	t.Setenv("NEWS_GUARD_EXEMPT_ENGINES", "NewsEvent_Directional,NEWS_DIR")
	t.Setenv("NEWS_GUARD_CACHE_PATH", "/tmp/custom_cache.json")
	cfg := LoadConfigFromEnv()
	if cfg.RefreshInterval != 15*time.Minute {
		t.Fatalf("refresh=%s", cfg.RefreshInterval)
	}
	if cfg.Window != 45*time.Minute {
		t.Fatalf("window=%s", cfg.Window)
	}
	if cfg.CacheMaxAge != 24*time.Hour {
		t.Fatalf("max age=%s", cfg.CacheMaxAge)
	}
	if !cfg.FailClosed {
		t.Fatal("fail closed")
	}
	if cfg.CachePath != "/tmp/custom_cache.json" {
		t.Fatalf("cache path=%s", cfg.CachePath)
	}
	if len(cfg.ExemptEngines) != 2 {
		t.Fatalf("exempt=%v", cfg.ExemptEngines)
	}
}

func TestMissingCacheFailOpen(t *testing.T) {
	dir := t.TempDir()
	cfg := DefaultConfig()
	cfg.CachePath = filepath.Join(dir, "missing.json")
	g := New(cfg)
	_ = g.LoadCache(time.Now().UTC())
	if g.Status(time.Now().UTC()).Active {
		t.Fatal("missing cache should fail open")
	}
}
