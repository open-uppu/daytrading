package readiness

import (
	"fmt"
	"strings"
	"time"
)

var bangkok = time.FixedZone("Asia/Bangkok", 7*3600)

var readinessLabels = map[string]string{
	"mtf_cross":     "โมเมนตัม",
	"macro_trend":   "เทรนด์",
	"rsi_confirm":   "RSI",
	"news":          "ข่าว",
	"sr_obstacle":   "แนวรับ/ต้าน",
	"chase":         "ไล่ราคา",
	"market_closed": "ตลาดปิด",
	"entry_quality": "คุณภาพเข้า",
	"spread":        "สเปรด",
	"ml":            "ML",
}

// ShortSymbol shortens broker symbols for the log line.
func ShortSymbol(symbol string) string {
	raw := symbol
	upper := strings.ToUpper(strings.TrimSpace(symbol))
	var short string
	switch {
	case strings.HasSuffix(upper, "USDC"):
		short = upper[:len(upper)-4]
	case strings.HasSuffix(upper, "USD"):
		short = upper[:len(upper)-3]
	case strings.HasSuffix(upper, "C") && strings.Contains(upper, "USD"):
		short = upper[:len(upper)-1]
	default:
		return raw
	}
	if short == "" {
		return raw
	}
	return short
}

func readinessLabel(token string) string {
	if label, ok := readinessLabels[token]; ok {
		return label
	}
	if len(token) > 24 {
		return token[:24]
	}
	return token
}

func readinessSummary(pct *int, missing []string) string {
	labels := make([]string, 0, len(missing))
	for _, item := range missing {
		labels = append(labels, readinessLabel(item))
	}
	if pct == nil {
		token := "n/a"
		if len(labels) > 0 {
			token = labels[0]
		}
		return "ยังประเมินไม่ได้: " + token
	}
	if len(labels) == 0 {
		return "ครบทุกเงื่อนไข พร้อมเข้า!"
	}
	if len(labels) == 1 {
		return "ขาดแค่ " + labels[0]
	}
	return "ขาด " + strings.Join(labels, ", ")
}

// FormatLogLine builds the single-line Thai ENTRY-READINESS stdout record.
func FormatLogLine(symbol, bias string, pct *int, passedCount, totalCount int, passed, missing []string, decision string, now time.Time, radarNote, patternTag string) (line string) {
	defer func() {
		if recover() != nil {
			line = fmt.Sprintf("[ENTRY-READINESS] %s | %s | n/a | %s", symbol, bias, decision)
		}
	}()
	if now.IsZero() {
		now = time.Now().In(bangkok)
	} else {
		now = now.In(bangkok)
	}
	stamp := now.Format("15:04")
	short := ShortSymbol(symbol)
	readinessTxt := "n/a"
	if pct != nil {
		readinessTxt = fmt.Sprintf("%d%% (%d/%d)", *pct, passedCount, totalCount)
	}
	badges := make([]string, 0, len(passed)+len(missing))
	for _, item := range passed {
		badges = append(badges, "✓"+readinessLabel(item))
	}
	for _, item := range missing {
		badges = append(badges, "✗"+readinessLabel(item))
	}
	badgeTxt := "-"
	if len(badges) > 0 {
		badgeTxt = strings.Join(badges, " ")
	}
	summary := readinessSummary(pct, missing)
	line = fmt.Sprintf("[ENTRY-READINESS] %s %s %s %s | %s | %s | %s", stamp, short, bias, readinessTxt, badgeTxt, decision, summary)
	if radarNote != "" {
		line += " | " + radarNote
	}
	if patternTag != "" {
		line += " | " + patternTag
	}
	line = strings.ReplaceAll(line, "\n", " ")
	line = strings.ReplaceAll(line, "\r", " ")
	return line
}
