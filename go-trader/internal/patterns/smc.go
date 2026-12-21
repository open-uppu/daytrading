package patterns

import "math"

func detectFairValueGaps(bars []Bar) []Result {
	if len(bars) < 3 {
		return nil
	}
	var bull, bear *Result
	for i := 0; i <= len(bars)-3; i++ {
		a := bars[i]
		c := bars[i+2]
		if a.High < c.Low {
			gap := (c.Low - a.High) / math.Max(math.Abs(c.Close), 1e-9)
			mitigated := fvgMitigated(bars, i+3, true, a.High, c.Low)
			found := makeResult("fvg_bull", 0.68+math.Min(0.25, gap*8))
			if found == nil {
				continue
			}
			found.Mitigated = mitigated
			if mitigated {
				found.Status = "invalidated"
			} else {
				found.Status = "confirmed"
			}
			bull = preferUnmitigated(bull, found)
		}
		if a.Low > c.High {
			gap := (a.Low - c.High) / math.Max(math.Abs(c.Close), 1e-9)
			mitigated := fvgMitigated(bars, i+3, false, c.High, a.Low)
			found := makeResult("fvg_bear", 0.68+math.Min(0.25, gap*8))
			if found == nil {
				continue
			}
			found.Mitigated = mitigated
			if mitigated {
				found.Status = "invalidated"
			} else {
				found.Status = "confirmed"
			}
			bear = preferUnmitigated(bear, found)
		}
	}
	var out []Result
	if bull != nil {
		out = append(out, *bull)
	}
	if bear != nil {
		out = append(out, *bear)
	}
	return out
}

func fvgMitigated(bars []Bar, start int, bull bool, zoneLow, zoneHigh float64) bool {
	if start < 0 {
		start = 0
	}
	for i := start; i < len(bars); i++ {
		if bull && bars[i].Low <= zoneLow {
			return true
		}
		if !bull && bars[i].High >= zoneHigh {
			return true
		}
	}
	return false
}

func preferUnmitigated(current, candidate *Result) *Result {
	if candidate == nil {
		return current
	}
	if current == nil {
		return candidate
	}
	if current.Mitigated && !candidate.Mitigated {
		return candidate
	}
	if !current.Mitigated && candidate.Mitigated {
		return current
	}
	if candidate.Confidence >= current.Confidence {
		return candidate
	}
	return current
}

func detectSMCStructures(bars []Bar) []Result {
	highs, lows, closes := splitOHLC(bars)
	swingHighs, swingLows := fractalPivots(highs, lows, PivotWidth)
	var out []Result
	if found := detectBOS(closes, highs, lows, swingHighs, swingLows, true); found != nil {
		out = append(out, *found)
	}
	if found := detectBOS(closes, highs, lows, swingHighs, swingLows, false); found != nil {
		out = append(out, *found)
	}
	if found := detectCHoCH(closes, highs, lows, swingHighs, swingLows, true); found != nil {
		out = append(out, *found)
	}
	if found := detectCHoCH(closes, highs, lows, swingHighs, swingLows, false); found != nil {
		out = append(out, *found)
	}
	if found := detectLiquiditySweep(bars, swingHighs, swingLows, true); found != nil {
		out = append(out, *found)
	}
	if found := detectLiquiditySweep(bars, swingHighs, swingLows, false); found != nil {
		out = append(out, *found)
	}
	if found := detectOrderBlock(bars, true); found != nil {
		out = append(out, *found)
	}
	if found := detectOrderBlock(bars, false); found != nil {
		out = append(out, *found)
	}
	return out
}

func structureBias(highs, lows []float64, swingHighs, swingLows []int) int {
	highIdx := lastN(swingHighs, 2)
	lowIdx := lastN(swingLows, 2)
	if highIdx == nil || lowIdx == nil {
		return 0
	}
	hh := highs[highIdx[1]] > highs[highIdx[0]]
	hl := lows[lowIdx[1]] > lows[lowIdx[0]]
	lh := highs[highIdx[1]] < highs[highIdx[0]]
	ll := lows[lowIdx[1]] < lows[lowIdx[0]]
	if hh && hl {
		return 1
	}
	if lh && ll {
		return -1
	}
	return 0
}

func detectBOS(closes, highs, lows []float64, swingHighs, swingLows []int, bull bool) *Result {
	bias := structureBias(highs, lows, swingHighs, swingLows)
	last := closes[len(closes)-1]
	if bull {
		if bias < 0 || len(swingHighs) == 0 {
			return nil
		}
		level := highs[swingHighs[len(swingHighs)-1]]
		if last <= level {
			return nil
		}
		ext := (last - level) / math.Max(math.Abs(level), 1e-9)
		return makeResult("bos_bull", 0.66+math.Min(0.25, ext*6))
	}
	if bias > 0 || len(swingLows) == 0 {
		return nil
	}
	level := lows[swingLows[len(swingLows)-1]]
	if last >= level {
		return nil
	}
	ext := (level - last) / math.Max(math.Abs(level), 1e-9)
	return makeResult("bos_bear", 0.66+math.Min(0.25, ext*6))
}

func detectCHoCH(closes, highs, lows []float64, swingHighs, swingLows []int, bull bool) *Result {
	bias := structureBias(highs, lows, swingHighs, swingLows)
	last := closes[len(closes)-1]
	if bull {
		if bias >= 0 || len(swingHighs) == 0 {
			return nil
		}
		level := highs[swingHighs[len(swingHighs)-1]]
		if last <= level {
			return nil
		}
		ext := (last - level) / math.Max(math.Abs(level), 1e-9)
		return makeResult("choch_bull", 0.68+math.Min(0.22, ext*6))
	}
	if bias <= 0 || len(swingLows) == 0 {
		return nil
	}
	level := lows[swingLows[len(swingLows)-1]]
	if last >= level {
		return nil
	}
	ext := (level - last) / math.Max(math.Abs(level), 1e-9)
	return makeResult("choch_bear", 0.68+math.Min(0.22, ext*6))
}

func detectLiquiditySweep(bars []Bar, swingHighs, swingLows []int, bull bool) *Result {
	if len(bars) < 8 {
		return nil
	}
	last := bars[len(bars)-1]
	if bull {
		if len(swingLows) == 0 {
			return nil
		}
		idx := swingLows[len(swingLows)-1]
		if idx >= len(bars)-1 {
			if len(swingLows) < 2 {
				return nil
			}
			idx = swingLows[len(swingLows)-2]
		}
		level := bars[idx].Low
		if last.Low < level && last.Close > level {
			wick := (level - last.Low) / math.Max(math.Abs(level), 1e-9)
			return makeResult("liquidity_sweep_bull", 0.67+math.Min(0.22, wick*8))
		}
		return nil
	}
	if len(swingHighs) == 0 {
		return nil
	}
	idx := swingHighs[len(swingHighs)-1]
	if idx >= len(bars)-1 {
		if len(swingHighs) < 2 {
			return nil
		}
		idx = swingHighs[len(swingHighs)-2]
	}
	level := bars[idx].High
	if last.High > level && last.Close < level {
		wick := (last.High - level) / math.Max(math.Abs(level), 1e-9)
		return makeResult("liquidity_sweep_bear", 0.67+math.Min(0.22, wick*8))
	}
	return nil
}

func detectOrderBlock(bars []Bar, bull bool) *Result {
	n := len(bars)
	if n < 12 {
		return nil
	}
	vol := atr(bars, 14)
	if vol <= 0 {
		return nil
	}
	limit := n - 2
	start := n - 16
	if start < 1 {
		start = 1
	}
	var best *Result
	for i := limit; i >= start; i-- {
		body := math.Abs(bars[i].Close - bars[i].Open)
		if body < vol*1.2 {
			continue
		}
		if bull && bars[i].Close > bars[i].Open {
			for j := i - 1; j >= start-1 && j >= 0; j-- {
				if bars[j].Close < bars[j].Open {
					last := bars[n-1]
					near := last.Low <= bars[j].High && last.High >= bars[j].Low
					if !near && last.Close > bars[j].High {
						near = true
					}
					mitigated := orderBlockMitigated(bars, j, true)
					if near || mitigated {
						found := makeResult("order_block_bull", 0.66+math.Min(0.2, body/vol*0.05))
						if found != nil {
							found.Mitigated = mitigated
							if mitigated {
								found.Status = "invalidated"
							} else {
								found.Status = "confirmed"
							}
							best = preferUnmitigated(best, found)
						}
					}
					break
				}
			}
		}
		if !bull && bars[i].Close < bars[i].Open {
			for j := i - 1; j >= start-1 && j >= 0; j-- {
				if bars[j].Close > bars[j].Open {
					last := bars[n-1]
					near := last.Low <= bars[j].High && last.High >= bars[j].Low
					if !near && last.Close < bars[j].Low {
						near = true
					}
					mitigated := orderBlockMitigated(bars, j, false)
					if near || mitigated {
						found := makeResult("order_block_bear", 0.66+math.Min(0.2, body/vol*0.05))
						if found != nil {
							found.Mitigated = mitigated
							if mitigated {
								found.Status = "invalidated"
							} else {
								found.Status = "confirmed"
							}
							best = preferUnmitigated(best, found)
						}
					}
					break
				}
			}
		}
	}
	return best
}

func orderBlockMitigated(bars []Bar, idx int, bull bool) bool {
	if idx < 0 || idx >= len(bars) {
		return false
	}
	block := bars[idx]
	for i := idx + 1; i < len(bars); i++ {
		if bull && bars[i].Close < block.Low {
			return true
		}
		if !bull && bars[i].Close > block.High {
			return true
		}
	}
	return false
}
