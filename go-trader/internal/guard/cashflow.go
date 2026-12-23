package guard

import (
	"encoding/json"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Cash-flow (deposit / withdrawal) detection.
//
// The MT5 bridge reports balance plus closed_orders (OUT deals, including
// PARTIAL_CLOSE deals). A balance change that is not explained by newly closed
// deals is external money moving in or out. Confirmed cash flow shifts
// daily_baseline and session_baseline by the same amount BEFORE loss
// percentages are evaluated, so a withdrawal is never counted as a trading
// loss and Partial TP +5%/+8% thresholds follow the real account size.

const (
	cashflowMinAbs        = 5.0  // USC
	cashflowMinFrac       = 0.01 // 1% of last balance
	cashflowExplainTol    = 1.0  // USC rounding tolerance when matching closed PnL
	cashflowConfirmTicks  = 3    // residual must persist this many fresh polls
	cashflowConfirmMinAge = 1500 * time.Millisecond
	cashflowMaxSeen       = 5000
)

type cashflowTracker struct {
	initialized bool
	lastBalance float64
	seen        map[int64]bool
	seenOps     map[int64]bool

	pending      bool
	pendingDelta float64
	pendingSince time.Time
	pendingTicks int
	pendingNew   []int64
	pendingOps   []int64
}

func cashflowThreshold(last float64) float64 {
	return math.Max(cashflowMinAbs, cashflowMinFrac*last)
}

func (t *cashflowTracker) seedSeen(closed []ClosedOrder, ops []BalanceOp) {
	if t.seen == nil {
		t.seen = map[int64]bool{}
	}
	if t.seenOps == nil {
		t.seenOps = map[int64]bool{}
	}
	for _, c := range closed {
		t.seen[c.Ticket] = true
	}
	for _, o := range ops {
		t.seenOps[o.Ticket] = true
	}
}

// ObserveCashflow inspects one bridge snapshot. It returns holdLoss=true while
// an unexplained balance DROP is still being confirmed, so Evaluate does not
// record it as a loss before it is known to be a withdrawal.
func (rg *RiskGate) ObserveCashflow(now time.Time, snap Snapshot) {
	hold := rg.observeCashflow(now, snap)
	rg.mu.Lock()
	rg.holdLossForCashflow = hold
	rg.mu.Unlock()
}

func (rg *RiskGate) observeCashflow(now time.Time, snap Snapshot) bool {
	rg.mu.Lock()
	defer rg.mu.Unlock()

	acc := snap.Account
	// Never learn from stale data or the bridge boot placeholder (balance 10000, connected=false).
	if !acc.Connected || snap.DataAgeSec > rg.cfg.StaleSec || acc.Balance <= 0 {
		return rg.cf.pending && rg.cf.pendingDelta < 0
	}
	cf := &rg.cf
	today := now.UTC().Format("2006-01-02")
	prevDate := rg.state.BotDate
	rg.rolloverIfNeededLocked(now, acc.Balance)
	if cf.initialized && prevDate != today {
		// New UTC day: rollover already set baselines to the current balance,
		// so restart tracking from here instead of re-applying an overnight delta.
		cf.lastBalance = acc.Balance
		cf.pending = false
		cf.seedSeen(acc.ClosedOrders, acc.BalanceOps)
		rg.persistCashflowLocked(today)
		return false
	}

	if !cf.initialized {
		cf.initialized = true
		if rg.state.CashflowLastBalance > 0 && rg.state.CashflowDate == today {
			// Restart: resume from the last balance the previous guard process saw,
			// so a deposit/withdrawal made while the guard was down is still caught.
			cf.lastBalance = rg.state.CashflowLastBalance
			cf.seen = map[int64]bool{}
			cf.seenOps = map[int64]bool{}
			for _, t := range rg.state.CashflowSeenTickets {
				cf.seen[t] = true
			}
			for _, t := range rg.state.CashflowSeenOps {
				cf.seenOps[t] = true
			}
		} else {
			cf.lastBalance = acc.Balance
			cf.seedSeen(acc.ClosedOrders, acc.BalanceOps)
			rg.persistCashflowLocked(today)
			return false
		}
	}

	var newTickets []int64
	closedPnL := 0.0
	for _, c := range acc.ClosedOrders {
		if !cf.seen[c.Ticket] {
			newTickets = append(newTickets, c.Ticket)
			closedPnL += c.PnLUSD + c.Swap + c.Commission + c.Fee
		}
	}
	var newOps []int64
	opsSum := 0.0
	for _, o := range acc.BalanceOps {
		if !cf.seenOps[o.Ticket] {
			newOps = append(newOps, o.Ticket)
			opsSum += o.Amount
		}
	}

	delta := acc.Balance - cf.lastBalance
	if math.Abs(delta) < 0.005 && len(newTickets) == 0 && len(newOps) == 0 {
		cf.pending = false
		return false
	}

	// Explicit balance operations from a future EA win over the residual estimate.
	if len(newOps) > 0 && math.Abs(opsSum) >= 0.005 {
		rg.applyCashflowLocked(now, today, opsSum, "balance_ops")
		cf.lastBalance = acc.Balance
		cf.markSeen(newTickets, newOps)
		cf.pending = false
		rg.persistCashflowLocked(today)
		return false
	}

	unexplained := delta - closedPnL
	threshold := cashflowThreshold(cf.lastBalance)

	if math.Abs(unexplained) < threshold {
		// Fully explained by closed trades (or noise below threshold): settle.
		cf.pending = false
		cf.lastBalance = acc.Balance
		cf.markSeen(newTickets, newOps)
		rg.persistCashflowLocked(today)
		return false
	}

	// Candidate external cash flow. Debounce so a closed deal that shows up in
	// balance one poll before closed_orders (or vice versa) is not misread.
	if !cf.pending || math.Abs(unexplained-cf.pendingDelta) > cashflowExplainTol {
		cf.pending = true
		cf.pendingDelta = unexplained
		cf.pendingSince = now
		cf.pendingTicks = 1
	} else {
		cf.pendingTicks++
	}
	cf.pendingNew = newTickets
	cf.pendingOps = newOps

	if cf.pendingTicks >= cashflowConfirmTicks && now.Sub(cf.pendingSince) >= cashflowConfirmMinAge {
		rg.applyCashflowLocked(now, today, cf.pendingDelta, "residual")
		cf.lastBalance = acc.Balance
		cf.markSeen(cf.pendingNew, cf.pendingOps)
		cf.pending = false
		rg.persistCashflowLocked(today)
		return false
	}
	return cf.pendingDelta < 0
}

func (cf *cashflowTracker) markSeen(tickets, ops []int64) {
	if cf.seen == nil {
		cf.seen = map[int64]bool{}
	}
	if cf.seenOps == nil {
		cf.seenOps = map[int64]bool{}
	}
	for _, t := range tickets {
		cf.seen[t] = true
	}
	for _, t := range ops {
		cf.seenOps[t] = true
	}
}

func (rg *RiskGate) applyCashflowLocked(now time.Time, today string, delta float64, source string) {
	oldDaily := rg.state.DailyBaseline
	oldSess := rg.state.SessionBaseline
	rg.state.DailyBaseline = math.Max(1.0, oldDaily+delta)
	rg.state.SessionBaseline = math.Max(1.0, oldSess+delta)
	rg.state.CashflowLastDelta = math.Round(delta*100) / 100
	rg.state.CashflowLastAt = now.UTC().Format(time.RFC3339Nano)
	log.Printf("[GO-GUARD] cashflow_detected source=%s delta=%+.2f daily_baseline=%.2f->%.2f session_baseline=%.2f->%.2f",
		source, delta, oldDaily, rg.state.DailyBaseline, oldSess, rg.state.SessionBaseline)
	if err := rg.writeDailyBaselineFileLocked(today); err != nil {
		log.Printf("[GO-GUARD] cashflow daily_baseline.json write error: %v", err)
	}
}

func (rg *RiskGate) persistCashflowLocked(today string) {
	cf := &rg.cf
	rg.state.CashflowDate = today
	rg.state.CashflowLastBalance = cf.lastBalance
	rg.state.CashflowSeenTickets = sortedKeys(cf.seen)
	rg.state.CashflowSeenOps = sortedKeys(cf.seenOps)
}

func sortedKeys(m map[int64]bool) []int64 {
	out := make([]int64, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	if len(out) > cashflowMaxSeen {
		out = out[len(out)-cashflowMaxSeen:]
	}
	return out
}

// writeDailyBaselineFileLocked updates journal/daily_baseline.json atomically,
// preserving any extra keys (e.g. daily_loss_locked) already in the file.
func (rg *RiskGate) writeDailyBaselineFileLocked(today string) error {
	if rg.path == "" {
		return nil
	}
	path := filepath.Join(filepath.Dir(rg.path), "daily_baseline.json")
	data := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &data)
	}
	if data == nil {
		data = map[string]any{}
	}
	if d, _ := data["date"].(string); d != today {
		delete(data, "daily_loss_locked")
	}
	data["date"] = today
	data["balance"] = math.Round(rg.state.DailyBaseline*100) / 100
	buf, err := json.Marshal(data)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
