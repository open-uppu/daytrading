"""
Configuration for Agentic Gold (XAUUSD) Day Trading System
"""

import os
from pathlib import Path
from typing import Any

from pydantic import field_validator
from pydantic_settings import BaseSettings

BASE_DIR = Path(__file__).resolve().parent

class TradingConfig(BaseSettings):
    # Trading Symbol & Broker
    symbol: str = "XAUUSD"
    broker_mode: str = "paper"  # "paper" or "mt4"
    
    # Financial & Risk Parameters
    initial_balance: float = 10000.0
    fixed_principal_usd: float = 300.0  # UNUSED by daily % math since the switch to the real day-start balance (see SquadManager._daily_base_usd); kept only for constructor/back-compat
    daily_target_pct: float = 0.03   # 3% soft target/day: risk per trade is halved past this; override with DAILY_TARGET_PCT
    daily_target_hard_pct: float = 0.20  # 20% hard target/day: trading locks entirely past this

    @field_validator("daily_target_pct", mode="before")
    @classmethod
    def _safe_daily_target_pct(cls, value: Any) -> float:
        """Keep startup alive when DAILY_TARGET_PCT is missing, empty, or invalid."""
        default = 0.03
        if value is None:
            return default
        if isinstance(value, str):
            text = value.strip()
            if not text:
                return default
            try:
                value = float(text)
            except ValueError:
                return default
        try:
            parsed = float(value)
        except (TypeError, ValueError):
            return default
        if parsed != parsed or parsed <= 0.0:
            return default
        return parsed
    daily_target_derisk_factor: float = 0.5  # risk-per-trade multiplier between soft and hard target
    # Continuous ("unlimited") mode: when False the squad never stops or derisks on
    # PROFIT targets -- it keeps scanning and trading for the whole session.
    daily_profit_lock_enabled: bool = True
    daily_max_loss_pct: float = 0.05 # 5% hard-stop max daily loss cutoff (close everything, halt for the day) -- against the real balance the day started with
    # When False the squad keeps trading after the daily loss cutoff instead of
    # closing everything and halting. The broker's own margin stop-out becomes
    # the only floor, so equity can go to zero. Off by request on a DEMO account.
    daily_max_loss_cutoff_enabled: bool = True
    daily_recovery_loss_pct: float = 0.03  # 3%: new entries switch to each specialist's designated recovery strategy (only XAG has one); open positions untouched
    risk_per_trade_pct: float = 0.005  # 0.5% base risk per trade (M5 scalping; floor of 0.5%-3% band)
    risk_per_trade_m15_pct: float = 0.015  # 1.5% base risk per trade (M15 specialists; inside 0.5%-3% band)
    max_risk_per_trade_pct: float = 0.03  # 3.0% hard max risk cap per trade (allows 0.01 XAU normal ATR SL on ~$390 account without exceeding 3%)
    min_rr_ratio: float = 1.3        # Minimum 1:1.3 Risk-to-Reward ratio
    # 2026-11-09 sweep (research/strategy-sweep.md): RR 2.5 was the only setting
    # that improved both in-sample (+0.098R) and out-of-sample (+0.171R).
    target_rr_ratio: float = 2.5     # Default 1:2.5 RR (M5 scalper uses this too)
    # 2026-11-09 sweep: trailing BE at 0.6R flipped expectancy from +0.084R to
    # -0.211R (IS) and +0.102R to -0.162R (OOS). The backtest had no BE at all,
    # so this switch also removes a live-vs-backtest mismatch.
    trailing_be_enabled: bool = False # Enable Dynamic Breakeven Trailing
    trailing_be_trigger_r: float = 0.6 # Lock breakeven at +0.6R: at 1.0R winners that reached ~0.7-0.8R gave it all back to a full SL (16-trade live sample, 2026-09-21)
    ml_filter_enabled: bool = True   # Enable ML Meta-Labeling confidence filter
    ml_confidence_threshold: float = 0.70 # Confidence threshold (0.70 - 0.85)
    # 2026-11-21 qualabinance rigorous validation (demo): ETH M5 scalper
    # expectancy -0.240R (1,056 trades, PF 0.70) and every M15 alternative was
    # ~0 or fold-unstable. New ETH entries are paused until a strategy passes
    # validation; open positions keep their SL/TP management. Flip via env
    # ETH_ENTRIES_ENABLED=true to re-enable without a code change.
    eth_entries_enabled: bool = False
    # 2026-11-23 URGENT (demo): UKOIL/XNG cadence-pacer forced unvalidated M5
    # entries with UNVERIFIED contract_size -> oversized lots. UKOIL 2 live
    # trades lost -$189 (0.17-0.2 lot on a ~$467 account). Pause new entries
    # (blocks BOTH strategy and pacer) until contract_size is verified against
    # MT5 and a strategy passes validation. Open positions keep SL/TP management.
    # Re-enable via env UKOIL_ENTRIES_ENABLED=true / XNG_ENTRIES_ENABLED=true.
    ukoil_entries_enabled: bool = False
    xng_entries_enabled: bool = False
    # 2026-11-26 (demo): live closed orders show the M15 FX/metal specialists have
    # no validated edge (n<=7 each in ~60d backtest) and min-lot risk exceeds the
    # per-trade budget on a ~$400 account (EUR 0.05 / GBP 0.04 lot, both stopped out).
    # Pause NEW entries (open positions keep SL/TP management). Re-enable via env
    # EUR_ENTRIES_ENABLED / GBP_ENTRIES_ENABLED / XAG_ENTRIES_ENABLED / XPT_ENTRIES_ENABLED=true
    # once qualabinance validates the strategy on a longer history.
    eur_entries_enabled: bool = False
    gbp_entries_enabled: bool = False
    xag_entries_enabled: bool = False
    xpt_entries_enabled: bool = False
    # 2026-11-27 (demo): Gold cadence pacer fired 6 consecutive falling-knife BUY
    # losses (-$47.36 in 2h, RSI 18-34, -2.9 ATR below EMA20) because HTF EMA200
    # lagged a $45 reversal. Disable blind pacer on Gold; re-enable via
    # GOLD_PACER_ENABLED=true if ever needed.
    gold_pacer_enabled: bool = False
    entry_quality_gate_enabled: bool = True  # EMA20/50 trend + anti-falling-knife + RSI + closed-bar candle gate
    sr_obstacle_gate_enabled: bool = True    # Block BUY within 1.0*ATR under swing resistance / SELL above support
    loss_streak_cooldown_2_sec: int = 1800   # 30m pause after 2 consecutive losses
    loss_streak_cooldown_3_sec: int = 3600   # 60m pause after 3+ consecutive losses
    cadence_pacer_enabled: bool = True # Ensures orders every 5-10 minutes per active asset
    min_entry_interval_sec: int = 300  # 5-minute cadence interval (300 seconds = 1 M5 bar)
    
    # Smart Profit Exit Parameters (Active closing when in profit)
    smart_exit_enabled: bool = False      # A/B experiment: OFF, firing at $0.20 (~0.08R) wrecked the payoff ratio (0.57-0.69)
    smart_exit_min_profit_usd: float = 0.20 # Minimum profit in USD before considering early exit
    smart_exit_wick_threshold: float = 0.35 # Wick rejection ratio (35%) indicating momentum stall
    smart_exit_max_hold_sec: int = 1200     # 20 minutes max hold if in profit and stagnant
    
    # Gold specific contract details
    contract_size: float = 100.0     # 1 standard lot = 100 oz
    min_lot: float = 0.01
    max_lot: float = 5.0
    spread_points: float = 0.25      # 25 cents spread ($25 on 1 lot)
    
    # Technical Analysis Parameters
    timeframe_main: str = "M5"
    timeframe_htf: str = "M15"
    ema_fast: int = 9
    ema_medium: int = 21
    ema_slow: int = 200
    atr_period: int = 14
    rsi_period: int = 14
    confluence_threshold: float = 75.0  # Confluence score >= 75 required for entry

    # Sentiment Confirmation (free, keyless external data)
    sentiment_cache_ttl_sec: int = 900  # 15-min TTL for Fear & Greed / news sentiment cache files

    # News Blackout Filter (free, keyless FF/FairEconomy economic calendar)
    news_blackout_enabled: bool = True        # kill switch
    news_blackout_window_min: int = 15        # minutes before/after a High-impact USD event
    news_calendar_cache_ttl_sec: int = 3600   # fresh successful calendar
    news_calendar_none_ttl_sec: int = 60      # failed fetch is retried after 60s, not cached for an hour
    news_calendar_stale_max_sec: int = 6 * 3600  # last good list may be used if the live fetch fails
    # Spread / chase gates (2026-11-09 human-like entry filters)
    spread_gate_enabled: bool = True
    spread_quote_max_age_sec: int = 30
    max_entry_spread_xauusd: float = 0.80     # ~2-3x a normal 0.25-0.40 gold spread
    max_chase_atr: float = 2.0                # block entries extended more than this from EMA20
    # GB-118 gap patches. Env names: HARD_DAILY_LOSS_CAP_PCT, HARD_MAX_DD_PCT,
    # SPREAD_CAP_MULTIPLIER, XAU_NORMAL_SPREAD, BTC_NORMAL_SPREAD,
    # X_RADAR_SIGNAL_PATH, X_RADAR_TTL_SEC. MAX_RISK_PER_TRADE_PCT already maps
    # to max_risk_per_trade_pct. Legacy defaults above stay so unit tests keep
    # the 0.5%/1.5%/3% band and the 5% daily cutoff.
    hard_daily_loss_cap_pct: float = 0.03
    hard_max_dd_pct: float = 0.12
    spread_cap_enabled: bool = True
    spread_cap_multiplier: float = 2.5
    xau_normal_spread: float = 0.25
    btc_normal_spread: float = 12.0
    news_spike_breaker_enabled: bool = True
    x_radar_signal_path: str = ""
    x_radar_ttl_sec: int = 900
    # GB-120 Go arena fail-open bridge. Env names: GO_ARENA_BRIDGE_ENABLED,
    # GO_ARENA_SIGNAL_PATH, GO_ARENA_TTL_SEC, GO_ARENA_MIN_CONF,
    # GO_ARENA_BREAKOUT_RISK_SCALE. Default off so existing tests stay green.
    go_arena_bridge_enabled: bool = False
    go_arena_signal_path: str = "/app/journal/go_arena_signal.json"
    go_arena_ttl_sec: int = 60
    go_arena_min_conf: float = 0.60
    go_arena_breakout_risk_scale: float = 0.75
    # GB-124 Anti-Exhaustion / Late-Entry Guard. Env names: ANTI_EXHAUSTION_ENABLED,
    # EXHAUSTION_LOOKBACK_BARS, EXHAUSTION_MAX_ATR_MOVE, EXHAUSTION_EXTREME_PCT,
    # EXHAUSTION_PULLBACK_ATR, EXHAUSTION_ARENA_MAX_EXTENSION_ATR,
    # EXHAUSTION_ARENA_SELL_RSI_MIN, EXHAUSTION_ARENA_BUY_RSI_MAX.
    # Blocks late SELL/BUY after an extended move when price sits at the lookback
    # extreme without a pullback toward EMA20 (BTC #4707149958, 2026-12-21 11:30).
    anti_exhaustion_enabled: bool = True
    exhaustion_lookback_bars: int = 32          # M15 bars (32 = 8 hours)
    exhaustion_max_atr_move: float = 4.0        # move from lookback high/low, in ATR(14)
    exhaustion_extreme_pct: float = 0.20        # within bottom/top 20% of the lookback range
    exhaustion_pullback_atr: float = 0.60       # |close-EMA20| <= this * ATR counts as a pullback
    exhaustion_arena_max_extension_atr: float = 1.5  # Go Arena promotion: max extension from EMA20
    exhaustion_arena_sell_rsi_min: float = 32.0      # Go Arena promotion: block SELL if RSI below
    exhaustion_arena_buy_rsi_max: float = 68.0       # Go Arena promotion: block BUY if RSI above

    # GB-132 Live D1 -> H4 -> H1 (System B) Strategy Mode.
    # Default "legacy" keeps all existing M15/M5 unit tests unchanged.
    # Set STRATEGY_MODE=d1_h4_h1 in profiles/standard-cent.env for live D1->H4->H1.
    strategy_mode: str = "legacy"
    d1_h4_h1_sl_atr_mult: float = 1.5
    d1_h4_h1_rr_ratio: float = 6.0
    d1_h4_h1_breakout_bars: int = 20
    d1_h4_h1_seed_dir: str = str(BASE_DIR / "data" / "mtf_seed")
    # GB-136 Independent All-Strategies Multi-TF Mode (STRATEGY_MODE=all_strategies)
    f2_donchian_bars: int = 20
    f2_sl_atr_mult: float = 1.5
    f2_rr_ratio: float = 6.0
    all_strategies_min_pattern_conf: float = 0.65
    all_strategies_max_positions_per_symbol: int = 3
    # GB-144 5-Slot Tapered Dynamic Risk Queue (live re-evaluated every cycle)
    tapered_risk_queue_enabled: bool = False
    tapered_risk_slots: str = "4.5,2.0,1.5,1.0,1.0"
    tapered_active_risk_cap_pct: float = 10.0
    tapered_max_total_positions: int = 5
    tapered_spacing_cooldown_sec: int = 60
    tapered_min_price_dist_atr: float = 0.25
    # GB-179 fail-closed underwater entry lock (blocks new entries when any open position has floating PnL < threshold)
    underwater_entry_lock_enabled: bool = True
    underwater_entry_lock_threshold_profit: float = 0.0
    # portfolio (default, cross-symbol) | per_symbol (alias per_asset). Unknown values stay portfolio.
    underwater_entry_lock_scope: str = "portfolio"
    # A+ setup safeguards (Patterns55 D1 trend filter + XAU same-direction cap)
    patterns55_d1_trend_filter_enabled: bool = False
    xau_max_same_dir_positions: int = 0

    # Loop & Observation settings
    loop_interval_sec: int = 10       # Poll every 10 seconds for high-frequency scalping
    max_open_positions: int = 1       # One position at a time (sweep: 1 beat 3)
    
    # Paths
    project_root: Path = BASE_DIR
    artifacts_dir: Path = BASE_DIR / "artifacts"
    charts_dir: Path = BASE_DIR / "artifacts" / "charts"
    journal_dir: Path = BASE_DIR / "journal"
    trades_dir: Path = BASE_DIR / "journal" / "trades"
    learned_rules_file: Path = BASE_DIR / "journal" / "learned_rules.md"
    mistakes_db_file: Path = BASE_DIR / "journal" / "mistakes_database.md"
    
    # MT5 Bridge & Account Settings
    mt5_server: str = os.getenv("MT5_SERVER", "Exness-MT5Trial14")
    mt5_login: int = int(os.getenv("MT5_LOGIN", "416568420"))
    # Credentials must come from the runtime environment; never ship a
    # broker password in source control or use a source-code fallback.
    mt5_password: str = os.getenv("MT5_PASSWORD", "")
    mt5_host: str = os.getenv("MT5_HOST", "127.0.0.1")
    mt5_port: int = int(os.getenv("MT5_PORT", "8000"))
    mt5_files_dir: str = os.getenv("MT5_FILES_DIR", "")
    
    # MT4 Legacy Bridge Settings
    mt4_host: str = "127.0.0.1"
    mt4_port: int = 8000
    mt4_files_dir: str = ""
    
    # Vision Model Settings
    gemini_api_key: str = os.getenv("GEMINI_API_KEY", "")
    openai_api_key: str = os.getenv("OPENAI_API_KEY", "")
    ai_base_url: str = os.getenv("AI_BASE_URL", os.getenv("OPENAI_BASE_URL", "https://ollama.com/v1"))
    ai_api_key: str = os.getenv("AI_API_KEY", "")
    ai_model: str = os.getenv("AI_MODEL", "minimax-m3:cloud")
    vision_provider: str = os.getenv("VISION_PROVIDER", "auto")  # "ollama", "gemini", "openai", "heuristic", or "auto"

    model_config = {"env_file": ".env", "extra": "allow"}

config = TradingConfig()

# Ensure directories exist
config.artifacts_dir.mkdir(parents=True, exist_ok=True)
config.charts_dir.mkdir(parents=True, exist_ok=True)
config.journal_dir.mkdir(parents=True, exist_ok=True)
config.trades_dir.mkdir(parents=True, exist_ok=True)
