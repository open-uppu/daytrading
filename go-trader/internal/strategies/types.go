// Package strategies implements the GB-119 regime router and 16-strategy catalog.
// All evaluation is shadow / read-only and never places orders.
package strategies

import "time"

// Regime is one of four mutually exclusive market states.
type Regime string

const (
	RegimeNewsPause       Regime = "NEWS_OR_WIDE_SPREAD_PAUSE"
	RegimeTrending        Regime = "TRENDING"
	RegimeBreakoutSqueeze Regime = "BREAKOUT_SQUEEZE"
	RegimeSidewaysRanging Regime = "SIDEWAYS_RANGING"
)

// Direction is the strategy or consensus side.
type Direction string

const (
	DirBuy  Direction = "BUY"
	DirSell Direction = "SELL"
	DirHold Direction = "HOLD"
)

// Locked safety envelope.
const (
	MaxRiskPerTradePct   = 0.012
	HardDailyLossCapPct  = 0.03
	HardMaxDDPct         = 0.12
	SpreadCapMultiplier  = 2.5
	ConsensusThreshold   = 0.55
	ConflictConfidence   = 0.65
	DefaultXAUSpread     = 0.25
	DefaultBTCSpread     = 12.0
	SpreadFadeMultiplier = 1.2
)

// Bar is one OHLCV candle used by regime and strategy evaluation.
type Bar struct {
	Timestamp any
	Open      float64
	High      float64
	Low       float64
	Close     float64
	Volume    float64
}

// RegimeReport is the classifier output for one symbol.
type RegimeReport struct {
	Regime          Regime
	ADX             float64
	EMASlope        float64
	BBWidthRatio    float64
	SpreadRatio     float64
	NewsSpikeActive bool
	Reason          string
}

// Signal is one strategy evaluation.
type Signal struct {
	StrategyID     string
	Family         string
	Direction      Direction
	Confidence     float64
	AllowedRegimes []Regime
	DeRisked       bool
	Reason         string
}

// MarketContext is the live snapshot passed to Classify, Evaluate, and Route.
type MarketContext struct {
	Symbol           string
	Bars             []Bar
	SecondaryBars    []Bar
	Spread           float64
	NormalSpread     float64
	NewsSpikeActive  bool
	NewsCooldownBars int
	AccountEquity    float64
	DailyPnLPct      float64
	CurrentDDPct     float64
	Now              time.Time
}

// Strategy is the uniform 16-family interface.
type Strategy interface {
	ID() string
	Family() string
	AllowedRegimes() []Regime
	DeRisked() bool
	Evaluate(ctx MarketContext) Signal
}

// StrategyVote is one catalog entry after regime gating.
type StrategyVote struct {
	Signal     Signal
	Gated      bool
	GateReason string
}

// RouteResult is the conflict-free consensus plus risk envelope.
type RouteResult struct {
	Regime           RegimeReport
	Votes            []StrategyVote
	Direction        Direction
	Confidence       float64
	EffectiveRiskPct float64
	BlockReason      string
	GatedNames       []string
	ActiveFired      []Signal
}

// DefaultNormalSpread returns the locked typical spread for Cent symbols.
func DefaultNormalSpread(symbol string) float64 {
	switch normalizeSymbol(symbol) {
	case "BTCUSDc":
		return DefaultBTCSpread
	default:
		return DefaultXAUSpread
	}
}
