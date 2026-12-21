package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"daytrad/go-trader/internal/mt5client"
	"daytrad/go-trader/internal/strategies"
)

type options struct {
	bridge    string
	symbols   string
	timeframe string
	once      bool
	watch     bool
	journal   string
	interval  time.Duration
	out       string
}

type symbolSnapshot struct {
	Regime             string  `json:"regime"`
	ConsensusDirection string  `json:"consensus_direction"`
	Confidence         float64 `json:"confidence"`
	VetoReason         string  `json:"veto_reason"`
	ActiveCount        int     `json:"active_count"`
	GatedCount         int     `json:"gated_count"`
	RiskCapPct         float64 `json:"risk_cap_pct"`
}

type arenaSnapshot struct {
	Ts      string                    `json:"ts"`
	Symbols map[string]symbolSnapshot `json:"symbols"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	opts := parseFlags(args)
	if err := arenaLoop(opts, stdout, stderr); err != nil {
		fmt.Fprintf(stderr, "arena: %v\n", err)
	}
	return 0
}

func parseFlags(args []string) options {
	fs := flag.NewFlagSet("arena", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	bridgeDefault := os.Getenv("MT5_BRIDGE_URL")
	if bridgeDefault == "" {
		bridgeDefault = "http://host.docker.internal:8000"
	}
	opts := options{}
	fs.StringVar(&opts.bridge, "bridge", bridgeDefault, "MT5 bridge base URL")
	fs.StringVar(&opts.symbols, "symbols", "XAUUSDc,BTCUSDc", "comma-separated symbols")
	fs.StringVar(&opts.timeframe, "timeframe", "M15", "bar timeframe")
	fs.BoolVar(&opts.once, "once", false, "run one scan then exit")
	fs.BoolVar(&opts.watch, "watch", false, "loop continuously until SIGINT/SIGTERM")
	fs.StringVar(&opts.journal, "journal", "./out", "directory containing x_radar_signal.json")
	fs.DurationVar(&opts.interval, "interval", 10*time.Second, "scan interval")
	fs.StringVar(&opts.out, "out", "", "optional path to write JSON signal snapshot")
	_ = fs.Parse(args)
	return opts
}

func arenaLoop(opts options, stdout, stderr io.Writer) error {
	client := mt5client.New(opts.bridge)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	for {
		scanOnce(client, opts, stdout, stderr)
		if opts.once || !opts.watch {
			return nil
		}
		timer := time.NewTimer(opts.interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}

func scanOnce(client *mt5client.Client, opts options, stdout, stderr io.Writer) {
	symbols := splitSymbols(opts.symbols)
	need := uniqueSymbols(append(symbols, "XAUUSDc", "BTCUSDc"))
	barsBy := map[string][]strategies.Bar{}
	spreadBy := map[string]float64{}
	for _, symbol := range need {
		bars, _, err := client.Bars(symbol, opts.timeframe)
		if err != nil {
			fmt.Fprintf(stderr, "arena %s bars: %v\n", symbol, err)
			continue
		}
		if len(bars) > 250 {
			bars = bars[len(bars)-250:]
		}
		barsBy[symbol] = convertBars(bars)
		quote, qerr := client.Quote(symbol)
		if qerr != nil {
			fmt.Fprintf(stderr, "arena %s quote: %v\n", symbol, qerr)
		} else if quote != nil && quote.Spread != nil {
			spreadBy[symbol] = *quote.Spread
		}
	}

	now := time.Now().UTC()
	snap := arenaSnapshot{
		Ts:      bangkokStamp(time.Now()),
		Symbols: map[string]symbolSnapshot{},
	}
	for _, symbol := range symbols {
		row := func(symbol string) (out symbolSnapshot) {
			defer func() {
				if rec := recover(); rec != nil {
					fmt.Fprintf(stderr, "arena %s panic: %v\n", symbol, rec)
					fmt.Fprintf(stdout, "[ARENA] %s Regime=SIDEWAYS_RANGING Consensus=HOLD RiskCap=1.2%% Block=fail-open\n", symbol)
					out = holdSnapshot("SIDEWAYS_RANGING", "fail-open")
				}
			}()
			return printSymbol(stdout, stderr, opts, symbol, barsBy, spreadBy, now)
		}(symbol)
		snap.Symbols[strategiesNormalize(symbol)] = row
	}
	if err := writeSnapshot(opts.out, snap); err != nil {
		fmt.Fprintf(stderr, "arena out: %v\n", err)
	}
}

func printSymbol(stdout, stderr io.Writer, opts options, symbol string, barsBy map[string][]strategies.Bar, spreadBy map[string]float64, now time.Time) symbolSnapshot {
	bars := barsBy[symbol]
	if len(bars) == 0 {
		fmt.Fprintf(stderr, "arena %s: no bars\n", symbol)
		fmt.Fprintf(stdout, "[ARENA] %s Regime=SIDEWAYS_RANGING Consensus=HOLD conf=0.00 RiskCap=1.2%% Block=missing bars\n", symbol)
		return holdSnapshot("SIDEWAYS_RANGING", "missing bars")
	}
	secondary := secondaryBars(symbol, barsBy)
	normal := strategies.DefaultNormalSpread(symbol)
	spread := spreadBy[symbol]
	news, cooldown := strategies.ReadNewsSpike(opts.journal, symbol, now)
	ctx := strategies.MarketContext{
		Symbol:           symbol,
		Bars:             bars,
		SecondaryBars:    secondary,
		Spread:           spread,
		NormalSpread:     normal,
		NewsSpikeActive:  news,
		NewsCooldownBars: cooldown,
		Now:              now,
	}
	routed := strategies.Route(ctx)
	fmt.Fprintln(stdout, formatReport(symbol, routed, spread, news))
	return snapshotFromRoute(routed)
}

func snapshotFromRoute(routed strategies.RouteResult) symbolSnapshot {
	active := 0
	for _, v := range routed.Votes {
		if !v.Gated {
			active++
		}
	}
	veto := routed.BlockReason
	return symbolSnapshot{
		Regime:             string(routed.Regime.Regime),
		ConsensusDirection: string(routed.Direction),
		Confidence:         routed.Confidence,
		VetoReason:         veto,
		ActiveCount:        active,
		GatedCount:         len(routed.GatedNames),
		RiskCapPct:         strategies.MaxRiskPerTradePct,
	}
}

func holdSnapshot(regime, veto string) symbolSnapshot {
	return symbolSnapshot{
		Regime:             regime,
		ConsensusDirection: "HOLD",
		Confidence:         0,
		VetoReason:         veto,
		ActiveCount:        0,
		GatedCount:         0,
		RiskCapPct:         strategies.MaxRiskPerTradePct,
	}
}

func bangkokStamp(now time.Time) string {
	loc := time.FixedZone("ICT", 7*3600)
	return now.In(loc).Format(time.RFC3339)
}

func writeSnapshot(path string, snap arenaSnapshot) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func formatReport(symbol string, routed strategies.RouteResult, spread float64, news bool) string {
	var b strings.Builder
	newsStatus := "clear"
	if news || routed.Regime.NewsSpikeActive {
		newsStatus = "SPIKE"
	}
	fmt.Fprintf(&b, "[ARENA] %s Regime=%s ADX=%.1f Spread=%.4f News=%s slope=%.3f bb=%.3f\n",
		symbol, routed.Regime.Regime, routed.Regime.ADX, spread, newsStatus, routed.Regime.EMASlope, routed.Regime.BBWidthRatio)
	fmt.Fprintf(&b, "  เหตุผล/Reason: %s\n", routed.Regime.Reason)
	fmt.Fprintf(&b, "  Active strategies:\n")
	activeCount := 0
	for _, v := range routed.Votes {
		if v.Gated {
			continue
		}
		activeCount++
		fmt.Fprintf(&b, "    %s %s conf=%.2f %s\n", v.Signal.StrategyID, v.Signal.Direction, v.Signal.Confidence, v.Signal.Reason)
	}
	if activeCount == 0 {
		fmt.Fprintf(&b, "    (none)\n")
	}
	fmt.Fprintf(&b, "  Gated-out (%d): %s\n", len(routed.GatedNames), strings.Join(routed.GatedNames, ", "))
	block := routed.BlockReason
	if block == "" {
		block = "-"
	}
	fmt.Fprintf(&b, "  Consensus=%s conf=%.2f RiskCap=1.2%% Block/Veto=%s",
		routed.Direction, routed.Confidence, block)
	return b.String()
}

func convertBars(bars []mt5client.Bar) []strategies.Bar {
	out := make([]strategies.Bar, 0, len(bars))
	for _, b := range bars {
		out = append(out, strategies.Bar{
			Timestamp: b.Timestamp,
			Open:      b.Open,
			High:      b.High,
			Low:       b.Low,
			Close:     b.Close,
			Volume:    b.Volume,
		})
	}
	return out
}

func secondaryBars(symbol string, barsBy map[string][]strategies.Bar) []strategies.Bar {
	switch strategiesNormalize(symbol) {
	case "XAUUSDc":
		return barsBy["BTCUSDc"]
	case "BTCUSDc":
		return barsBy["XAUUSDc"]
	default:
		return nil
	}
}

func strategiesNormalize(symbol string) string {
	token := strings.ToUpper(strings.TrimSpace(symbol))
	switch token {
	case "XAUUSDC", "XAUUSD", "XAU":
		return "XAUUSDc"
	case "BTCUSDC", "BTCUSD", "BTC":
		return "BTCUSDc"
	default:
		return symbol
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

func uniqueSymbols(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		key := strategiesNormalize(s)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, key)
	}
	return out
}
