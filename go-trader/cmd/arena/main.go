package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"daytrad/go-trader/internal/mt5client"
	"daytrad/go-trader/internal/strategies"
)

type options struct {
	bridge    string
	symbols   string
	timeframe string
	once      bool
	journal   string
	interval  time.Duration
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
	fs.StringVar(&opts.journal, "journal", "./out", "directory containing x_radar_signal.json")
	fs.DurationVar(&opts.interval, "interval", 15*time.Second, "scan interval")
	_ = fs.Parse(args)
	return opts
}

func arenaLoop(opts options, stdout, stderr io.Writer) error {
	client := mt5client.New(opts.bridge)
	for {
		scanOnce(client, opts, stdout, stderr)
		if opts.once {
			return nil
		}
		time.Sleep(opts.interval)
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
	for _, symbol := range symbols {
		func(symbol string) {
			defer func() {
				if rec := recover(); rec != nil {
					fmt.Fprintf(stderr, "arena %s panic: %v\n", symbol, rec)
					fmt.Fprintf(stdout, "[ARENA] %s Regime=SIDEWAYS_RANGING Consensus=HOLD RiskCap=1.2%% Block=fail-open\n", symbol)
				}
			}()
			printSymbol(stdout, stderr, opts, symbol, barsBy, spreadBy, now)
		}(symbol)
	}
}

func printSymbol(stdout, stderr io.Writer, opts options, symbol string, barsBy map[string][]strategies.Bar, spreadBy map[string]float64, now time.Time) {
	bars := barsBy[symbol]
	if len(bars) == 0 {
		fmt.Fprintf(stderr, "arena %s: no bars\n", symbol)
		fmt.Fprintf(stdout, "[ARENA] %s Regime=SIDEWAYS_RANGING Consensus=HOLD conf=0.00 RiskCap=1.2%% Block=missing bars\n", symbol)
		return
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
