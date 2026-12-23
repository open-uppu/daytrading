package guard

import (
	"sort"
	"strconv"
	"strings"
)

// PortfolioPeakConfig is the book-level floating peak-giveback lock.
type PortfolioPeakConfig struct {
	Enabled       bool
	ArmPct        float64 // arm when peak floating >= this % of baseline (default 3.0)
	LockRatio     float64 // close winners if floating <= LockRatio * peak (default 0.55)
	DebouncePolls int
	MinPositionR  float64 // only close tickets with Profit >= this * initialR (default 0.5)
}

func DefaultPortfolioPeakConfig() PortfolioPeakConfig {
	return PortfolioPeakConfig{
		Enabled:       true,
		ArmPct:        3.0,
		LockRatio:     0.55,
		DebouncePolls: 15,
		MinPositionR:  0.5,
	}
}

// PortfolioPeakTracker persists book-level floating MFE.
type PortfolioPeakTracker struct {
	PeakFloatingUSD float64
	GivebackHits    int
	TicketSignature string
}

func floatingSum(positions []Position) float64 {
	sum := 0.0
	for _, p := range positions {
		sum += p.Profit
	}
	return sum
}

func openTicketSignature(positions []Position) string {
	if len(positions) == 0 {
		return ""
	}
	ids := make([]int64, 0, len(positions))
	for _, p := range positions {
		ids = append(ids, p.Ticket)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ",")
}

func portfolioMinPositionR(cfg PortfolioPeakConfig) float64 {
	if cfg.MinPositionR > 0 {
		return cfg.MinPositionR
	}
	return 0.5
}

func ticketInitialR(pos Position, initialRByTicket map[int64]float64, baseline float64, cfg Config) float64 {
	if initialRByTicket != nil {
		if r, ok := initialRByTicket[pos.Ticket]; ok && r > 0 {
			return r
		}
	}
	return ComputeInitialRUSD(pos, baseline, cfg.PartialTP)
}

// EvaluatePortfolioPeakGiveback updates the portfolio peak and, after
// DebouncePolls consecutive retracements, returns the tickets to close.
// Losing positions (Profit <= 0) are never included. Tickets below
// MinPositionR * initialR are skipped. Peak resets after a lock fire, when
// there are no positions, or when total floating <= 0. A change in the open
// ticket set re-baselines the peak so a closed winner cannot keep a stale MFE.
func EvaluatePortfolioPeakGiveback(
	positions []Position,
	tr *PortfolioPeakTracker,
	baseline float64,
	cfg Config,
	initialRByTicket map[int64]float64,
) (closeTickets []int64, fired bool) {
	pc := cfg.PortfolioPeak
	if tr == nil || !pc.Enabled || baseline <= 0 {
		return nil, false
	}
	if len(positions) == 0 {
		tr.PeakFloatingUSD = 0
		tr.GivebackHits = 0
		tr.TicketSignature = ""
		return nil, false
	}

	sig := openTicketSignature(positions)
	total := floatingSum(positions)
	firstObservation := tr.TicketSignature == ""
	setChanged := !firstObservation && tr.TicketSignature != sig
	if firstObservation || setChanged {
		tr.TicketSignature = sig
		if total > 0 {
			tr.PeakFloatingUSD = total
		} else {
			tr.PeakFloatingUSD = 0
		}
		tr.GivebackHits = 0
		return nil, false
	}

	if total <= 0 {
		tr.PeakFloatingUSD = 0
		tr.GivebackHits = 0
		return nil, false
	}
	if total > tr.PeakFloatingUSD {
		tr.PeakFloatingUSD = total
	}
	armPct := pc.ArmPct
	if armPct <= 0 {
		armPct = 3.0
	}
	arm := baseline * armPct / 100.0
	if tr.PeakFloatingUSD < arm-1e-9 {
		tr.GivebackHits = 0
		return nil, false
	}
	ratio := pc.LockRatio
	if ratio <= 0 {
		ratio = 0.55
	}
	need := pc.DebouncePolls
	if need < 1 {
		need = 15
	}
	if total <= ratio*tr.PeakFloatingUSD+1e-9 {
		tr.GivebackHits++
	} else {
		tr.GivebackHits = 0
		return nil, false
	}
	if tr.GivebackHits < need {
		return nil, false
	}
	minR := portfolioMinPositionR(pc)
	for _, p := range positions {
		if p.Profit <= 0 {
			continue
		}
		initialR := ticketInitialR(p, initialRByTicket, baseline, cfg)
		if initialR > 0 && p.Profit+1e-9 < minR*initialR {
			continue
		}
		closeTickets = append(closeTickets, p.Ticket)
	}
	tr.PeakFloatingUSD = 0
	tr.GivebackHits = 0
	return closeTickets, true
}
