package guard

import (
	"os"
	"strconv"
	"strings"
	"time"
)

type Position struct {
	Ticket       int64   `json:"ticket"`
	Symbol       string  `json:"symbol"`
	Type         string  `json:"type"`
	Lots         float64 `json:"lots"`
	OpenPrice    float64 `json:"open_price"`
	CurrentPrice float64 `json:"current_price"`
	SL           float64 `json:"sl"`
	TP           float64 `json:"tp"`
	Profit       float64 `json:"profit"`
	Magic        int64   `json:"magic"`
	Comment      string  `json:"comment"`
	OpenTime     string  `json:"open_time,omitempty"`
	Bid          float64 `json:"bid,omitempty"`
	Ask          float64 `json:"ask,omitempty"`
}

// ClosedOrder is one OUT deal reported by the EA (full closes and PARTIAL_CLOSE deals).
type ClosedOrder struct {
	Ticket     int64   `json:"ticket"`
	Symbol     string  `json:"symbol"`
	Lots       float64 `json:"lots"`
	PnLUSD     float64 `json:"pnl_usd"`
	Swap       float64 `json:"swap,omitempty"`
	Commission float64 `json:"commission,omitempty"`
	Fee        float64 `json:"fee,omitempty"`
	Magic      int64   `json:"magic"`
}

// BalanceOp is an optional explicit deposit/withdrawal record (future EA enhancement).
type BalanceOp struct {
	Ticket int64   `json:"ticket"`
	Amount float64 `json:"amount"`
	Time   string  `json:"time,omitempty"`
}

type AccountPayload struct {
	AccountNumber int64         `json:"account_number"`
	Server        string        `json:"server"`
	Balance       float64       `json:"balance"`
	Equity        float64       `json:"equity"`
	Bid           float64       `json:"bid"`
	Ask           float64       `json:"ask"`
	Symbol        string        `json:"symbol"`
	Connected     bool          `json:"connected"`
	LastSync      string        `json:"last_sync"`
	OpenPositions []Position    `json:"open_positions"`
	ClosedOrders  []ClosedOrder `json:"closed_orders"`
	BalanceOps    []BalanceOp   `json:"balance_ops,omitempty"`
}

type Snapshot struct {
	Seq            uint64
	FetchedAt      time.Time
	BridgeLastSync time.Time
	DataAgeSec     float64
	Account        AccountPayload
}

type LadderConfig struct {
	Step1MFEPct   float64
	Step1FloorPct float64
	Step2MFEPct   float64
	Step2FloorPct float64
	Step3MFEPct   float64
	Step3FloorPct float64
	Step4MFEPct   float64
	Step4Ratio    float64
}

type TimeDecayConfig struct {
	M15TightenMin   int
	M15ExitMin      int
	M15MinMFEPct    float64
	M30H1TightenMin int
	M30H1ExitMin    int
	M30H1MinMFEPct  float64
	MaxExitLossPct  float64
}

type Config struct {
	BridgeURL        string
	JournalDir       string
	SeedDir          string
	PollInterval     time.Duration
	StaleSec         float64
	ShadowMode       bool
	SessionNormalPct float64
	SessionStrictPct float64
	DailyStrictPct   float64
	DailyHardCapPct  float64
	Tier2RiskScale   float64
	RiskPerTradePct  float64
	// GB-145: fixed open-SL same-direction cap; 0 = legacy (follow session remaining budget).
	CrossSymbolSameDirCapPct float64
	PostExitCooldownSec      int
	AntiChaseMaxExtATR       float64
	AntiChaseSymbols         []string
	Ladder                   LadderConfig
	TimeDecay                TimeDecayConfig
	PartialTP                PartialTPConfig
	PeakGiveback             PeakGivebackConfig
	PortfolioPeak            PortfolioPeakConfig
}

func DefaultConfig() Config {
	return Config{
		BridgeURL:           "http://bridge:8000",
		JournalDir:          "/app/journal",
		SeedDir:             "/app/data/mtf_seed",
		PollInterval:        150 * time.Millisecond,
		StaleSec:            2.0,
		ShadowMode:          true,
		SessionNormalPct:    7.0,
		SessionStrictPct:    3.0,
		DailyStrictPct:      10.0,
		DailyHardCapPct:     15.0,
		Tier2RiskScale:      1.0,
		RiskPerTradePct:     5.0,
		PostExitCooldownSec: 300,
		AntiChaseMaxExtATR:  1.75,
		AntiChaseSymbols:    []string{"XAUUSD", "BTCUSD"},
		Ladder: LadderConfig{
			Step1MFEPct:   3.5,
			Step1FloorPct: -1.5,
			Step2MFEPct:   5.0,
			Step2FloorPct: 1.5,
			Step3MFEPct:   8.0,
			Step3FloorPct: 5.0,
			Step4MFEPct:   10.0,
			Step4Ratio:    0.70,
		},
		TimeDecay: TimeDecayConfig{
			M15TightenMin:   180,
			M15ExitMin:      240,
			M15MinMFEPct:    1.5,
			M30H1TightenMin: 120,
			M30H1ExitMin:    240,
			M30H1MinMFEPct:  1.5,
			MaxExitLossPct:  -2.5,
		},
		PartialTP:     DefaultPartialTPConfig(),
		PeakGiveback:  DefaultPeakGivebackConfig(),
		PortfolioPeak: DefaultPortfolioPeakConfig(),
	}
}

func LoadConfigFromEnv() Config {
	cfg := DefaultConfig()
	if v := os.Getenv("MT5_BRIDGE_URL"); v != "" {
		cfg.BridgeURL = v
	}
	if v := os.Getenv("GUARD_JOURNAL_DIR"); v != "" {
		cfg.JournalDir = v
	}
	if v := os.Getenv("MTF_SEED_DIR"); v != "" {
		cfg.SeedDir = v
	}
	if v, ok := envFloat("GUARD_POLL_MS"); ok && v >= 100 {
		cfg.PollInterval = time.Duration(v) * time.Millisecond
	}
	if v, ok := envFloat("GUARD_STALE_SEC"); ok && v > 0 {
		cfg.StaleSec = v
	}
	if v, ok := envBool("GUARD_SHADOW_MODE"); ok {
		cfg.ShadowMode = v
	}
	if v, ok := envFloat("SESSION_NORMAL_PCT"); ok && v > 0 {
		cfg.SessionNormalPct = v
	}
	if v, ok := envFloat("SESSION_STRICT_PCT"); ok && v >= 0 {
		cfg.SessionStrictPct = v
	}
	if v, ok := envFloat("DAILY_STRICT_PCT"); ok && v > 0 {
		cfg.DailyStrictPct = v
	}
	if v, ok := envFloat("DAILY_HARD_CAP_PCT"); ok && v > 0 {
		cfg.DailyHardCapPct = v
	}
	if v, ok := envFloat("TIER2_RISK_SCALE"); ok && v > 0 {
		cfg.Tier2RiskScale = v
	}
	if v, ok := envFloat("MAX_RISK_PER_TRADE_PCT"); ok && v > 0 {
		if v <= 1.0 {
			cfg.RiskPerTradePct = v * 100.0
		} else {
			cfg.RiskPerTradePct = v
		}
	}
	if v, ok := envFloat("CROSS_SYMBOL_SAME_DIR_CAP_PCT"); ok && v > 0 {
		cfg.CrossSymbolSameDirCapPct = v
	}
	if v, ok := envFloat("GUARD_POST_EXIT_COOLDOWN_SEC"); ok && v > 0 {
		cfg.PostExitCooldownSec = int(v)
	}
	if v, ok := envFloat("GUARD_ANTI_CHASE_MAX_EXT_ATR"); ok && v >= 0 {
		cfg.AntiChaseMaxExtATR = v
	}
	if raw := strings.TrimSpace(os.Getenv("GUARD_ANTI_CHASE_SYMBOLS")); raw != "" {
		var syms []string
		for _, s := range strings.Split(raw, ",") {
			if c := CanonicalSymbol(s); c != "" {
				syms = append(syms, c)
			}
		}
		if len(syms) > 0 {
			cfg.AntiChaseSymbols = syms
		}
	}
	if v, ok := envFloat("GUARD_TIME_DECAY_TIGHTEN_MIN"); ok && v > 0 {
		cfg.TimeDecay.M15TightenMin = int(v)
	}
	if v, ok := envFloat("GUARD_TIME_DECAY_EXIT_MIN"); ok && v > 0 {
		cfg.TimeDecay.M15ExitMin = int(v)
	}
	if v, ok := envBool("GUARD_PARTIAL_TP_ENABLED"); ok {
		cfg.PartialTP.Enabled = v
	}
	if v, ok := envFloat("GUARD_PARTIAL_TP1_PCT"); ok && v > 0 {
		cfg.PartialTP.TP1Pct = v
	}
	if v, ok := envFloat("GUARD_PARTIAL_TP2_PCT"); ok && v > 0 {
		cfg.PartialTP.TP2Pct = v
	}
	if v := strings.TrimSpace(os.Getenv("PARTIAL_TP_MODE")); v != "" {
		cfg.PartialTP.Mode = normalizePartialTPMode(v)
	} else if v := strings.TrimSpace(os.Getenv("GUARD_PARTIAL_TP_MODE")); v != "" {
		cfg.PartialTP.Mode = normalizePartialTPMode(v)
	}
	if v, ok := envFloat("PARTIAL_TP1_R"); ok && v > 0 {
		cfg.PartialTP.TP1R = v
	} else if v, ok := envFloat("GUARD_PARTIAL_TP1_R"); ok && v > 0 {
		cfg.PartialTP.TP1R = v
	}
	if v, ok := envFloat("PARTIAL_TP2_R"); ok && v > 0 {
		cfg.PartialTP.TP2R = v
	} else if v, ok := envFloat("GUARD_PARTIAL_TP2_R"); ok && v > 0 {
		cfg.PartialTP.TP2R = v
	}
	if v, ok := envBool("PEAK_GIVEBACK_ENABLED"); ok {
		cfg.PeakGiveback.Enabled = v
	} else if v, ok := envBool("GUARD_PEAK_GIVEBACK_ENABLED"); ok {
		cfg.PeakGiveback.Enabled = v
	}
	if v, ok := envFloat("PEAK_GIVEBACK_ARM_R_FRAC"); ok && v > 0 {
		cfg.PeakGiveback.ArmRFrac = v
	}
	if v, ok := envFloat("PEAK_GIVEBACK_ARM_BASELINE_PCT"); ok && v >= 0 {
		cfg.PeakGiveback.ArmBaselinePct = v
	}
	if v, ok := envFloat("PEAK_GIVEBACK_FLOOR_USD"); ok && v > 0 {
		cfg.PeakGiveback.FloorUSD = v
	}
	if v, ok := envFloat("PEAK_GIVEBACK_FLOOR_BASELINE_PCT"); ok && v > 0 {
		cfg.PeakGiveback.FloorBaselinePct = v
	}
	if v, ok := envFloat("PEAK_GIVEBACK_RUNNER_LOCK_RATIO"); ok && v > 0 && v < 1 {
		cfg.PeakGiveback.RunnerLockRatio = v
	}
	if v, ok := envFloat("PEAK_GIVEBACK_DEBOUNCE_POLLS"); ok && v >= 1 {
		cfg.PeakGiveback.DebouncePolls = int(v)
	}
	if v, ok := envFloat("PORTFOLIO_PEAK_ARM_PCT"); ok && v > 0 {
		cfg.PortfolioPeak.ArmPct = v
	}
	if v, ok := envFloat("PORTFOLIO_PEAK_LOCK_RATIO"); ok && v > 0 && v < 1 {
		cfg.PortfolioPeak.LockRatio = v
	}
	if v, ok := envBool("PORTFOLIO_PEAK_GIVEBACK_ENABLED"); ok {
		cfg.PortfolioPeak.Enabled = v
	}
	if v, ok := envFloat("PORTFOLIO_PEAK_DEBOUNCE_POLLS"); ok && v >= 1 {
		cfg.PortfolioPeak.DebouncePolls = int(v)
	}
	if v, ok := envFloat("PORTFOLIO_PEAK_MIN_POSITION_R"); ok && v > 0 {
		cfg.PortfolioPeak.MinPositionR = v
	}
	return cfg
}

func normalizePartialTPMode(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case PartialTPModeAccountPct, "pct", "legacy", "account-pct":
		return PartialTPModeAccountPct
	default:
		return PartialTPModeRMultiple
	}
}

// GuardContractSize returns Standard Cent contract size used for 1R USD math.
// XAUUSDc / XPT / UKOIL = 100, XAG = 5000, BTC/ETH = 1.0.
func GuardContractSize(symbol string) float64 {
	s := strings.ToUpper(strings.TrimSpace(symbol))
	switch {
	case strings.HasPrefix(s, "XAU") || strings.HasPrefix(s, "XPT") || strings.HasPrefix(s, "UKOIL"):
		return 100.0
	case strings.HasPrefix(s, "XAG"):
		return 5000.0
	case strings.HasPrefix(s, "BTC") || strings.HasPrefix(s, "ETH"):
		return 1.0
	default:
		return 1.0
	}
}

func envFloat(key string) (float64, bool) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func envBool(key string) (bool, bool) {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if raw == "" {
		return false, false
	}
	switch raw {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off":
		return false, true
	default:
		return false, false
	}
}

func CanonicalSymbol(sym string) string {
	s := strings.ToUpper(strings.TrimSpace(sym))
	for _, base := range []string{"XAUUSD", "BTCUSD", "ETHUSD", "XAGUSD", "GBPUSD", "EURUSD", "XPTUSD", "UKOIL", "XNGUSD"} {
		if strings.HasPrefix(s, base) {
			return base
		}
	}
	return s
}

func TimeframeFromMagic(magic int64, comment string) string {
	switch magic {
	case 888901:
		return "M1"
	case 888999:
		return "M5"
	case 888915:
		return "M15"
	case 888930:
		return "M30"
	case 888960:
		return "H1"
	case 889140:
		return "H4"
	case 889401, 889402:
		return "H4"
	case 889403:
		return "H1"
	case 890340:
		return "D1"
	}
	up := strings.ToUpper(comment)
	for _, tf := range []string{"D1", "H4", "H1", "M30", "M15", "M5", "M1"} {
		if strings.Contains(up, tf) {
			return tf
		}
	}
	return "M15"
}

func StrategyFromComment(comment string) string {
	c := strings.TrimSpace(comment)
	if c == "" {
		return "UNKNOWN"
	}
	if idx := strings.Index(c, "_"); idx >= 0 && idx+1 < len(c) {
		return strings.ToUpper(strings.TrimSpace(c[idx+1:]))
	}
	return strings.ToUpper(c)
}
