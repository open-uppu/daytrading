package readiness

import (
	"time"

	"daytrad/go-trader/internal/patterns"
)

// EmitInput is one shadow/live readiness evaluation.
type EmitInput struct {
	JournalDir      string
	Symbol          string
	Timeframe       string
	Strategy        string
	Snapshot        *Snapshot
	Bars            []Bar
	Status          string
	Reason          string
	Decision        string
	EarlyExitReason string
	DataStale       bool
	LastBarTS       any
	ApplyGates      bool
	GateConfig      GateConfig
	Now             time.Time
	WriteJSONL      bool
}

// Record is the JSONL payload plus the formatted stdout line.
type Record struct {
	Payload map[string]any
	Line    string
	Score   Score
	Pattern *patterns.Result
}

// Emit builds one readiness record. Never panics.
func Emit(in EmitInput) (rec *Record) {
	defer func() {
		if recover() != nil {
			rec = nil
		}
	}()
	decision := in.Decision
	if decision == "" {
		decision = "HOLD"
	}
	reason := in.Reason
	status := in.Status
	if in.EarlyExitReason != "" {
		reason = in.EarlyExitReason
		decision = "HOLD"
	}
	snap := in.Snapshot
	if snap == nil {
		snap = SnapshotFromBars(in.Bars)
	}
	scored := ComputeStrategyReadiness(snap)
	gateNotes := map[string]string{}
	if in.ApplyGates && scored.ReadinessPct != nil {
		cfg := in.GateConfig
		if cfg.Timeframe == "" {
			cfg = DefaultGateConfig(in.Timeframe)
		}
		extraPassed, extraMissing, notes := EvaluateLiveGates(cfg, scored.Bias, in.Bars, status, reason)
		gateNotes = notes
		scored = applyGateLists(scored, extraPassed, extraMissing)
	}
	marketClosed := in.DataStale || looksMarketClosed(status, reason) || looksMarketClosed("", in.EarlyExitReason)
	if scored.ReadinessPct == nil && (in.EarlyExitReason != "" || hasStatus(earlyExitStatuses, status) || marketClosed) {
		token := "market_closed"
		if !marketClosed {
			token = earlyMissingToken(status, firstNonEmpty(in.EarlyExitReason, reason, status))
		}
		scored.MissingConditions = []string{token}
		scored.PassedConditions = []string{}
		scored.PassedCount = 0
		scored.TotalCount = 0
	} else if marketClosed && scored.ReadinessPct != nil {
		missing := append([]string{}, scored.MissingConditions...)
		found := false
		for _, item := range missing {
			if item == "market_closed" {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, "market_closed")
		}
		scored.MissingConditions = missing
		scored.PassedCount = len(scored.PassedConditions)
		scored.TotalCount = scored.PassedCount + len(missing)
		scored.ReadinessPct = ReadinessPct(scored.PassedCount, scored.TotalCount)
	}

	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	payload := map[string]any{
		"ts":                 now.In(bangkok).Format(time.RFC3339),
		"symbol":             in.Symbol,
		"timeframe":          in.Timeframe,
		"strategy":           in.Strategy,
		"bias":               scored.Bias,
		"readiness_pct":      nil,
		"passed_count":       scored.PassedCount,
		"total_count":        scored.TotalCount,
		"passed_conditions":  scored.PassedConditions,
		"missing_conditions": scored.MissingConditions,
		"decision":           decision,
		"reason":             reason,
	}
	if scored.ReadinessPct != nil {
		payload["readiness_pct"] = *scored.ReadinessPct
	}
	for _, key := range []string{"close", "ema20", "ema50", "ema200", "rsi", "atr"} {
		if scored.Indicators != nil {
			if v, ok := scored.Indicators[key]; ok {
				payload[key] = v
			}
		}
	}
	if len(scored.Closeness) > 0 {
		payload["closeness"] = scored.Closeness
	}
	if len(gateNotes) > 0 {
		payload["gate_notes"] = gateNotes
	}
	if in.DataStale || marketClosed {
		payload["data_stale"] = true
	}
	if in.LastBarTS != nil {
		payload["last_bar_ts"] = in.LastBarTS
	}

	patternBars := make([]patterns.Bar, len(in.Bars))
	for i, bar := range in.Bars {
		patternBars[i] = patterns.Bar{Open: bar.Open, High: bar.High, Low: bar.Low, Close: bar.Close}
	}
	chartPattern := patterns.Detect(patternBars)
	patternTag := patterns.FormatTag(chartPattern)
	if chartPattern == nil {
		payload["chart_pattern"] = nil
	} else {
		payload["chart_pattern"] = map[string]any{
			"name":       chartPattern.Name,
			"label_th":   chartPattern.LabelTH,
			"bias":       chartPattern.Bias,
			"confidence": chartPattern.Confidence,
		}
	}

	radarNote := ReadRadarNote(in.JournalDir, in.Symbol, now)
	line := FormatLogLine(
		in.Symbol,
		scored.Bias,
		scored.ReadinessPct,
		scored.PassedCount,
		scored.TotalCount,
		scored.PassedConditions,
		scored.MissingConditions,
		decision,
		now,
		radarNote,
		patternTag,
	)
	if in.WriteJSONL && in.JournalDir != "" {
		_ = AppendJSONL(ResolveLogPath(in.JournalDir), payload)
	}
	return &Record{Payload: payload, Line: line, Score: scored, Pattern: chartPattern}
}

func hasStatus(set map[string]struct{}, status string) bool {
	_, ok := set[status]
	return ok
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
