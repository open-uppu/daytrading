package newsguard

import (
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultCalendarURL     = "https://nfs.faireconomy.media/ff_calendar_thisweek.json"
	DefaultCachePath       = "journal_cent/news_calendar_cache.json"
	DefaultRefreshMin      = 30
	DefaultWindowMin       = 30
	DefaultCacheMaxAgeH    = 168
	DefaultHTTPTimeout     = 10 * time.Second
	DefaultExemptEngine    = "NewsEvent_Directional"
	ExemptAliasNewsDir     = "NEWS_DIR"
	calendarUnavailableEvt = "NEWS_CALENDAR_UNAVAILABLE"
	userAgent              = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/122.0.0.0 Safari/537.36"
)

// RedNewsKeywords are the case-insensitive title substrings that qualify a
// USD High-impact event for the blackout.
var RedNewsKeywords = []string{
	"Fed",
	"FOMC",
	"Federal Funds Rate",
	"CPI",
	"Core CPI",
	"NFP",
	"Non-Farm",
	"PPI",
	"Core PPI",
	"PCE",
	"Core PCE",
	"GDP",
	"Powell",
	"Retail Sales",
	"Unemployment",
}

// Config controls fetch, cache, window, and exemption behaviour.
type Config struct {
	CalendarURL     string
	CachePath       string
	RefreshInterval time.Duration
	Window          time.Duration
	CacheMaxAge     time.Duration
	FailClosed      bool
	ExemptEngines   []string
	HTTPTimeout     time.Duration
}

// DefaultConfig returns the production defaults from the GB-97 spec.
func DefaultConfig() Config {
	return Config{
		CalendarURL:     DefaultCalendarURL,
		CachePath:       DefaultCachePath,
		RefreshInterval: time.Duration(DefaultRefreshMin) * time.Minute,
		Window:          time.Duration(DefaultWindowMin) * time.Minute,
		CacheMaxAge:     time.Duration(DefaultCacheMaxAgeH) * time.Hour,
		FailClosed:      false,
		ExemptEngines:   []string{DefaultExemptEngine},
		HTTPTimeout:     DefaultHTTPTimeout,
	}
}

// LoadConfigFromEnv overlays NEWS_GUARD_* environment variables on DefaultConfig.
func LoadConfigFromEnv() Config {
	cfg := DefaultConfig()
	if v := strings.TrimSpace(os.Getenv("NEWS_GUARD_CALENDAR_URL")); v != "" {
		cfg.CalendarURL = v
	}
	if v := strings.TrimSpace(os.Getenv("NEWS_GUARD_CACHE_PATH")); v != "" {
		cfg.CachePath = v
	}
	if n, ok := envPositiveInt("NEWS_GUARD_REFRESH_MIN"); ok {
		cfg.RefreshInterval = time.Duration(n) * time.Minute
	}
	if n, ok := envPositiveInt("NEWS_GUARD_WINDOW_MIN"); ok {
		cfg.Window = time.Duration(n) * time.Minute
	}
	if n, ok := envPositiveInt("NEWS_GUARD_CACHE_MAX_AGE_H"); ok {
		cfg.CacheMaxAge = time.Duration(n) * time.Hour
	}
	if v := strings.TrimSpace(os.Getenv("NEWS_GUARD_FAIL_CLOSED")); v != "" {
		cfg.FailClosed = parseBool(v)
	}
	if v := strings.TrimSpace(os.Getenv("NEWS_GUARD_EXEMPT_ENGINES")); v != "" {
		cfg.ExemptEngines = splitCSV(v)
	}
	return cfg
}

func envPositiveInt(key string) (int, bool) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return 0, false
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func parseBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func splitCSV(v string) []string {
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return []string{DefaultExemptEngine}
	}
	return out
}
