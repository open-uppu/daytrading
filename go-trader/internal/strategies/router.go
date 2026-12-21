package strategies

import "fmt"

func regimeAllowed(allowed []Regime, current Regime) bool {
	for _, r := range allowed {
		if r == current {
			return true
		}
	}
	return false
}

// CombineConsensus applies weighted vote + conflict veto.
func CombineConsensus(active []Signal) (Direction, float64, string) {
	var buyScore, sellScore float64
	var buyN, sellN int
	var opposeHigh bool
	for _, sig := range active {
		switch sig.Direction {
		case DirBuy:
			buyScore += sig.Confidence
			buyN++
		case DirSell:
			sellScore += sig.Confidence
			sellN++
		}
	}
	for _, sig := range active {
		if sig.Confidence < ConflictConfidence {
			continue
		}
		if sig.Direction == DirBuy && sellN > 0 {
			opposeHigh = true
		}
		if sig.Direction == DirSell && buyN > 0 {
			opposeHigh = true
		}
	}
	if opposeHigh {
		return DirHold, 0, "conflict veto: opposing high-confidence active signal"
	}
	total := buyScore + sellScore
	if total <= 0 {
		return DirHold, 0, "no active directional votes"
	}
	if buyScore > sellScore {
		net := buyScore / total
		if net >= ConsensusThreshold && buyScore/(float64(buyN)+1e-9) >= ConsensusThreshold {
			return DirBuy, clamp(buyScore/float64(buyN), 0, 1), fmt.Sprintf("buy consensus %.2f", net)
		}
		return DirHold, net, fmt.Sprintf("buy consensus %.2f below %.2f", net, ConsensusThreshold)
	}
	if sellScore > buyScore {
		net := sellScore / total
		if net >= ConsensusThreshold && sellScore/(float64(sellN)+1e-9) >= ConsensusThreshold {
			return DirSell, clamp(sellScore/float64(sellN), 0, 1), fmt.Sprintf("sell consensus %.2f", net)
		}
		return DirHold, net, fmt.Sprintf("sell consensus %.2f below %.2f", net, ConsensusThreshold)
	}
	return DirHold, 0.5, "tied consensus"
}

func riskBlock(ctx MarketContext) string {
	normal := ctx.NormalSpread
	if normal <= 0 {
		normal = DefaultNormalSpread(ctx.Symbol)
	}
	if ctx.DailyPnLPct <= -HardDailyLossCapPct {
		return fmt.Sprintf("hard daily loss cap %.1f%%", HardDailyLossCapPct*100)
	}
	if ctx.CurrentDDPct >= HardMaxDDPct {
		return fmt.Sprintf("hard max drawdown %.1f%%", HardMaxDDPct*100)
	}
	if ctx.Spread > normal*SpreadCapMultiplier {
		return fmt.Sprintf("spread %.4f exceeds cap %.4f", ctx.Spread, normal*SpreadCapMultiplier)
	}
	return ""
}

// Route classifies regime, gates strategies, and returns a conflict-free consensus.
func Route(ctx MarketContext) (out RouteResult) {
	defer func() {
		if recover() != nil {
			out = RouteResult{
				Regime:           RegimeReport{Regime: RegimeSidewaysRanging, Reason: "router fail-open"},
				Direction:        DirHold,
				EffectiveRiskPct: MaxRiskPerTradePct,
				BlockReason:      "router fail-open",
			}
		}
	}()
	if ctx.NormalSpread <= 0 {
		ctx.NormalSpread = DefaultNormalSpread(ctx.Symbol)
	}
	report := Classify(ctx)
	out.Regime = report
	out.EffectiveRiskPct = MaxRiskPerTradePct
	out.Direction = DirHold

	strats := AllStrategies()
	out.Votes = make([]StrategyVote, 0, len(strats))
	var active []Signal
	for _, s := range strats {
		vote := StrategyVote{}
		if report.Regime == RegimeNewsPause || !regimeAllowed(s.AllowedRegimes(), report.Regime) {
			vote.Gated = true
			if report.Regime == RegimeNewsPause {
				vote.GateReason = "NEWS_OR_WIDE_SPREAD_PAUSE gates all strategies"
			} else {
				vote.GateReason = fmt.Sprintf("regime %s not in allowed set", report.Regime)
			}
			vote.Signal = holdSignal(s, vote.GateReason)
			out.GatedNames = append(out.GatedNames, s.ID())
		} else {
			vote.Signal = s.Evaluate(ctx)
			if vote.Signal.Direction == DirBuy || vote.Signal.Direction == DirSell {
				active = append(active, vote.Signal)
			}
		}
		out.Votes = append(out.Votes, vote)
	}
	out.ActiveFired = active

	if report.Regime == RegimeNewsPause {
		out.BlockReason = report.Reason
		out.Direction = DirHold
		return out
	}
	if reason := riskBlock(ctx); reason != "" {
		out.BlockReason = reason
		out.Direction = DirHold
		return out
	}
	dir, conf, reason := CombineConsensus(active)
	out.Direction = dir
	out.Confidence = conf
	if dir == DirHold {
		out.BlockReason = reason
	}
	if out.EffectiveRiskPct > MaxRiskPerTradePct {
		out.EffectiveRiskPct = MaxRiskPerTradePct
	}
	return out
}
