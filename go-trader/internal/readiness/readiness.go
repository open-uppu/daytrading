package readiness

import (
	"math"
	"strings"
)

var strategyConditions = []string{"mtf_cross", "macro_trend", "rsi_confirm"}

var earlyExitStatuses = map[string]struct{}{
	"MARKET_CLOSED":                 {},
	"INSUFFICIENT_DATA":             {},
	"COOLDOWN":                      {},
	"LOCKED":                        {},
	"NEWS_BLACKOUT_ACTIVE":          {},
	"PORTFOLIO_RISK_BUDGET_REACHED": {},
	"MONITORING_POSITION":           {},
	"LOSS_COOLDOWN_ACTIVE":          {},
}

var newsNotYetStatuses = map[string]struct{}{
	"PORTFOLIO_RISK_BUDGET_REACHED": {},
	"LOCKED":                        {},
}

var postMLStatuses = map[string]struct{}{
	"RISK_REJECTED":       {},
	"SPREAD_UNAVAILABLE":  {},
	"SPREAD_WIDE":         {},
	"NET_RR_TOO_LOW":      {},
	"BROKER_ERROR":        {},
	"ORDER_UNCONFIRMED":   {},
	"ORDER_PLACED":        {},
}

var postSpreadStatuses = map[string]struct{}{
	"BROKER_ERROR":      {},
	"ORDER_UNCONFIRMED": {},
	"ORDER_PLACED":      {},
}

// Snapshot is the last-50-bar Strategy D snapshot.
type Snapshot struct {
	Close     float64
	EMA20     float64
	EMA50     float64
	EMA200    float64
	PrevEMA20 float64
	PrevEMA50 float64
	RSI       float64
	ATR       float64
}

// Score is the strategy-condition score, optionally extended with live gates.
type Score struct {
	Bias               string
	ReadinessPct       *int
	PassedCount        int
	TotalCount         int
	PassedConditions   []string
	MissingConditions  []string
	Indicators         map[string]float64
	Closeness          map[string]float64
}

// GateConfig mirrors Python config defaults used by live gates.
type GateConfig struct {
	NewsBlackoutEnabled     bool
	EntryQualityGateEnabled bool
	SRObstacleGateEnabled   bool
	SpreadGateEnabled       bool
	MLFilterEnabled         bool
	MaxChaseATR             float64
	Timeframe               string
	StrategyType            string
}

// DefaultGateConfig matches daytrad config.py defaults.
func DefaultGateConfig(timeframe string) GateConfig {
	return GateConfig{
		NewsBlackoutEnabled:     true,
		EntryQualityGateEnabled: true,
		SRObstacleGateEnabled:   true,
		SpreadGateEnabled:       true,
		MLFilterEnabled:         true,
		MaxChaseATR:             2.0,
		Timeframe:               timeframe,
		StrategyType:            "trend",
	}
}

// ReadinessPct matches Python int(round(100 * passed / total)) with half-even rounding.
func ReadinessPct(passed, total int) *int {
	if total <= 0 {
		return nil
	}
	value := int(roundHalfEven(100.0 * float64(passed) / float64(total)))
	return &value
}

// SnapshotFromBars mirrors snapshot_from_df: indicators on the last 50 bars only.
func SnapshotFromBars(bars []Bar) *Snapshot {
	if len(bars) < 50 {
		return nil
	}
	tail := bars[len(bars)-50:]
	framed := computeAll(tail)
	ind, ok := lastIndicators(framed)
	if !ok {
		return nil
	}
	return &Snapshot{
		Close:     ind.Close,
		EMA20:     ind.EMA20,
		EMA50:     ind.EMA50,
		EMA200:    ind.EMA200,
		PrevEMA20: ind.PrevEMA20,
		PrevEMA50: ind.PrevEMA50,
		RSI:       ind.RSI,
		ATR:       ind.ATR,
	}
}

func sideFlags(snap Snapshot, side string) map[string]bool {
	if side == "BUY" {
		return map[string]bool{
			"mtf_cross":   snap.PrevEMA20 <= snap.PrevEMA50 && snap.EMA20 > snap.EMA50,
			"macro_trend": snap.Close > snap.EMA200,
			"rsi_confirm": snap.RSI >= 45.0 && snap.RSI <= 65.0,
		}
	}
	return map[string]bool{
		"mtf_cross":   snap.PrevEMA20 >= snap.PrevEMA50 && snap.EMA20 < snap.EMA50,
		"macro_trend": snap.Close < snap.EMA200,
		"rsi_confirm": snap.RSI >= 35.0 && snap.RSI <= 55.0,
	}
}

func chooseBias(snap Snapshot) string {
	buyScore, sellScore := 0, 0
	for _, passed := range sideFlags(snap, "BUY") {
		if passed {
			buyScore++
		}
	}
	for _, passed := range sideFlags(snap, "SELL") {
		if passed {
			sellScore++
		}
	}
	if buyScore > sellScore {
		return "BUY"
	}
	if sellScore > buyScore {
		return "SELL"
	}
	if snap.EMA20 > snap.EMA50 {
		return "BUY"
	}
	if snap.EMA20 < snap.EMA50 {
		return "SELL"
	}
	return "NEUTRAL"
}

// ComputeStrategyReadiness scores Strategy D conditions.
func ComputeStrategyReadiness(snap *Snapshot) Score {
	if snap == nil {
		return Score{
			Bias:              "NEUTRAL",
			PassedConditions:  []string{},
			MissingConditions: []string{},
			Indicators:        map[string]float64{},
		}
	}
	bias := chooseBias(*snap)
	side := "BUY"
	if bias == "SELL" {
		side = "SELL"
	}
	flags := sideFlags(*snap, side)
	passed := make([]string, 0, 3)
	missing := make([]string, 0, 3)
	for _, name := range strategyConditions {
		if flags[name] {
			passed = append(passed, name)
		} else {
			missing = append(missing, name)
		}
	}
	indicators := map[string]float64{
		"close":  snap.Close,
		"ema20":  snap.EMA20,
		"ema50":  snap.EMA50,
		"ema200": snap.EMA200,
		"rsi":    snap.RSI,
		"atr":    snap.ATR,
	}
	closeness := map[string]float64{}
	if snap.ATR != 0 {
		closeness["ema20_ema50_atr"] = roundN((snap.EMA20-snap.EMA50)/snap.ATR, 4)
	}
	if side == "BUY" {
		if snap.RSI >= 45 && snap.RSI <= 65 {
			closeness["rsi_band_distance"] = 0
		} else {
			closeness["rsi_band_distance"] = roundN(math.Min(math.Abs(snap.RSI-45), math.Abs(snap.RSI-65)), 4)
		}
	} else {
		if snap.RSI >= 35 && snap.RSI <= 55 {
			closeness["rsi_band_distance"] = 0
		} else {
			closeness["rsi_band_distance"] = roundN(math.Min(math.Abs(snap.RSI-35), math.Abs(snap.RSI-55)), 4)
		}
	}
	return Score{
		Bias:              bias,
		ReadinessPct:      ReadinessPct(len(passed), len(strategyConditions)),
		PassedCount:       len(passed),
		TotalCount:        len(strategyConditions),
		PassedConditions:  passed,
		MissingConditions: missing,
		Indicators:        indicators,
		Closeness:         closeness,
	}
}

func applyGateLists(scored Score, extraPassed, extraMissing []string) Score {
	passed := append(append([]string{}, scored.PassedConditions...), extraPassed...)
	missing := append(append([]string{}, scored.MissingConditions...), extraMissing...)
	scored.PassedConditions = passed
	scored.MissingConditions = missing
	scored.PassedCount = len(passed)
	scored.TotalCount = len(passed) + len(missing)
	scored.ReadinessPct = ReadinessPct(scored.PassedCount, scored.TotalCount)
	return scored
}

func looksMarketClosed(status, reason string) bool {
	blob := strings.ToLower(strings.TrimSpace(status + " " + reason))
	return strings.ToUpper(status) == "MARKET_CLOSED" ||
		strings.Contains(blob, "market_closed") ||
		strings.Contains(blob, "market closed") ||
		strings.Contains(blob, "stale") ||
		strings.Contains(blob, "feed frozen")
}

func earlyMissingToken(status, reason string) string {
	if looksMarketClosed(status, reason) {
		return "market_closed"
	}
	token := strings.ToLower(strings.TrimSpace(status))
	if token == "" {
		token = strings.ToLower(strings.TrimSpace(reason))
	}
	if token == "" {
		return "hold"
	}
	return token
}

func marketClosedReason(original string) string {
	text := strings.TrimSpace(original)
	if strings.HasPrefix(strings.ToUpper(text), "MARKET_CLOSED") {
		return text
	}
	if text != "" {
		return "MARKET_CLOSED: " + text
	}
	return "MARKET_CLOSED"
}

func roundN(value float64, digits int) float64 {
	pow := math.Pow(10, float64(digits))
	return roundHalfEven(value*pow) / pow
}

func roundHalfEven(value float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return value
	}
	sign := 1.0
	if value < 0 {
		sign = -1
		value = -value
	}
	floor := math.Floor(value)
	frac := value - floor
	switch {
	case frac > 0.5:
		floor++
	case frac < 0.5:
	default:
		if math.Mod(floor, 2) != 0 {
			floor++
		}
	}
	return sign * floor
}
