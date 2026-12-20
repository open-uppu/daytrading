package readiness

import (
	"fmt"
	"math"
	"strings"
)

func chaseBlockReason(action string, price, ema20, atr, limit float64) string {
	if action != "BUY" && action != "SELL" || limit <= 0 || atr <= 0 {
		return ""
	}
	dist := (price - ema20) / atr
	if action == "BUY" && dist > limit {
		return fmt.Sprintf("CHASE_BLOCKED: price is %.2f ATR above EMA20 (limit %.1f)", dist, limit)
	}
	if action == "SELL" && -dist > limit {
		return fmt.Sprintf("CHASE_BLOCKED: price is %.2f ATR below EMA20 (limit %.1f)", -dist, limit)
	}
	return ""
}

func srObstacleBlockReason(action string, bars []Bar, price, atr float64) string {
	if action != "BUY" && action != "SELL" || len(bars) < 15 || atr <= 0 {
		return ""
	}
	closed := bars[:len(bars)-1]
	if len(closed) > 80 {
		closed = closed[len(closed)-80:]
	}
	win := 5
	if len(closed) < 2*win+1 {
		return ""
	}
	var swingHighs, swingLows []float64
	for i := win; i < len(closed)-win; i++ {
		highOK, lowOK := true, true
		for j := 1; j <= win; j++ {
			if !(closed[i].High >= closed[i-j].High && closed[i].High >= closed[i+j].High) {
				highOK = false
			}
			if !(closed[i].Low <= closed[i-j].Low && closed[i].Low <= closed[i+j].Low) {
				lowOK = false
			}
		}
		if highOK {
			swingHighs = append(swingHighs, closed[i].High)
		}
		if lowOK {
			swingLows = append(swingLows, closed[i].Low)
		}
	}
	minRoom := 1.0 * atr
	if action == "BUY" {
		nearest := math.Inf(1)
		found := false
		for _, h := range swingHighs {
			if h > price && h < nearest {
				nearest = h
				found = true
			}
		}
		if found && (nearest-price) < minRoom {
			return fmt.Sprintf("SR_OBSTACLE_BLOCKED: BUY too close to swing resistance %.2f (room $%.2f < 1.0 ATR $%.2f)", nearest, nearest-price, minRoom)
		}
		return ""
	}
	nearest := math.Inf(-1)
	found := false
	for _, l := range swingLows {
		if l < price && l > nearest {
			nearest = l
			found = true
		}
	}
	if found && (price-nearest) < minRoom {
		return fmt.Sprintf("SR_OBSTACLE_BLOCKED: SELL too close to swing support %.2f (room $%.2f < 1.0 ATR $%.2f)", nearest, price-nearest, minRoom)
	}
	return ""
}

func candleWickRatios(bar Bar) (bodyRatio, upperWick, lowerWick float64) {
	total := math.Max(bar.High-bar.Low, 0.01)
	body := math.Abs(bar.Close - bar.Open)
	bodyRatio = body / total
	if bar.Close >= bar.Open {
		upperWick = (bar.High - bar.Close) / total
		lowerWick = (bar.Open - bar.Low) / total
	} else {
		upperWick = (bar.High - bar.Open) / total
		lowerWick = (bar.Close - bar.Low) / total
	}
	return bodyRatio, upperWick, lowerWick
}

func entryQualityBlockReason(cfg GateConfig, action string, bars []Bar, price, ema20, ema50, atr, rsi float64) string {
	if !cfg.EntryQualityGateEnabled {
		return ""
	}
	if cfg.Timeframe != "M5" {
		return ""
	}
	if action != "BUY" && action != "SELL" || atr <= 0 {
		return ""
	}
	if cfg.StrategyType == "trend" {
		if action == "BUY" && ema20 < ema50 {
			return fmt.Sprintf("ENTRY_QUALITY_BLOCKED: BUY counter to short-term downtrend (EMA20 %.2f < EMA50 %.2f)", ema20, ema50)
		}
		if action == "SELL" && ema20 > ema50 {
			return fmt.Sprintf("ENTRY_QUALITY_BLOCKED: SELL counter to short-term uptrend (EMA20 %.2f > EMA50 %.2f)", ema20, ema50)
		}
	}
	distATR := (price - ema20) / atr
	if action == "BUY" {
		if distATR < -0.8 {
			return fmt.Sprintf("ENTRY_QUALITY_BLOCKED: falling-knife BUY (%.2f ATR below EMA20)", distATR)
		}
		if rsi < 42.0 {
			return fmt.Sprintf("ENTRY_QUALITY_BLOCKED: weak bullish momentum (RSI %.1f < 42)", rsi)
		}
		if rsi > 68.0 {
			return fmt.Sprintf("ENTRY_QUALITY_BLOCKED: overbought BUY exhaustion (RSI %.1f > 68)", rsi)
		}
	} else {
		if distATR > 0.8 {
			return fmt.Sprintf("ENTRY_QUALITY_BLOCKED: parabolic-surge SELL (+%.2f ATR above EMA20)", distATR)
		}
		if rsi > 58.0 {
			return fmt.Sprintf("ENTRY_QUALITY_BLOCKED: weak bearish momentum (RSI %.1f > 58)", rsi)
		}
		if rsi < 32.0 {
			return fmt.Sprintf("ENTRY_QUALITY_BLOCKED: oversold SELL exhaustion (RSI %.1f < 32)", rsi)
		}
	}
	if len(bars) >= 3 {
		closed := bars[len(bars)-2]
		bodyRatio, upperWick, lowerWick := candleWickRatios(closed)
		rng := math.Max(closed.High-closed.Low, 1e-9)
		bodyRatio = math.Abs(closed.Close-closed.Open) / rng
		if action == "BUY" && closed.Close < closed.Open && bodyRatio > 0.50 && lowerWick < 0.30 {
			return fmt.Sprintf("ENTRY_QUALITY_BLOCKED: last closed bar is a strong bearish dump (body %.0f%%)", bodyRatio*100)
		}
		if action == "SELL" && closed.Close > closed.Open && bodyRatio > 0.50 && upperWick < 0.30 {
			return fmt.Sprintf("ENTRY_QUALITY_BLOCKED: last closed bar is a strong bullish surge (body %.0f%%)", bodyRatio*100)
		}
	}
	return ""
}

// EvaluateLiveGates scores news/SR/chase/quality/spread/ML without placing orders.
func EvaluateLiveGates(cfg GateConfig, bias string, bars []Bar, status, reason string) (passed, missing []string, notes map[string]string) {
	notes = map[string]string{}
	action := ""
	if bias == "BUY" || bias == "SELL" {
		action = bias
	}

	if !cfg.NewsBlackoutEnabled {
		notes["news"] = "disabled"
	} else if status == "NEWS_BLACKOUT_ACTIVE" {
		missing = append(missing, "news")
	} else if _, ok := newsNotYetStatuses[status]; ok || (status == "MONITORING_POSITION" && strings.Contains(strings.ToLower(reason), "risk budget")) {
		notes["news"] = "not_evaluated"
	} else if status != "" {
		passed = append(passed, "news")
	} else {
		notes["news"] = "not_evaluated"
	}

	if len(bars) == 0 || action == "" {
		for _, gate := range []string{"entry_quality", "sr_obstacle", "chase"} {
			notes[gate] = "not_evaluated"
		}
	} else {
		framed := computeAll(bars)
		n := len(bars)
		price := bars[n-1].Close
		ema20 := framed.ema20[n-1]
		ema50 := framed.ema50[n-1]
		atr := framed.atr[n-1]
		rsi := framed.rsi[n-1]
		priceOK, ema20OK, ema50OK, atrOK, rsiOK := finite(price), finite(ema20), finite(ema50), finite(atr), finite(rsi)

		if !cfg.EntryQualityGateEnabled || cfg.Timeframe != "M5" {
			notes["entry_quality"] = "disabled"
		} else if !priceOK || !ema20OK || !ema50OK || !atrOK || !rsiOK {
			notes["entry_quality"] = "not_evaluated"
		} else {
			blocked := entryQualityBlockReason(cfg, action, bars, price, ema20, ema50, atr, rsi)
			if blocked != "" {
				missing = append(missing, "entry_quality")
			} else {
				passed = append(passed, "entry_quality")
			}
		}

		if !cfg.SRObstacleGateEnabled {
			notes["sr_obstacle"] = "disabled"
		} else if !priceOK || !atrOK {
			notes["sr_obstacle"] = "not_evaluated"
		} else {
			blocked := srObstacleBlockReason(action, bars, price, atr)
			if blocked != "" {
				missing = append(missing, "sr_obstacle")
			} else {
				passed = append(passed, "sr_obstacle")
			}
		}

		chaseLimit := cfg.MaxChaseATR
		if chaseLimit <= 0 {
			notes["chase"] = "disabled"
		} else if !priceOK || !ema20OK || !atrOK {
			notes["chase"] = "not_evaluated"
		} else {
			blocked := chaseBlockReason(action, price, ema20, atr, chaseLimit)
			if blocked != "" {
				missing = append(missing, "chase")
			} else {
				passed = append(passed, "chase")
			}
		}
	}

	if !cfg.SpreadGateEnabled {
		notes["spread"] = "disabled"
	} else if status == "SPREAD_UNAVAILABLE" || status == "SPREAD_WIDE" || status == "NET_RR_TOO_LOW" {
		missing = append(missing, "spread")
	} else if _, ok := postSpreadStatuses[status]; ok {
		passed = append(passed, "spread")
	} else {
		notes["spread"] = "not_evaluated"
	}

	if !cfg.MLFilterEnabled {
		notes["ml"] = "disabled"
	} else if status == "VETOED_BY_ML_CONFIDENCE" {
		missing = append(missing, "ml")
	} else if _, ok := postMLStatuses[status]; ok {
		passed = append(passed, "ml")
	} else {
		notes["ml"] = "not_evaluated"
	}

	return passed, missing, notes
}

// LastFullIndicators returns indicators computed on the full bar slice.
func LastFullIndicators(bars []Bar) (ema20, ema50, atr, rsi, close float64, ok bool) {
	if len(bars) == 0 {
		return 0, 0, 0, 0, 0, false
	}
	framed := computeAll(bars)
	n := len(bars) - 1
	return framed.ema20[n], framed.ema50[n], framed.atr[n], framed.rsi[n], bars[n].Close, true
}
