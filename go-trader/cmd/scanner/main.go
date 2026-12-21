package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"daytrad/go-trader/internal/mt5client"
	"daytrad/go-trader/internal/patterns"
	"daytrad/go-trader/internal/readiness"
)

const staleAfter = 90 * time.Second

type options struct {
	bridge      string
	symbols     string
	timeframe   string
	interval    time.Duration
	once        bool
	journal     string
	writeJSONL  bool
	allPatterns bool
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	opts := parseFlags(args)
	if err := scanLoop(opts, stdout, stderr); err != nil {
		fmt.Fprintf(stderr, "scanner: %v\n", err)
		return 0 // fail-open: never crash the process on scan errors
	}
	return 0
}

func parseFlags(args []string) options {
	fs := flag.NewFlagSet("scanner", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	bridgeDefault := os.Getenv("MT5_BRIDGE_URL")
	if bridgeDefault == "" {
		bridgeDefault = "http://agentic_mt5_bridge:8000"
	}
	opts := options{}
	fs.StringVar(&opts.bridge, "bridge", bridgeDefault, "MT5 bridge base URL")
	fs.StringVar(&opts.symbols, "symbols", "XAUUSDc,BTCUSDc", "comma-separated symbols")
	fs.StringVar(&opts.timeframe, "timeframe", "M15", "bar timeframe")
	fs.DurationVar(&opts.interval, "interval", 5*time.Second, "scan interval")
	fs.BoolVar(&opts.once, "once", false, "run one scan then exit")
	fs.StringVar(&opts.journal, "journal", "./out", "directory containing x_radar_signal.json")
	fs.BoolVar(&opts.writeJSONL, "write-jsonl", false, "append entry_readiness.jsonl under journal dir")
	fs.BoolVar(&opts.allPatterns, "all-patterns", false, "print DetectAll summary on a secondary line")
	_ = fs.Parse(args)
	return opts
}

func scanLoop(opts options, stdout, stderr io.Writer) error {
	if err := guardJournal(opts.journal); err != nil {
		fmt.Fprintf(stderr, "scanner: %v\n", err)
		return nil
	}
	client := mt5client.New(opts.bridge)
	for {
		scanOnce(client, opts, stdout, stderr)
		if opts.once {
			return nil
		}
		time.Sleep(opts.interval)
	}
}

func guardJournal(dir string) error {
	cleaned := filepath.Clean(dir)
	lower := strings.ToLower(cleaned)
	if strings.Contains(lower, "journal_cent") {
		return fmt.Errorf("refusing to write into live journal_cent: %s", dir)
	}
	return nil
}

func scanOnce(client *mt5client.Client, opts options, stdout, stderr io.Writer) {
	symbols := splitSymbols(opts.symbols)
	for _, symbol := range symbols {
		func(symbol string) {
			defer func() {
				if rec := recover(); rec != nil {
					fmt.Fprintf(stderr, "scanner %s panic: %v\n", symbol, rec)
				}
			}()
			line, err := scanSymbol(client, opts, symbol)
			if err != nil {
				fmt.Fprintf(stderr, "scanner %s: %v\n", symbol, err)
			}
			if line != "" {
				fmt.Fprintln(stdout, line)
			}
		}(symbol)
	}
}

func splitSymbols(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func scanSymbol(client *mt5client.Client, opts options, symbol string) (string, error) {
	bars, payload, err := client.Bars(symbol, opts.timeframe)
	if err != nil {
		rec := readiness.Emit(readiness.EmitInput{
			JournalDir:      opts.journal,
			Symbol:          symbol,
			Timeframe:       opts.timeframe,
			Strategy:        "shadow",
			Status:          "INSUFFICIENT_DATA",
			Reason:          err.Error(),
			Decision:        "HOLD",
			EarlyExitReason: err.Error(),
			WriteJSONL:      opts.writeJSONL,
		})
		if rec == nil {
			return "", err
		}
		return rec.Line, err
	}
	if len(bars) > 250 {
		bars = bars[len(bars)-250:]
	}
	readyBars := make([]readiness.Bar, 0, len(bars))
	for _, bar := range bars {
		readyBars = append(readyBars, readiness.Bar{
			Timestamp: bar.Timestamp,
			Open:      bar.Open,
			High:      bar.High,
			Low:       bar.Low,
			Close:     bar.Close,
			Volume:    bar.Volume,
		})
	}

	status := "WAITING_FOR_SETUP"
	reason := "shadow scan"
	dataStale := false
	early := ""
	var lastTS any
	if len(bars) > 0 {
		lastTS = bars[len(bars)-1].Timestamp
	}
	if len(readyBars) < 50 {
		status = "INSUFFICIENT_DATA"
		reason = "insufficient bars"
		early = reason
	} else if age, ok := feedAge(payload); ok && age > staleAfter {
		status = "MARKET_CLOSED"
		reason = "shadow scan stale bars"
		dataStale = true
		early = readinessMarketClosed(reason)
	}

	rec := readiness.Emit(readiness.EmitInput{
		JournalDir:      opts.journal,
		Symbol:          symbol,
		Timeframe:       opts.timeframe,
		Strategy:        "shadow",
		Bars:            readyBars,
		Status:          status,
		Reason:          reason,
		Decision:        "HOLD",
		EarlyExitReason: earlyIf(early, dataStale || status == "INSUFFICIENT_DATA"),
		DataStale:       dataStale,
		LastBarTS:       lastTS,
		ApplyGates:      true,
		GateConfig:      readiness.DefaultGateConfig(opts.timeframe),
		WriteJSONL:      opts.writeJSONL,
	})
	if rec == nil {
		return "", fmt.Errorf("readiness emit failed")
	}
	if !opts.allPatterns {
		return rec.Line, nil
	}
	patternBars := make([]patterns.Bar, 0, len(bars))
	for _, bar := range bars {
		patternBars = append(patternBars, patterns.Bar{Open: bar.Open, High: bar.High, Low: bar.Low, Close: bar.Close})
	}
	found := patterns.DetectAll(patternBars)
	return rec.Line + "\n" + formatAllPatternsLine(symbol, found), nil
}

func formatAllPatternsLine(symbol string, found []patterns.Result) string {
	if len(found) == 0 {
		return "[PATTERNS] " + symbol + " none"
	}
	limit := 5
	if len(found) < limit {
		limit = len(found)
	}
	parts := make([]string, 0, limit)
	for i := 0; i < limit; i++ {
		item := found[i]
		parts = append(parts, fmt.Sprintf("%s(%s,%.3f)", item.Name, item.Bias, item.Confidence))
	}
	return "[PATTERNS] " + symbol + " " + strings.Join(parts, " ")
}

// feedAge matches Python MarketDataStale: now - (changed_at or received_at).
// Bar timestamps are candle OPEN times and must not be used for this check.
func feedAge(payload map[string]any) (time.Duration, bool) {
	if payload == nil {
		return 0, false
	}
	ts := payload["changed_at"]
	if isEmptyTS(ts) {
		ts = payload["received_at"]
	}
	return unixAge(ts)
}

func isEmptyTS(ts any) bool {
	if ts == nil {
		return true
	}
	if s, ok := ts.(string); ok && strings.TrimSpace(s) == "" {
		return true
	}
	return false
}

func earlyIf(reason string, cond bool) string {
	if cond {
		return reason
	}
	return ""
}

func readinessMarketClosed(reason string) string {
	if strings.HasPrefix(strings.ToUpper(reason), "MARKET_CLOSED") {
		return reason
	}
	return "MARKET_CLOSED: " + reason
}

func unixAge(ts any) (time.Duration, bool) {
	sec, ok := timestampSeconds(ts)
	if !ok {
		return 0, false
	}
	moment := time.Unix(0, int64(sec*float64(time.Second)))
	age := time.Since(moment)
	if age < 0 {
		age = 0
	}
	return age, true
}

func timestampSeconds(ts any) (float64, bool) {
	switch v := ts.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int64:
		return float64(v), true
	case int:
		return float64(v), true
	case jsonNumber:
		f, err := v.Float64()
		if err != nil {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

type jsonNumber interface {
	Float64() (float64, error)
}
