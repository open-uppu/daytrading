package guard

import "math"

// PeakGivebackConfig is the per-position MFE giveback auto-close.
type PeakGivebackConfig struct {
	Enabled          bool
	ArmRFrac         float64 // arm uses this fraction of initial_r (default 0.65)
	ArmBaselinePct   float64 // optional cap as % of baseline; 0 = disabled
	FloorUSD         float64 // absolute arm floor in account currency (default 10.0)
	FloorBaselinePct float64 // arm floor as % of baseline (default 0.35)
	LockRatio        float64 // < TightR: close if current <= LockRatio * peak (default 0.55)
	TightLockRatio   float64 // >= TightR: close if current <= TightLockRatio * peak (default 0.65)
	TightR           float64 // peak R at which the tighter lock applies (default 2.0)
	RunnerLockRatio  float64 // post-tranche-2 runner: close if current <= this * peak (default 0.75)
	DebouncePolls    int     // consecutive polls required (default 15)
}

func DefaultPeakGivebackConfig() PeakGivebackConfig {
	return PeakGivebackConfig{
		Enabled:          true,
		ArmRFrac:         0.65,
		ArmBaselinePct:   0,
		FloorUSD:         10.0,
		FloorBaselinePct: 0.35,
		LockRatio:        0.55,
		TightLockRatio:   0.65,
		TightR:           2.0,
		RunnerLockRatio:  0.75,
		DebouncePolls:    15,
	}
}

// peakGivebackArmUSD implements:
//
//	floor = max(FloorUSD, FloorBaselinePct% of baseline)
//	arm   = max(floor, ArmRFrac*initialR)
//
// ArmBaselinePct > 0 still applies an optional cap; 0 disables the cap.
func peakGivebackArmUSD(initialR, baseline float64, cfg PeakGivebackConfig) float64 {
	armRFrac := cfg.ArmRFrac
	if armRFrac <= 0 {
		armRFrac = 0.65
	}
	floorUSD := cfg.FloorUSD
	if floorUSD <= 0 {
		floorUSD = 10.0
	}
	floorPct := cfg.FloorBaselinePct
	if floorPct <= 0 {
		floorPct = 0.35
	}
	floor := math.Max(floorUSD, baseline*floorPct/100.0)
	arm := math.Max(floor, armRFrac*initialR)
	if cfg.ArmBaselinePct > 0 {
		arm = math.Min(arm, baseline*cfg.ArmBaselinePct/100.0)
		if arm < floor {
			arm = floor
		}
	}
	return arm
}

func peakGivebackLockRatio(peakUSD, initialR float64, cfg PeakGivebackConfig, runnerStage bool) float64 {
	if runnerStage {
		if cfg.RunnerLockRatio > 0 {
			return cfg.RunnerLockRatio
		}
		return 0.75
	}
	tightR := cfg.TightR
	if tightR <= 0 {
		tightR = 2.0
	}
	if initialR > 0 && peakUSD >= tightR*initialR {
		if cfg.TightLockRatio > 0 {
			return cfg.TightLockRatio
		}
		return 0.65
	}
	if cfg.LockRatio > 0 {
		return cfg.LockRatio
	}
	return 0.55
}

// EvaluatePeakGiveback closes a winner that has given back too much of its MFE.
// Requires DebouncePolls consecutive retracement polls. Resets the counter when
// profit recovers above the lock threshold. Does not fire on unarmed peaks.
func EvaluatePeakGiveback(
	pos Position,
	pt *PartialTracker,
	baseline float64,
	cfg Config,
) *PartialDecision {
	gb := cfg.PeakGiveback
	if !gb.Enabled || pt == nil || pt.RunnerClosed || baseline <= 0 {
		return nil
	}
	if pt.InitialRUSD <= 0 {
		ensureInitialR(pos, pt, baseline, cfg.PartialTP)
	}
	if (pt.Tranche1Done || pt.Tranche2Done) && pos.Lots > 0 && pt.LotsAtPeak > 0 && pos.Lots < pt.LotsAtPeak-1e-9 {
		RescalePeakAfterPartial(pt, pos.Lots)
	}
	if pos.Profit > pt.PeakProfitUSD {
		pt.PeakProfitUSD = pos.Profit
		if pos.Lots > 0 {
			pt.LotsAtPeak = pos.Lots
		}
	}
	arm := peakGivebackArmUSD(pt.InitialRUSD, baseline, gb)
	if pt.PeakProfitUSD < arm-1e-9 {
		pt.GivebackHits = 0
		return nil
	}
	ratio := peakGivebackLockRatio(pt.PeakProfitUSD, pt.InitialRUSD, gb, pt.Tranche2Done)
	lock := ratio * pt.PeakProfitUSD
	need := gb.DebouncePolls
	if need < 1 {
		need = 15
	}
	if pos.Profit <= lock+1e-9 {
		pt.GivebackHits++
	} else {
		pt.GivebackHits = 0
		return nil
	}
	if pt.GivebackHits < need {
		return nil
	}
	pt.RunnerClosed = true
	vol := pt.RemainingLots
	if vol <= 0 {
		vol = pos.Lots
	}
	pt.RemainingLots = 0
	d := PartialDecision{
		Ticket:        pt.Ticket,
		Symbol:        pt.Symbol,
		Strategy:      pt.Strategy,
		Action:        ActionClose,
		Reason:        ReasonPeakGiveback,
		Volume:        roundLots(vol),
		RemainingLots: 0,
		Price:         ExitPriceFor(pos),
		StopPrice:     pt.StopPrice,
		SplitMode:     pt.Plan.Mode,
	}
	return &d
}

// RescalePeakAfterPartial shrinks peak_profit_usd to the remaining-lot basis
// after a partial close so the next poll cannot false-trigger giveback.
func RescalePeakAfterPartial(pt *PartialTracker, remainingLots float64) {
	if pt == nil || remainingLots <= 0 {
		return
	}
	prev := pt.LotsAtPeak
	if prev <= 0 {
		prev = pt.Plan.Original
	}
	if prev > 0 && remainingLots < prev-1e-9 && pt.PeakProfitUSD > 0 {
		pt.PeakProfitUSD = pt.PeakProfitUSD * (remainingLots / prev)
	}
	pt.LotsAtPeak = remainingLots
	pt.GivebackHits = 0
}
