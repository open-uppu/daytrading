package guard

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type CooldownEntry struct {
	Symbol    string `json:"symbol"`
	Strategy  string `json:"strategy"`
	Ticket    int64  `json:"ticket"`
	Reason    string `json:"reason"`
	CreatedAt string `json:"created_at"`
	ExpiresAt string `json:"expires_at"`
}

type RiskState struct {
	Version                    int                      `json:"version"`
	UpdatedAt                  string                   `json:"updated_at"`
	BotDate                    string                   `json:"bot_date"`
	DailyBaseline              float64                  `json:"daily_baseline"`
	CurrentBalance             float64                  `json:"current_balance"`
	CurrentEquity              float64                  `json:"current_equity"`
	DailyWorstLossPct          float64                  `json:"daily_worst_loss_pct"`
	DailyStrictLatched         bool                     `json:"daily_strict_latched"`
	DailyHardLocked            bool                     `json:"daily_hard_locked"`
	ActiveSession              string                   `json:"active_session"`
	SessionStartUTC            string                   `json:"session_start_utc"`
	NextSessionUTC             string                   `json:"next_session_utc"`
	SessionBaseline            float64                  `json:"session_baseline"`
	SessionNormalPct           float64                  `json:"session_normal_pct"`
	SessionStrictPct           float64                  `json:"session_strict_pct"`
	SessionBudgetPct           float64                  `json:"session_budget_pct"`
	SessionWorstLossPct        float64                  `json:"session_worst_loss_pct"`
	SessionStrictLatched       bool                     `json:"session_strict_latched"`
	SessionLatched             bool                     `json:"session_latched"`
	SessionRemainingBudgetPct  float64                  `json:"session_remaining_budget_pct"`
	CrossSymbolSameDirCapPct   float64                  `json:"cross_symbol_same_dir_cap_pct"`
	Tier                       int                      `json:"tier"`
	Tier2MinConfirmingEngines  int                      `json:"tier2_min_confirming_engines"`
	Tier2MaxPositionsPerSymbol int                      `json:"tier2_max_positions_per_symbol"`
	Tier2RiskScale             float64                  `json:"tier2_risk_scale"`
	DataStale                  bool                     `json:"data_stale"`
	DataAgeSec                 float64                  `json:"data_age_sec"`
	ShadowMode                 bool                     `json:"shadow_mode"`
	PostExitCooldowns          map[string]CooldownEntry `json:"post_exit_cooldowns"`

	// Cash-flow tracker persistence (deposit/withdrawal auto-detection).
	CashflowDate        string  `json:"cashflow_date,omitempty"`
	CashflowLastBalance float64 `json:"cashflow_last_balance,omitempty"`
	CashflowSeenTickets []int64 `json:"cashflow_seen_tickets,omitempty"`
	CashflowSeenOps     []int64 `json:"cashflow_seen_ops,omitempty"`
	CashflowLastDelta   float64 `json:"cashflow_last_delta,omitempty"`
	CashflowLastAt      string  `json:"cashflow_last_at,omitempty"`

	NewsBlackoutActive   bool     `json:"news_blackout_active"`
	NewsBlackoutEvent    string   `json:"news_blackout_event"`
	NewsBlackoutUntilUTC string   `json:"news_blackout_until_utc"`
	NewsExemptEngines    []string `json:"news_exempt_engines"`
	NewsCalendarSource   string   `json:"news_calendar_source,omitempty"`
}

const defaultNewsExemptEngine = "NewsEvent_Directional"

func defaultNewsExemptEngines() []string {
	return []string{defaultNewsExemptEngine}
}

// SessionForTime returns the 8-hour session name and UTC boundaries.
// Asia:    00:00-08:00 UTC (07:00-15:00 ICT)
// London:  08:00-16:00 UTC (15:00-23:00 ICT)
// NY_LATE: 16:00-24:00 UTC (23:00-07:00 ICT)
func SessionForTime(t time.Time) (name string, startUTC time.Time, nextUTC time.Time) {
	u := t.UTC()
	dayStart := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	hour := u.Hour()
	switch {
	case hour < 8:
		return "ASIA", dayStart, dayStart.Add(8 * time.Hour)
	case hour < 16:
		return "LONDON", dayStart.Add(8 * time.Hour), dayStart.Add(16 * time.Hour)
	default:
		return "NY_LATE", dayStart.Add(16 * time.Hour), dayStart.Add(24 * time.Hour)
	}
}

type RiskGate struct {
	mu                  sync.Mutex
	path                string
	cfg                 Config
	state               RiskState
	cf                  cashflowTracker
	holdLossForCashflow bool
}

func LoadOrInit(path string, cfg Config, now time.Time, balance float64) (*RiskGate, error) {
	rg := &RiskGate{path: path, cfg: cfg}
	today := now.UTC().Format("2006-01-02")
	sessName, sessStart, nextSess := SessionForTime(now)

	raw, err := os.ReadFile(path)
	if err == nil && len(raw) > 0 {
		var saved RiskState
		if jsonErr := json.Unmarshal(raw, &saved); jsonErr == nil && saved.BotDate == today && saved.DailyBaseline > 0 {
			if saved.PostExitCooldowns == nil {
				saved.PostExitCooldowns = map[string]CooldownEntry{}
			}
			saved.SessionNormalPct = cfg.SessionNormalPct
			saved.SessionStrictPct = cfg.SessionStrictPct
			saved.SessionBudgetPct = cfg.SessionNormalPct + cfg.SessionStrictPct
			saved.Tier2MinConfirmingEngines = 2
			saved.Tier2MaxPositionsPerSymbol = 1
			saved.Tier2RiskScale = cfg.Tier2RiskScale
			saved.ShadowMode = cfg.ShadowMode
			if len(saved.NewsExemptEngines) == 0 {
				saved.NewsExemptEngines = defaultNewsExemptEngines()
			}
			rg.state = saved
			rg.rolloverIfNeededLocked(now, balance)
			return rg, nil
		}
	}

	budget := cfg.SessionNormalPct + cfg.SessionStrictPct
	rg.state = RiskState{
		Version:                    1,
		UpdatedAt:                  now.UTC().Format(time.RFC3339Nano),
		BotDate:                    today,
		DailyBaseline:              balance,
		CurrentBalance:             balance,
		CurrentEquity:              balance,
		ActiveSession:              sessName,
		SessionStartUTC:            sessStart.Format(time.RFC3339),
		NextSessionUTC:             nextSess.Format(time.RFC3339),
		SessionBaseline:            balance,
		SessionNormalPct:           cfg.SessionNormalPct,
		SessionStrictPct:           cfg.SessionStrictPct,
		SessionBudgetPct:           budget,
		SessionRemainingBudgetPct:  budget,
		CrossSymbolSameDirCapPct:   rg.sameDirCap(budget),
		Tier:                       1,
		Tier2MinConfirmingEngines:  2,
		Tier2MaxPositionsPerSymbol: 1,
		Tier2RiskScale:             cfg.Tier2RiskScale,
		ShadowMode:                 cfg.ShadowMode,
		PostExitCooldowns:          map[string]CooldownEntry{},
		NewsExemptEngines:          defaultNewsExemptEngines(),
		NewsCalendarSource:         "none",
	}
	if err := rg.saveAtomicLocked(); err != nil {
		return nil, err
	}
	return rg, nil
}

func (rg *RiskGate) State() RiskState {
	rg.mu.Lock()
	defer rg.mu.Unlock()
	return rg.cloneStateLocked()
}

func (rg *RiskGate) cloneStateLocked() RiskState {
	cp := rg.state
	cp.PostExitCooldowns = make(map[string]CooldownEntry, len(rg.state.PostExitCooldowns))
	for k, v := range rg.state.PostExitCooldowns {
		cp.PostExitCooldowns[k] = v
	}
	if rg.state.NewsExemptEngines != nil {
		cp.NewsExemptEngines = append([]string(nil), rg.state.NewsExemptEngines...)
	}
	return cp
}

// SetNewsBlackout updates the in-memory news fields. The next Evaluate/SaveAtomic
// persists them into risk_state.json. This method does no network I/O.
func (rg *RiskGate) SetNewsBlackout(active bool, event, untilUTC string, exempt []string, source string) {
	rg.mu.Lock()
	defer rg.mu.Unlock()
	rg.state.NewsBlackoutActive = active
	rg.state.NewsBlackoutEvent = event
	rg.state.NewsBlackoutUntilUTC = untilUTC
	if len(exempt) == 0 {
		exempt = defaultNewsExemptEngines()
	}
	rg.state.NewsExemptEngines = append([]string(nil), exempt...)
	rg.state.NewsCalendarSource = source
}

func (rg *RiskGate) rolloverIfNeededLocked(now time.Time, balance float64) {
	today := now.UTC().Format("2006-01-02")
	sessName, sessStart, nextSess := SessionForTime(now)
	budget := rg.cfg.SessionNormalPct + rg.cfg.SessionStrictPct

	if rg.state.BotDate != today {
		rg.state.BotDate = today
		if balance > 0 {
			rg.state.DailyBaseline = balance
			rg.state.SessionBaseline = balance
		}
		rg.state.DailyWorstLossPct = 0
		rg.state.DailyStrictLatched = false
		rg.state.DailyHardLocked = false
		rg.state.ActiveSession = sessName
		rg.state.SessionStartUTC = sessStart.Format(time.RFC3339)
		rg.state.NextSessionUTC = nextSess.Format(time.RFC3339)
		rg.state.SessionWorstLossPct = 0
		rg.state.SessionStrictLatched = false
		rg.state.SessionLatched = false
		rg.state.SessionRemainingBudgetPct = budget
		rg.state.CrossSymbolSameDirCapPct = rg.sameDirCap(budget)
		rg.state.Tier = 1
		rg.state.PostExitCooldowns = map[string]CooldownEntry{}
		return
	}

	if rg.state.ActiveSession != sessName || rg.state.SessionStartUTC != sessStart.Format(time.RFC3339) {
		rg.state.ActiveSession = sessName
		rg.state.SessionStartUTC = sessStart.Format(time.RFC3339)
		rg.state.NextSessionUTC = nextSess.Format(time.RFC3339)
		if balance > 0 {
			rg.state.SessionBaseline = balance
		}
		rg.state.SessionWorstLossPct = 0
		rg.state.SessionStrictLatched = false
		rg.state.SessionLatched = false
		rg.state.SessionRemainingBudgetPct = budget
		rg.state.CrossSymbolSameDirCapPct = rg.sameDirCap(budget)
	}
}

func (rg *RiskGate) Evaluate(now time.Time, balance, equity float64, dataAgeSec float64) (RiskState, bool) {
	rg.mu.Lock()
	defer rg.mu.Unlock()

	rg.rolloverIfNeededLocked(now, balance)
	rg.pruneCooldownsLocked(now)

	rg.state.UpdatedAt = now.UTC().Format(time.RFC3339Nano)
	rg.state.CurrentBalance = balance
	rg.state.CurrentEquity = equity
	rg.state.DataAgeSec = math.Round(dataAgeSec*1000) / 1000
	rg.state.DataStale = dataAgeSec > rg.cfg.StaleSec

	if rg.state.DailyBaseline <= 0 && balance > 0 {
		rg.state.DailyBaseline = balance
	}
	if rg.state.SessionBaseline <= 0 && balance > 0 {
		rg.state.SessionBaseline = balance
	}

	worst := math.Min(balance, equity)

	// An unexplained balance drop still being confirmed may be a withdrawal;
	// do not record it as a loss until the cash-flow check resolves.
	if rg.state.DailyBaseline > 0 && worst > 0 && !rg.holdLossForCashflow {
		dailyLossPct := ((rg.state.DailyBaseline - worst) / rg.state.DailyBaseline) * 100.0
		if dailyLossPct < 0 {
			dailyLossPct = 0
		}
		if dailyLossPct > rg.state.DailyWorstLossPct {
			rg.state.DailyWorstLossPct = math.Round(dailyLossPct*10000) / 10000
		}

		sessLossPct := ((rg.state.SessionBaseline - worst) / rg.state.DailyBaseline) * 100.0
		if sessLossPct < 0 {
			sessLossPct = 0
		}
		if sessLossPct > rg.state.SessionWorstLossPct {
			rg.state.SessionWorstLossPct = math.Round(sessLossPct*10000) / 10000
		}
	}

	budget := rg.cfg.SessionNormalPct + rg.cfg.SessionStrictPct
	if rg.state.SessionWorstLossPct > rg.cfg.SessionNormalPct {
		rg.state.SessionStrictLatched = true
	}
	if rg.state.SessionWorstLossPct >= budget {
		rg.state.SessionStrictLatched = true
		rg.state.SessionLatched = true
	}

	if rg.state.DailyWorstLossPct >= rg.cfg.DailyStrictPct {
		rg.state.DailyStrictLatched = true
	}
	wasHardLocked := rg.state.DailyHardLocked
	if rg.state.DailyWorstLossPct >= rg.cfg.DailyHardCapPct {
		rg.state.DailyStrictLatched = true
		rg.state.DailyHardLocked = true
	}

	rem := budget - rg.state.SessionWorstLossPct
	if rem < 0 {
		rem = 0
	}
	dailyRem := rg.cfg.DailyHardCapPct - rg.state.DailyWorstLossPct
	if dailyRem < 0 {
		dailyRem = 0
	}
	if dailyRem < rem {
		rem = dailyRem
	}
	rg.state.SessionRemainingBudgetPct = math.Round(rem*10000) / 10000
	rg.state.CrossSymbolSameDirCapPct = rg.sameDirCap(rg.state.SessionRemainingBudgetPct)

	switch {
	case rg.state.DailyHardLocked:
		rg.state.Tier = 3
	case rg.state.DailyStrictLatched || rg.state.SessionStrictLatched:
		rg.state.Tier = 2
	default:
		rg.state.Tier = 1
	}

	_ = rg.saveAtomicLocked()
	shouldCloseAll := rg.state.DailyHardLocked && !wasHardLocked
	return rg.cloneStateLocked(), shouldCloseAll
}

func (rg *RiskGate) RecordPostExitCooldown(symbol, strategy string, ticket int64, reason string, now time.Time, dur time.Duration) error {
	rg.mu.Lock()
	defer rg.mu.Unlock()
	if dur <= 0 {
		dur = time.Duration(rg.cfg.PostExitCooldownSec) * time.Second
	}
	sym := CanonicalSymbol(symbol)
	strat := strings.ToUpper(strings.TrimSpace(strategy))
	if strat == "" {
		strat = "ANY"
	}
	key := sym + "|" + strat
	if rg.state.PostExitCooldowns == nil {
		rg.state.PostExitCooldowns = map[string]CooldownEntry{}
	}
	rg.state.PostExitCooldowns[key] = CooldownEntry{
		Symbol:    sym,
		Strategy:  strat,
		Ticket:    ticket,
		Reason:    reason,
		CreatedAt: now.UTC().Format(time.RFC3339),
		ExpiresAt: now.UTC().Add(dur).Format(time.RFC3339),
	}
	rg.state.UpdatedAt = now.UTC().Format(time.RFC3339Nano)
	return rg.saveAtomicLocked()
}

func (rg *RiskGate) pruneCooldownsLocked(now time.Time) {
	for k, v := range rg.state.PostExitCooldowns {
		exp, err := time.Parse(time.RFC3339, v.ExpiresAt)
		if err != nil || !now.UTC().Before(exp) {
			delete(rg.state.PostExitCooldowns, k)
		}
	}
}

func (rg *RiskGate) CheckEntry(
	symbol, strategy, side string,
	openPositions []Position,
	confirmingEngines int,
	proposedRiskPct float64,
	now time.Time,
) (allowed bool, reason string, riskScale float64) {
	rg.mu.Lock()
	defer rg.mu.Unlock()

	rg.pruneCooldownsLocked(now)
	st := rg.state

	if st.DataStale {
		return false, fmt.Sprintf("DATA_STALE (age=%.2fs > %.2fs)", st.DataAgeSec, rg.cfg.StaleSec), 0
	}
	if st.Tier >= 3 || st.DailyHardLocked {
		return false, fmt.Sprintf("TIER3_DAILY_HARD_LOCK (daily_loss=%.2f%%)", st.DailyWorstLossPct), 0
	}
	if st.SessionLatched {
		return false, fmt.Sprintf("SESSION_LATCHED (%s loss=%.2f%% >= %.1f%%)", st.ActiveSession, st.SessionWorstLossPct, st.SessionBudgetPct), 0
	}

	sym := CanonicalSymbol(symbol)
	strat := strings.ToUpper(strings.TrimSpace(strategy))
	for _, key := range []string{sym + "|" + strat, sym + "|ANY"} {
		if cd, ok := st.PostExitCooldowns[key]; ok {
			exp, err := time.Parse(time.RFC3339, cd.ExpiresAt)
			if err == nil && now.UTC().Before(exp) {
				return false, fmt.Sprintf("POST_EXIT_COOLDOWN (%s until %s)", key, cd.ExpiresAt), 0
			}
		}
	}

	riskScale = 1.0
	if st.Tier == 2 {
		if confirmingEngines < st.Tier2MinConfirmingEngines {
			return false, fmt.Sprintf("TIER2_NEEDS_%d_ENGINES (got %d)", st.Tier2MinConfirmingEngines, confirmingEngines), 0
		}
		symOpen := 0
		for _, p := range openPositions {
			if CanonicalSymbol(p.Symbol) == sym {
				symOpen++
			}
		}
		if symOpen >= st.Tier2MaxPositionsPerSymbol {
			return false, fmt.Sprintf("TIER2_NO_STACKING (%s already has %d open)", sym, symOpen), 0
		}
		riskScale = st.Tier2RiskScale
	}

	sideUp := strings.ToUpper(strings.TrimSpace(side))
	sameDirOpenRisk := 0.0
	for _, p := range openPositions {
		if strings.ToUpper(p.Type) == sideUp {
			sameDirOpenRisk += rg.cfg.RiskPerTradePct
		}
	}
	effProposed := proposedRiskPct * riskScale
	if effProposed <= 0 {
		effProposed = rg.cfg.RiskPerTradePct * riskScale
	}
	if sameDirOpenRisk+effProposed > st.CrossSymbolSameDirCapPct+1e-9 {
		return false, fmt.Sprintf(
			"CROSS_SYMBOL_SAME_DIR_CAP (open=%.1f%% + new=%.1f%% > cap=%.2f%%)",
			sameDirOpenRisk, effProposed, st.CrossSymbolSameDirCapPct,
		), 0
	}

	return true, "ALLOWED", riskScale
}

func (rg *RiskGate) SaveAtomic() error {
	rg.mu.Lock()
	defer rg.mu.Unlock()
	return rg.saveAtomicLocked()
}

func (rg *RiskGate) saveAtomicLocked() error {
	if rg.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(rg.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(rg.state, "", "  ")
	if err != nil {
		return err
	}
	tmp := rg.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, rg.path)
}

// sameDirCap returns the GB-145 fixed open-SL same-direction cap when configured
// (CROSS_SYMBOL_SAME_DIR_CAP_PCT); otherwise the legacy session-remaining budget.
func (rg *RiskGate) sameDirCap(legacy float64) float64 {
	if rg.cfg.CrossSymbolSameDirCapPct > 0 {
		return rg.cfg.CrossSymbolSameDirCapPct
	}
	return legacy
}
