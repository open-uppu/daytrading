package main

import (
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"daytrad/go-trader/internal/radar"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("radar", flag.ContinueOnError)
	fs.SetOutput(stderr)
	port := fs.Int("port", 8096, "HTTP port")
	journal := fs.String("journal", "", "journal directory")
	once := fs.Bool("once", false, "run one cycle then exit")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	root := *journal
	if root == "" {
		root = radar.JournalDir()
	}
	engine := radar.NewEngine(root)
	if *once {
		signal := engine.Cycle()
		fmt.Fprintf(stdout, "radar once updated_at=%s xau=%s btc=%s\n", signal.UpdatedAt, signal.Pairs["XAUUSDc"].Status, signal.Pairs["BTCUSDc"].Status)
		return 0
	}
	if _, err := radar.StartHTTP(engine, "0.0.0.0", *port); err != nil {
		fmt.Fprintf(stderr, "radar http: %v\n", err)
		return 1
	}
	log.Printf("go radar listening on 0.0.0.0:%d journal=%s", *port, engine.Root)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	for {
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					log.Printf("radar cycle panic: %v", rec)
				}
			}()
			engine.Cycle()
		}()
		select {
		case <-stop:
			return 0
		case <-time.After(time.Duration(radar.RSSIntervalSec()) * time.Second):
		}
	}
}
