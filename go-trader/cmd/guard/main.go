package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"daytrad/go-trader/internal/guard"
	"daytrad/go-trader/internal/newsguard"
)

func main() {
	cfg := guard.LoadConfigFromEnv()

	bridgeFlag := flag.String("bridge", cfg.BridgeURL, "MT5 bridge base URL")
	journalFlag := flag.String("journal", cfg.JournalDir, "Journal directory for risk_state.json and guard_shadow.jsonl")
	intervalFlag := flag.Duration("interval", cfg.PollInterval, "Fast-lane poll interval (default 150ms)")
	shadowFlag := flag.Bool("shadow", cfg.ShadowMode, "Run in shadow mode (log decisions without live closes)")
	onceFlag := flag.Bool("once", false, "Run a single poll cycle and exit")
	flag.Parse()

	cfg.BridgeURL = *bridgeFlag
	cfg.JournalDir = *journalFlag
	cfg.PollInterval = *intervalFlag
	cfg.ShadowMode = *shadowFlag

	mode := cfg.PartialTP.Mode
	if mode == "" {
		mode = guard.PartialTPModeRMultiple
	}
	hardMaxDD := strings.TrimSpace(os.Getenv("HARD_MAX_DD_PCT"))
	if hardMaxDD == "" {
		hardMaxDD = "0.30"
	}
	hardDaily := strings.TrimSpace(os.Getenv("HARD_DAILY_LOSS_CAP_PCT"))
	if hardDaily == "" {
		hardDaily = "0.15"
	}
	log.Printf(
		"[GO-GUARD] starting bridge=%s journal=%s interval=%s peak_debounce=%d portfolio_debounce=%d post_exit_cooldown=%ds shadow=%v partial_tp=%v peak_giveback=%v partial_tp_mode=%s tp1_r=%.2f tp2_r=%.2f tp1_frac=%.2f tp2_frac=%.2f be_buffer_r=%.2f runner_trail_r=%.2f peak_arm_r_frac=%.2f peak_arm_pct=%.2f peak_floor_usd=%.2f peak_floor_pct=%.2f peak_lock=%.2f/%.2f runner_lock=%.2f portfolio_peak=%v portfolio_arm_pct=%.2f portfolio_lock_ratio=%.2f stale=%.1fs session=%.1f+%.1f%% daily=%.1f/%.1f%% hard_max_dd=%s hard_daily_loss=%s same_dir_cap=%.1f%% tier2_scale=%.2f",
		cfg.BridgeURL, cfg.JournalDir, cfg.PollInterval, cfg.PeakGiveback.DebouncePolls, cfg.PortfolioPeak.DebouncePolls, cfg.PostExitCooldownSec, cfg.ShadowMode, cfg.PartialTP.Enabled, cfg.PeakGiveback.Enabled, mode,
		cfg.PartialTP.TP1R, cfg.PartialTP.TP2R, cfg.PartialTP.TP1Frac, cfg.PartialTP.TP2Frac, cfg.PartialTP.BEBufferR, cfg.PartialTP.RunnerTrailR,
		cfg.PeakGiveback.ArmRFrac, cfg.PeakGiveback.ArmBaselinePct,
		cfg.PeakGiveback.FloorUSD, cfg.PeakGiveback.FloorBaselinePct,
		cfg.PeakGiveback.LockRatio, cfg.PeakGiveback.TightLockRatio, cfg.PeakGiveback.RunnerLockRatio,
		cfg.PortfolioPeak.Enabled, cfg.PortfolioPeak.ArmPct, cfg.PortfolioPeak.LockRatio,
		cfg.StaleSec, cfg.SessionNormalPct, cfg.SessionStrictPct, cfg.DailyStrictPct, cfg.DailyHardCapPct,
		hardMaxDD, hardDaily, cfg.CrossSymbolSameDirCapPct, cfg.Tier2RiskScale,
	)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ingestor := guard.NewIngestor(cfg.BridgeURL)
	exec := guard.NewOrderExecutor(cfg)
	riskPath := filepath.Join(cfg.JournalDir, "risk_state.json")

	ngCfg := newsguard.LoadConfigFromEnv()
	if strings.TrimSpace(os.Getenv("NEWS_GUARD_CACHE_PATH")) == "" {
		ngCfg.CachePath = filepath.Join(cfg.JournalDir, "news_calendar_cache.json")
	}
	ng := newsguard.New(ngCfg)
	ng.Start(ctx)
	log.Printf("[GO-GUARD] newsguard cache=%s refresh=%s window=%s fail_closed=%v", ngCfg.CachePath, ngCfg.RefreshInterval, ngCfg.Window, ngCfg.FailClosed)
	antiChase := guard.NewAntiChaseMonitor(cfg.BridgeURL, cfg.AntiChaseMaxExtATR)
	antiChasePrev := map[string]bool{}
	log.Printf("[GO-GUARD] anti_chase max_ext_atr=%.2f symbols=%v", cfg.AntiChaseMaxExtATR, cfg.AntiChaseSymbols)

	var gate *guard.RiskGate
	var pool *guard.MonitorPool

	applyAntiChase := func(now time.Time) {
		if gate == nil || cfg.AntiChaseMaxExtATR <= 0 {
			return
		}
		for _, sym := range cfg.AntiChaseSymbols {
			blk, ext, ok := antiChase.Evaluate(sym, now)
			if !ok {
				continue
			}
			gate.SetAntiChaseBlock(sym, blk, ext, 30*time.Second, now)
			if prev, seen := antiChasePrev[sym]; !seen || prev != blk {
				antiChasePrev[sym] = blk
				log.Printf("[GO-GUARD] anti_chase sym=%s blocked=%v ext=%.2fATR limit=%.2fATR", sym, blk, ext, cfg.AntiChaseMaxExtATR)
			}
		}
	}

	applyNews := func(now time.Time) {
		if gate == nil {
			return
		}
		st := ng.Status(now)
		until := ""
		if st.Active && !st.Until.IsZero() {
			until = st.Until.UTC().Format(time.RFC3339)
		}
		gate.SetNewsBlackout(st.Active, st.Event, until, st.ExemptEngines, st.Source)
	}

	initOrStep := func() {
		now := time.Now().UTC()
		snap, err := ingestor.FetchOnce(ctx, now)
		if err != nil {
			log.Printf("[GO-GUARD] ingest error (fail-closed): %v", err)
			if gate != nil {
				applyNews(now)
				st := gate.State()
				gate.Evaluate(now, st.CurrentBalance, st.CurrentEquity, cfg.StaleSec+10.0)
			}
			return
		}
		if gate == nil {
			g, err := guard.LoadOrInit(riskPath, cfg, now, snap.Account.Balance)
			if err != nil {
				log.Printf("[GO-GUARD] LoadOrInit error: %v", err)
				return
			}
			gate = g
			pool = guard.NewMonitorPool(cfg, exec, gate)
			pool.SetSwingProvider(guard.NewBarSwingProvider(cfg.BridgeURL, cfg.PartialTP.SwingBars))
			pool.SetPartialStateStore(guard.NewPartialStateStore(cfg.JournalDir))
		}

		applyNews(now)
		applyAntiChase(now)
		gate.ObserveCashflow(now, snap)
		st, shouldCloseAll := gate.Evaluate(now, snap.Account.Balance, snap.Account.Equity, snap.DataAgeSec)
		if shouldCloseAll {
			log.Printf("[GO-GUARD] TIER 3 HARD DAILY LOCK (%.2f%%) -> closing %d open positions (shadow=%v)", st.DailyWorstLossPct, len(snap.Account.OpenPositions), cfg.ShadowMode)
			for _, pos := range snap.Account.OpenPositions {
				exec.ClosePosition(pos, "TIER3_DAILY_HARD_LOCK", nil, now)
			}
		}

		if pool != nil {
			pool.Dispatch(ctx, snap, st.DailyBaseline)
			pool.EvaluatePortfolioLock(snap, st.DailyBaseline)
		}

		if snap.Seq%20 == 1 {
			log.Printf(
				"[GO-GUARD] seq=%d bal=%.2f eq=%.2f sess=%s(%.2f%%/%.0f%%) daily=%.2f%% tier=%d stale=%v open=%d shadow=%v",
				snap.Seq, snap.Account.Balance, snap.Account.Equity,
				st.ActiveSession, st.SessionWorstLossPct, st.SessionBudgetPct,
				st.DailyWorstLossPct, st.Tier, st.DataStale, len(snap.Account.OpenPositions), cfg.ShadowMode,
			)
		}
	}

	initOrStep()
	if *onceFlag {
		if pool != nil {
			pool.Stop()
		}
		return
	}

	ticker := time.NewTicker(cfg.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Printf("[GO-GUARD] shutting down")
			if pool != nil {
				pool.Stop()
			}
			return
		case <-ticker.C:
			initOrStep()
		}
	}
}
