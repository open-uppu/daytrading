package guard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func cfSnap(bal float64, closed []ClosedOrder, connected bool, age float64) Snapshot {
	return Snapshot{
		DataAgeSec: age,
		Account: AccountPayload{
			Balance:      bal,
			Equity:       bal,
			Connected:    connected,
			ClosedOrders: closed,
		},
	}
}

type cfEnv struct {
	rg   *RiskGate
	dir  string
	path string
	t0   time.Time
}

func newCFEnv(t *testing.T, balance float64, closed []ClosedOrder) *cfEnv {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "risk_state.json")
	cfg := DefaultConfig()
	cfg.ShadowMode = false
	t0 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	rg, err := LoadOrInit(path, cfg, t0, balance)
	if err != nil {
		t.Fatalf("LoadOrInit: %v", err)
	}
	rg.ObserveCashflow(t0, cfSnap(balance, closed, true, 0.2))
	rg.Evaluate(t0, balance, balance, 0.2)
	return &cfEnv{rg: rg, dir: dir, path: path, t0: t0}
}

// step feeds one 500ms poll: cash-flow check first, then loss evaluation.
func (e *cfEnv) step(tick int, bal float64, closed []ClosedOrder) RiskState {
	now := e.t0.Add(time.Duration(tick) * 500 * time.Millisecond)
	s := cfSnap(bal, closed, true, 0.2)
	s.Account.Equity = bal
	e.rg.ObserveCashflow(now, s)
	st, _ := e.rg.Evaluate(now, bal, bal, 0.2)
	return st
}

func (e *cfEnv) fileBaseline(t *testing.T) (string, float64) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(e.dir, "daily_baseline.json"))
	if err != nil {
		t.Fatalf("daily_baseline.json: %v", err)
	}
	var m struct {
		Date    string  `json:"date"`
		Balance float64 `json:"balance"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("decode daily_baseline.json: %v", err)
	}
	return m.Date, m.Balance
}

func cfApprox(a, b float64) bool { return a-b < 0.011 && b-a < 0.011 }

func TestCashflowDepositRaisesBaselines(t *testing.T) {
	e := newCFEnv(t, 1154.71, nil)
	var st RiskState
	for i := 1; i <= 5; i++ {
		st = e.step(i, 3784.71, nil)
	}
	if !cfApprox(st.DailyBaseline, 3784.71) || !cfApprox(st.SessionBaseline, 3784.71) {
		t.Fatalf("deposit +2630: baselines daily=%.2f session=%.2f want 3784.71", st.DailyBaseline, st.SessionBaseline)
	}
	if st.DailyWorstLossPct != 0 || st.DailyHardLocked {
		t.Fatalf("deposit must not create loss: worst=%.4f locked=%v", st.DailyWorstLossPct, st.DailyHardLocked)
	}
	d, b := e.fileBaseline(t)
	if d != "2026-12-22" || !cfApprox(b, 3784.71) {
		t.Fatalf("daily_baseline.json = %s %.2f, want 2026-12-22 3784.71", d, b)
	}
}

func TestCashflowWithdrawalIsNotALoss(t *testing.T) {
	e := newCFEnv(t, 3784.71, nil)
	var st RiskState
	for i := 1; i <= 6; i++ {
		st = e.step(i, 3584.71, nil)
		if st.DailyWorstLossPct != 0 {
			t.Fatalf("tick %d: withdrawal counted as loss %.4f%%", i, st.DailyWorstLossPct)
		}
	}
	if !cfApprox(st.DailyBaseline, 3584.71) || !cfApprox(st.SessionBaseline, 3584.71) {
		t.Fatalf("withdrawal -200: baselines daily=%.2f session=%.2f want 3584.71", st.DailyBaseline, st.SessionBaseline)
	}
	if st.SessionStrictLatched || st.SessionLatched || st.DailyStrictLatched || st.DailyHardLocked || st.Tier != 1 {
		t.Fatalf("withdrawal latched a loss gate: %+v", st)
	}
	if _, b := e.fileBaseline(t); !cfApprox(b, 3584.71) {
		t.Fatalf("daily_baseline.json=%.2f want 3584.71", b)
	}
}

func TestCashflowLargeWithdrawalNeverTripsHardLock(t *testing.T) {
	e := newCFEnv(t, 3784.71, nil)
	for i := 1; i <= 6; i++ {
		st := e.step(i, 1500.00, nil)
		if st.DailyHardLocked || st.DailyWorstLossPct != 0 {
			t.Fatalf("tick %d: -60%% withdrawal tripped lock worst=%.2f locked=%v", i, st.DailyWorstLossPct, st.DailyHardLocked)
		}
	}
	st := e.rg.State()
	if !cfApprox(st.DailyBaseline, 1500) {
		t.Fatalf("baseline=%.2f want 1500", st.DailyBaseline)
	}
}

func TestCashflowNormalWinningCloseNoChange(t *testing.T) {
	e := newCFEnv(t, 1000, nil)
	closed := []ClosedOrder{{Ticket: 101, PnLUSD: 50}}
	for i := 1; i <= 6; i++ {
		st := e.step(i, 1050, closed)
		if !cfApprox(st.DailyBaseline, 1000) || !cfApprox(st.SessionBaseline, 1000) {
			t.Fatalf("winning close changed baseline daily=%.2f session=%.2f", st.DailyBaseline, st.SessionBaseline)
		}
	}
}

func TestCashflowNormalLosingCloseRecordsLoss(t *testing.T) {
	e := newCFEnv(t, 1000, nil)
	closed := []ClosedOrder{{Ticket: 102, PnLUSD: -40}}
	var st RiskState
	for i := 1; i <= 6; i++ {
		st = e.step(i, 960, closed)
	}
	if !cfApprox(st.DailyBaseline, 1000) || !cfApprox(st.SessionBaseline, 1000) {
		t.Fatalf("losing close changed baseline daily=%.2f session=%.2f", st.DailyBaseline, st.SessionBaseline)
	}
	if !cfApprox(st.DailyWorstLossPct, 4.0) {
		t.Fatalf("losing close worst=%.4f want 4.0", st.DailyWorstLossPct)
	}
}

func TestCashflowPartialCloseNoChange(t *testing.T) {
	e := newCFEnv(t, 3784.71, []ClosedOrder{{Ticket: 4316179132, PnLUSD: -5.2}})
	closed := []ClosedOrder{{Ticket: 4318168509, PnLUSD: 13.2}, {Ticket: 4316179132, PnLUSD: -5.2}}
	for i := 1; i <= 6; i++ {
		st := e.step(i, 3797.91, closed)
		if !cfApprox(st.DailyBaseline, 3784.71) || !cfApprox(st.SessionBaseline, 3784.71) {
			t.Fatalf("partial close changed baseline daily=%.2f session=%.2f", st.DailyBaseline, st.SessionBaseline)
		}
	}
}

func TestCashflowDelayedClosedOrdersNotMisclassified(t *testing.T) {
	e := newCFEnv(t, 1000, nil)
	// tick 1: balance already reflects the -40 close, closed_orders lags one tick
	st := e.step(1, 960, nil)
	if st.DailyWorstLossPct != 0 {
		t.Fatalf("pending drop recorded as loss early: %.4f", st.DailyWorstLossPct)
	}
	closed := []ClosedOrder{{Ticket: 103, PnLUSD: -40}}
	for i := 2; i <= 8; i++ {
		st = e.step(i, 960, closed)
	}
	if !cfApprox(st.DailyBaseline, 1000) {
		t.Fatalf("delayed closed order misread as withdrawal: baseline=%.2f", st.DailyBaseline)
	}
	if !cfApprox(st.DailyWorstLossPct, 4.0) {
		t.Fatalf("loss after lag worst=%.4f want 4.0", st.DailyWorstLossPct)
	}
}

func TestCashflowDelayedBalanceAfterClosedOrder(t *testing.T) {
	e := newCFEnv(t, 1000, nil)
	// closed_orders shows +50 before balance updates
	st := e.step(1, 1000, []ClosedOrder{{Ticket: 104, PnLUSD: 50}})
	_ = st
	for i := 2; i <= 8; i++ {
		st = e.step(i, 1050, []ClosedOrder{{Ticket: 104, PnLUSD: 50}})
	}
	if !cfApprox(st.DailyBaseline, 1000) {
		t.Fatalf("closed order before balance misread as cashflow: baseline=%.2f", st.DailyBaseline)
	}
}

func TestCashflowBridgeBootDummyIgnored(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "risk_state.json")
	cfg := DefaultConfig()
	t0 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	rg, err := LoadOrInit(path, cfg, t0, 3784.71)
	if err != nil {
		t.Fatal(err)
	}
	// bridge boot placeholder: balance 10000, connected=false, stale
	rg.ObserveCashflow(t0, cfSnap(10000, nil, false, 999))
	st, _ := rg.Evaluate(t0, 3784.71, 3784.71, 0.2)
	// first real snapshot seeds tracker
	rg.ObserveCashflow(t0.Add(time.Second), cfSnap(3784.71, nil, true, 0.2))
	for i := 1; i <= 6; i++ {
		now := t0.Add(time.Second + time.Duration(i)*500*time.Millisecond)
		rg.ObserveCashflow(now, cfSnap(10000, nil, false, 999)) // dummy again
		rg.ObserveCashflow(now, cfSnap(3784.71, nil, true, 0.2))
		st, _ = rg.Evaluate(now, 3784.71, 3784.71, 0.2)
	}
	if !cfApprox(st.DailyBaseline, 3784.71) || !cfApprox(st.SessionBaseline, 3784.71) {
		t.Fatalf("boot dummy corrupted baseline daily=%.2f session=%.2f", st.DailyBaseline, st.SessionBaseline)
	}
	if _, err := os.Stat(filepath.Join(dir, "daily_baseline.json")); err == nil {
		t.Fatalf("no cashflow happened, daily_baseline.json should not be written")
	}
}

func TestCashflowDepositWhileGuardDownDetectedOnRestart(t *testing.T) {
	e := newCFEnv(t, 1154.71, nil)
	e.step(1, 1154.71, nil)
	cfg := DefaultConfig()
	rg2, err := LoadOrInit(e.path, cfg, e.t0.Add(time.Minute), 3784.71)
	if err != nil {
		t.Fatal(err)
	}
	var st RiskState
	for i := 0; i < 6; i++ {
		now := e.t0.Add(time.Minute + time.Duration(i)*500*time.Millisecond)
		rg2.ObserveCashflow(now, cfSnap(3784.71, nil, true, 0.2))
		st, _ = rg2.Evaluate(now, 3784.71, 3784.71, 0.2)
	}
	if !cfApprox(st.DailyBaseline, 3784.71) {
		t.Fatalf("restart after deposit: daily baseline=%.2f want 3784.71", st.DailyBaseline)
	}
}

func TestCashflowExplicitBalanceOps(t *testing.T) {
	e := newCFEnv(t, 1000, nil)
	now := e.t0.Add(500 * time.Millisecond)
	s := cfSnap(1200, nil, true, 0.2)
	s.Account.BalanceOps = []BalanceOp{{Ticket: 9, Amount: 200}}
	e.rg.ObserveCashflow(now, s)
	st, _ := e.rg.Evaluate(now, 1200, 1200, 0.2)
	if !cfApprox(st.DailyBaseline, 1200) {
		t.Fatalf("explicit balance_ops: baseline=%.2f want 1200", st.DailyBaseline)
	}
}
