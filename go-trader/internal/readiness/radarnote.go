package readiness

import (
	"encoding/json"
	"os"
	"strings"
	"time"
)

func normalizeRadarSymbol(symbol string) string {
	token := strings.ToUpper(strings.TrimSpace(symbol))
	switch token {
	case "XAUUSDC", "XAUUSD", "XAU":
		return "XAUUSDc"
	case "BTCUSDC", "BTCUSD", "BTC":
		return "BTCUSDc"
	default:
		return ""
	}
}

func parseRadarExpiry(value any) (time.Time, bool) {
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

func fmtString(value any) string {
	if value == nil {
		return ""
	}
	switch v := value.(type) {
	case string:
		return v
	default:
		return ""
	}
}

// ReadRadarNote is a fail-open reader for x_radar_signal.json.
func ReadRadarNote(journalDir, symbol string, now time.Time) (note string) {
	defer func() {
		if recover() != nil {
			note = ""
		}
	}()
	pair := normalizeRadarSymbol(symbol)
	if pair == "" {
		return ""
	}
	raw, err := os.ReadFile(ResolveRadarSignalPath(journalDir))
	if err != nil {
		return ""
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ""
	}
	expires, ok := parseRadarExpiry(payload["expires_at"])
	if !ok {
		return ""
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else if now.Location() == time.Local {
		now = now.UTC()
	}
	if now.After(expires) {
		return ""
	}
	pairs, _ := payload["pairs"].(map[string]any)
	state, _ := pairs[pair].(map[string]any)
	if state == nil {
		return ""
	}
	status := strings.ToLower(fmtString(state["status"]))
	if status != "caution" && status != "pause" {
		return ""
	}
	headline := strings.TrimSpace(strings.ReplaceAll(fmtString(state["headline"]), "\n", " "))
	runes := []rune(headline)
	if len(runes) > 70 {
		headline = string(runes[:70])
	}
	return "⚠ข่าวด่วน: " + headline
}
