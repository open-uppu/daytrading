package strategies

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ReadNewsSpike is a fail-open reader for x_radar_signal.json.
// Missing, expired, or invalid files never pause trading.
func ReadNewsSpike(journalDir, symbol string, now time.Time) (active bool, cooldownBars int) {
	defer func() {
		if recover() != nil {
			active = false
			cooldownBars = 0
		}
	}()
	if journalDir == "" {
		return false, 0
	}
	raw, err := os.ReadFile(filepath.Join(journalDir, "x_radar_signal.json"))
	if err != nil {
		return false, 0
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return false, 0
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	expires, ok := parseExpiry(payload["expires_at"])
	pair := pairState(payload, symbol)
	spike := isNewsSpike(pair)
	if !ok {
		if spike {
			return true, 0
		}
		return false, 0
	}
	if now.After(expires) {
		if spike {
			age := now.Sub(expires)
			bars := int(age/(15*time.Minute)) + 1
			if bars < 1 {
				bars = 1
			}
			if bars > 16 {
				bars = 16
			}
			return false, bars
		}
		return false, 0
	}
	if spike {
		return true, 0
	}
	return false, 0
}

func pairState(payload map[string]any, symbol string) map[string]any {
	pairs, _ := payload["pairs"].(map[string]any)
	if pairs == nil {
		return nil
	}
	key := normalizeSymbol(symbol)
	if state, _ := pairs[key].(map[string]any); state != nil {
		return state
	}
	if state, _ := pairs[symbol].(map[string]any); state != nil {
		return state
	}
	return nil
}

func isNewsSpike(state map[string]any) bool {
	if state == nil {
		return false
	}
	status := strings.ToLower(strings.TrimSpace(fmtString(state["status"])))
	severity := strings.ToLower(strings.TrimSpace(fmtString(state["severity"])))
	if status == "pause" || severity == "high" {
		return true
	}
	if truthy(state["news_spike"]) || truthy(state["high_impact"]) {
		return true
	}
	alert := strings.ToLower(strings.TrimSpace(fmtString(state["alert"])))
	return alert == "high" || alert == "high-impact" || alert == "high_impact"
}

func truthy(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		s := strings.ToLower(strings.TrimSpace(t))
		return s == "1" || s == "true" || s == "yes"
	case float64:
		return t != 0
	default:
		return false
	}
}

func fmtString(v any) string {
	s, _ := v.(string)
	return s
}

func parseExpiry(value any) (time.Time, bool) {
	text := strings.TrimSpace(fmtString(value))
	if text == "" {
		return time.Time{}, false
	}
	if strings.HasSuffix(text, "Z") {
		text = strings.TrimSuffix(text, "Z") + "+00:00"
	}
	parsed, err := time.Parse(time.RFC3339, text)
	if err != nil {
		parsed, err = time.Parse("2006-01-02T15:04:05", strings.TrimSuffix(text, "+00:00"))
		if err != nil {
			return time.Time{}, false
		}
		parsed = parsed.UTC()
	}
	return parsed, true
}
