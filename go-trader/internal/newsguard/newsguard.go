// Package newsguard implements the USD high-impact red-news blackout used by
// the Go guard sidecar. Network I/O stays on a background refresher so the
// 500ms guard loop only reads in-memory state.
package newsguard

import (
	"context"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Status is a snapshot of the current blackout for risk_state.json and gates.
type Status struct {
	Active        bool
	Event         string
	Until         time.Time
	ExemptEngines []string
	Source        string
}

// Guard holds the in-memory calendar and answers blackout queries.
type Guard struct {
	mu sync.RWMutex

	cfg    Config
	client *http.Client
	logf   func(string, ...any)

	rawEvents []Event
	redNews   []parsedEvent
	windows   []mergedWindow
	fetchedAt time.Time
	source    string
	usable    bool
}

// New builds a Guard. A nil client uses a timeout-bounded default HTTP client.
func New(cfg Config) *Guard {
	if cfg.CalendarURL == "" {
		cfg.CalendarURL = DefaultCalendarURL
	}
	if cfg.CachePath == "" {
		cfg.CachePath = DefaultCachePath
	}
	if cfg.RefreshInterval <= 0 {
		cfg.RefreshInterval = time.Duration(DefaultRefreshMin) * time.Minute
	}
	if cfg.Window <= 0 {
		cfg.Window = time.Duration(DefaultWindowMin) * time.Minute
	}
	if cfg.CacheMaxAge <= 0 {
		cfg.CacheMaxAge = time.Duration(DefaultCacheMaxAgeH) * time.Hour
	}
	if cfg.HTTPTimeout <= 0 {
		cfg.HTTPTimeout = DefaultHTTPTimeout
	}
	if len(cfg.ExemptEngines) == 0 {
		cfg.ExemptEngines = []string{DefaultExemptEngine}
	}
	return &Guard{
		cfg: cfg,
		client: &http.Client{
			Timeout: cfg.HTTPTimeout,
		},
		logf:   log.Printf,
		source: "none",
	}
}

// SetHTTPClient replaces the HTTP client (tests).
func (g *Guard) SetHTTPClient(c *http.Client) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if c != nil {
		g.client = c
	}
}

// SetLogger replaces the warning logger (tests).
func (g *Guard) SetLogger(logf func(string, ...any)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if logf != nil {
		g.logf = logf
	}
}

// LoadCache reads the on-disk calendar into memory. Missing or corrupt files
// leave the guard without a usable calendar until a live fetch succeeds.
func (g *Guard) LoadCache(now time.Time) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.loadCacheLocked(now)
}

func (g *Guard) loadCacheLocked(now time.Time) error {
	fetchedAt, events, err := readCacheFile(g.cfg.CachePath)
	if err != nil {
		g.markUnusableLocked()
		return err
	}
	if !g.cacheFreshLocked(fetchedAt, now) {
		g.markUnusableLocked()
		g.warnLocked("newsguard: cache at %s is older than %s; treating calendar as unusable", g.cfg.CachePath, g.cfg.CacheMaxAge)
		return nil
	}
	g.applyCalendarLocked(events, fetchedAt, "cache")
	return nil
}

// Refresh fetches the live calendar. On failure it falls back to a still-fresh
// cache. It never panics; callers can ignore the error and keep looping.
func (g *Guard) Refresh(ctx context.Context, now time.Time) error {
	if ctx == nil {
		ctx = context.Background()
	}
	g.mu.RLock()
	url := g.cfg.CalendarURL
	client := g.client
	timeout := g.cfg.HTTPTimeout
	g.mu.RUnlock()

	fetchCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	type result struct {
		events []Event
		err    error
	}
	ch := make(chan result, 1)
	go func() {
		events, err := fetchCalendar(fetchCtx, client, url)
		ch <- result{events: events, err: err}
	}()

	var events []Event
	var fetchErr error
	select {
	case <-fetchCtx.Done():
		fetchErr = fetchCtx.Err()
	case res := <-ch:
		events, fetchErr = res.events, res.err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if fetchErr == nil {
		if err := writeCacheAtomic(g.cfg.CachePath, now.UTC(), events); err != nil {
			g.warnLocked("newsguard: cache write failed: %v", err)
		}
		g.applyCalendarLocked(events, now.UTC(), "live")
		return nil
	}

	g.warnLocked("newsguard: live fetch failed: %v", fetchErr)
	if err := g.fallbackToCacheLocked(now); err != nil {
		g.warnLocked("newsguard: cache fallback failed: %v", err)
	}
	if !g.usable {
		if g.cfg.FailClosed {
			g.warnLocked("newsguard: no usable calendar; fail-closed blackout active for non-exempt engines")
		} else {
			g.warnLocked("newsguard: no usable calendar; fail-open (news_blackout_active=false)")
		}
	}
	return fetchErr
}

// Start loads any existing cache, refreshes once, then refreshes on the
// configured interval until ctx is cancelled. Refresh errors never stop the loop.
func (g *Guard) Start(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now().UTC()
	if err := g.LoadCache(now); err != nil {
		g.mu.Lock()
		g.warnLocked("newsguard: initial cache load: %v", err)
		g.mu.Unlock()
	}
	_ = g.Refresh(ctx, time.Now().UTC())

	ticker := time.NewTicker(g.cfg.RefreshInterval)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = g.Refresh(ctx, time.Now().UTC())
			}
		}
	}()
}

// IsEngineBlocked reports whether engineName is blocked at now.
// NewsEvent_Directional and NEWS_DIR are allowed even during a blackout.
func (g *Guard) IsEngineBlocked(engineName string, now time.Time) (blocked bool, event string, remaining time.Duration) {
	if g.isExempt(engineName) {
		return false, "", 0
	}
	st := g.Status(now)
	if !st.Active {
		return false, "", 0
	}
	remain := time.Duration(0)
	if !st.Until.IsZero() {
		remain = st.Until.Sub(now)
		if remain < 0 {
			remain = 0
		}
	}
	return true, st.Event, remain
}

// Status returns the current blackout snapshot. It does no network I/O.
func (g *Guard) Status(now time.Time) Status {
	g.mu.RLock()
	defer g.mu.RUnlock()

	st := Status{
		ExemptEngines: append([]string(nil), g.cfg.ExemptEngines...),
		Source:        g.source,
	}
	if !g.usable {
		if g.cfg.FailClosed {
			st.Active = true
			st.Event = calendarUnavailableEvt
			st.Source = "none"
			return st
		}
		st.Active = false
		st.Source = "none"
		return st
	}
	w, ok := windowAt(g.windows, now)
	if !ok {
		st.Active = false
		return st
	}
	st.Active = true
	st.Event = eventLabel(w.Events)
	st.Until = w.End.UTC()
	return st
}

// NextRedNews returns the next USD red-news event at or after now.
func (g *Guard) NextRedNews(now time.Time) (Event, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	ev, ok := nextRedNews(g.redNews, now)
	if !ok {
		return Event{}, false
	}
	return ev.Event, true
}

// ExemptEngines returns a copy of the configured exemption list.
func (g *Guard) ExemptEngines() []string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return append([]string(nil), g.cfg.ExemptEngines...)
}

func (g *Guard) isExempt(engineName string) bool {
	name := strings.TrimSpace(engineName)
	if name == "" {
		return false
	}
	if strings.EqualFold(name, ExemptAliasNewsDir) {
		return true
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	for _, ex := range g.cfg.ExemptEngines {
		if strings.EqualFold(name, strings.TrimSpace(ex)) {
			return true
		}
	}
	return false
}

func (g *Guard) applyCalendarLocked(events []Event, fetchedAt time.Time, source string) {
	g.rawEvents = append([]Event(nil), events...)
	g.redNews = filterRedNews(parseEvents(events))
	g.windows = buildMergedWindows(g.redNews, g.cfg.Window)
	g.fetchedAt = fetchedAt.UTC()
	g.source = source
	g.usable = true
}

func (g *Guard) fallbackToCacheLocked(now time.Time) error {
	fetchedAt, events, err := readCacheFile(g.cfg.CachePath)
	if err != nil {
		if !g.usable || !g.cacheFreshLocked(g.fetchedAt, now) {
			g.markUnusableLocked()
		}
		return err
	}
	if !g.cacheFreshLocked(fetchedAt, now) {
		g.markUnusableLocked()
		g.warnLocked("newsguard: cached calendar is older than %s", g.cfg.CacheMaxAge)
		return nil
	}
	g.applyCalendarLocked(events, fetchedAt, "cache")
	return nil
}

func (g *Guard) cacheFreshLocked(fetchedAt, now time.Time) bool {
	if fetchedAt.IsZero() {
		return false
	}
	age := now.UTC().Sub(fetchedAt.UTC())
	if age < 0 {
		age = -age
	}
	return age <= g.cfg.CacheMaxAge
}

func (g *Guard) markUnusableLocked() {
	g.rawEvents = nil
	g.redNews = nil
	g.windows = nil
	g.fetchedAt = time.Time{}
	g.source = "none"
	g.usable = false
}

func (g *Guard) warnLocked(format string, args ...any) {
	if g.logf != nil {
		g.logf(format, args...)
	}
}
