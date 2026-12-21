"""
Base Specialist Agent for Multi-Asset Trading System.
Provides the abstract lifecycle and execution core for asset-specific specialists (Gold, Bitcoin, Ethereum).
"""

from typing import Dict, Any, Optional, Tuple
from abc import ABC, abstractmethod
from pathlib import Path
from datetime import datetime, timedelta, timezone
import json
import logging
import os
import pandas as pd

from config import config
from mt4.broker_interface import BaseBroker
from mt4.paper_broker import PaperTradingBroker
from mt5.bridge_server import MT5BridgeBroker, MarketDataStale, normalize_symbol
from mt4.bridge_server import MT4BridgeBroker
from risk.manager import DailySessionTracker, RiskManager, load_daily_trade_state, save_daily_trade_state
from core.news_calendar import fetch_ff_calendar, get_news_window_status, load_news_calendar
from core.sentiment import get_cached_value
from core.chart_generator import generate_candlestick_chart
from core.indicators import compute_all_indicators, analyze_candlestick_patterns
from core.vision_analyzer import VisionAnalyzer
from core.ml_filter import MLQuantFilter
from learning.reflector import TradeReflector, PreTradeFilter, TradeOutcome

logger = logging.getLogger("specialist_agent")


class BaseSpecialistAgent(ABC):
    """
    Abstract Base Class for Asset Specialists.
    Each specialist agent focuses on a single financial asset, with tailored contract sizes,
    dedicated learned rules, mistake journals, and backtested optimal strategies.
    """

    def __init__(
        self,
        symbol: str,
        asset_name: str,
        timeframe: str = "M5",
        contract_size: float = 100.0,
        min_lot: float = 0.01,
        max_lot: float = 10.0,
        min_sl_dist: float = 2.0,
        broker: Optional[BaseBroker] = None,
        broker_mode: str = "paper",
        initial_balance: Optional[float] = None,
        journal_dir: Optional[Path] = None,
        strategy_type: str = "trend",
        max_open_positions: Optional[int] = None,
        min_entry_interval_sec: Optional[int] = None,
        magic: Optional[int] = None
    ):
        self.symbol = symbol
        self.asset_name = asset_name
        self.timeframe = timeframe
        self.contract_size = contract_size
        self.min_lot = min_lot
        self.max_lot = max_lot
        self.min_sl_dist = min_sl_dist
        self.strategy_type = strategy_type
        self.max_open_positions = max_open_positions or config.max_open_positions
        self.min_entry_interval_sec = min_entry_interval_sec if min_entry_interval_sec is not None else getattr(config, "min_entry_interval_sec", 300)
        self.last_entry_time: Optional[datetime] = None
        # Identifies which MT5 positions belong to this specific
        # symbol+timeframe instance (see agents/squad_manager.py's
        # TIMEFRAME_MAGIC table). Defaults to the historical single global
        # magic (888999) so any direct/manual construction -- including
        # every existing test -- keeps today's single-instance behavior
        # unless it explicitly opts into a different one.
        self.magic = magic if magic is not None else 888999

        self.broker_mode = broker_mode or config.broker_mode
        self.initial_balance = initial_balance or config.initial_balance
        
        # 1. Broker Setup
        if broker is not None:
            self.broker = broker
        elif self.broker_mode == "mt5":
            self.broker = MT5BridgeBroker()
        elif self.broker_mode == "mt4":
            self.broker = MT4BridgeBroker()
        else:
            self.broker = PaperTradingBroker(initial_balance=self.initial_balance)
            
        # 2. Asset-Specific Journal & Learning Setup
        self.journal_dir = journal_dir or (config.project_root / "journal" / self.symbol.lower())
        self.journal_dir.mkdir(parents=True, exist_ok=True)
        self.trades_dir = self.journal_dir / "trades"
        self.trades_dir.mkdir(parents=True, exist_ok=True)
        self.learned_rules_file = self.journal_dir / "learned_rules.md"
        self.mistakes_db_file = self.journal_dir / "mistakes_database.md"

        self.reflector = TradeReflector(
            trades_dir=self.trades_dir,
            learned_rules_file=self.learned_rules_file,
            mistakes_db_file=self.mistakes_db_file
        )
        self.pre_trade_filter = PreTradeFilter(
            learned_rules_file=self.learned_rules_file,
            enforce_ema_trend=(self.strategy_type == "trend"),
            strategy_type=self.strategy_type
        )

        # 3. Risk & Session Management (Daily 3% target, 0.5% M5 scalper risk, 1.5% M15 risk)
        self.session_tracker = DailySessionTracker(
            starting_balance=self.initial_balance,
            target_pct=config.daily_target_pct,
            max_loss_pct=config.daily_max_loss_pct
        )
        # Restore today's already-realized PnL/ticket set so a restart cannot
        # re-count a closed trade the EA's rolling-window telemetry re-reports.
        self.daily_trade_state_file = self.journal_dir / "daily_trade_state.json"
        # Per-agent cache file (like daily_trade_state_file above): a shared
        # file across specialists would need locking since get_cached_value
        # isn't safe for concurrent writers, and would break test isolation.
        # All three symbols quote in USD, so a redundant fetch per agent per
        # TTL window (a free, keyless endpoint) is a fine tradeoff.
        self.news_calendar_cache_file = self.journal_dir / "ff_calendar_cache.json"
        self._entry_context: Dict[int, Dict[str, Any]] = {}
        self._last_entry_meta: Dict[str, Any] = {}
        _dts = load_daily_trade_state(self.daily_trade_state_file)
        self.session_tracker.closed_pnl_today = _dts["closed_pnl_today"]
        self.session_tracker.trades_count_today = _dts["trades_count_today"]
        self.session_tracker.wins_count_today = _dts["wins_count_today"]
        self.session_tracker.losses_count_today = _dts["losses_count_today"]
        trade_risk = (
            getattr(config, "risk_per_trade_pct", 0.005)
            if self.timeframe == "M5"
            else getattr(config, "risk_per_trade_m15_pct", 0.015)
        )
        max_trade_risk = getattr(config, "max_risk_per_trade_pct", 0.03)
        if max_trade_risk and trade_risk > max_trade_risk:
            trade_risk = max_trade_risk
        target_rr = getattr(config, "target_rr_ratio", 1.5) if self.timeframe == "M5" else 2.0
        self.risk_manager = RiskManager(
            session_tracker=self.session_tracker,
            contract_size=self.contract_size,
            min_lot=self.min_lot,
            max_lot=self.max_lot,
            min_sl_dist=self.min_sl_dist,
            risk_pct=trade_risk,
            max_risk_pct=max_trade_risk,
            target_rr=target_rr
        )
        if getattr(config, "go_arena_bridge_enabled", False):
            logger.info(
                "GO_ARENA_BRIDGE_ENABLED=true path=%s ttl=%s min_conf=%s risk_scale=%s",
                getattr(config, "go_arena_signal_path", ""),
                getattr(config, "go_arena_ttl_sec", 60),
                getattr(config, "go_arena_min_conf", 0.60),
                getattr(config, "go_arena_breakout_risk_scale", 0.75),
            )

        # 4. Multimodal Vision Engine & Machine Learning Filter
        self.vision_analyzer = VisionAnalyzer()
        self.ml_filter = MLQuantFilter(confidence_threshold=getattr(config, "ml_confidence_threshold", 0.75))
        
        # 5. Agent Runtime State
        self.last_chart_path: Optional[Path] = None
        self.last_signal: Dict[str, Any] = {"action": "HOLD"}
        self.last_ml_confidence: Optional[float] = None
        self.iteration_count: int = 0
        self.known_closed_tickets: set = set(_dts["known_closed_tickets"])
        self.consecutive_losses: int = int(_dts.get("consecutive_losses", 0) or 0)
        _last_loss_iso = _dts.get("last_loss_time")
        try:
            self.last_loss_time: Optional[datetime] = datetime.fromisoformat(_last_loss_iso) if _last_loss_iso else None
        except (TypeError, ValueError):
            self.last_loss_time = None
        self.trailed_tickets: set = set()
        self.position_open_times: Dict[int, datetime] = {}
        self.exit_reasons: Dict[int, str] = {}
        self.be_sl_levels: Dict[int, float] = {}

    @property
    @abstractmethod
    def strategy_name(self) -> str:
        """Name of the optimal strategy deployed for this specialist."""
        pass

    @abstractmethod
    def evaluate_strategy_signal(self, df: pd.DataFrame, risk_band: str = "NORMAL") -> Dict[str, Any]:
        """
        Computes the asset-specific algorithmic trading signal.
        Returns dict with keys: 'action' (BUY/SELL/HOLD), 'sl', 'tp', 'reason', etc.
        """
        pass

    def _reconcile_closed_trades(self) -> None:
        """Checks for newly closed trades, logs autopsies, and updates learned rules."""
        if hasattr(self.broker, "consume_recently_closed"):
            closed_trades = self.broker.consume_recently_closed(symbol=self.symbol, magic=self.magic)
        elif hasattr(self.broker, "get_closed_orders"):
            closed_trades = self.broker.get_closed_orders()
        elif hasattr(self.broker, "get_trade_history"):
            closed_trades = self.broker.get_trade_history(symbol=self.symbol, count=10)
        else:
            closed_trades = []

        for t in closed_trades:
            ticket = t.get("ticket")
            if ticket is None:
                logger.warning("[%s Specialist] Ignoring closed trade without ticket: %s", self.symbol, t)
                continue
            if ticket not in self.known_closed_tickets:
                self.known_closed_tickets.add(ticket)
                # Pop agent-side exit telemetry first so incomplete broker records
                # (which skip the autopsy below) cannot leave stale entries behind.
                smart_reason = self.exit_reasons.pop(ticket, None)
                be_level = self.be_sl_levels.pop(ticket, None)
                pnl = t.get("profit", t.get("pnl_usd", 0.0))
                self.session_tracker.record_closed_trade(pnl)
                if pnl < 0:
                    self.consecutive_losses += 1
                    self.last_loss_time = datetime.now(timezone.utc)
                elif pnl > 0:
                    self.consecutive_losses = 0
                    self.last_loss_time = None
                save_daily_trade_state(self.daily_trade_state_file, {
                    "date": datetime.now(timezone.utc).date().isoformat(),
                    "closed_pnl_today": self.session_tracker.closed_pnl_today,
                    "trades_count_today": self.session_tracker.trades_count_today,
                    "wins_count_today": self.session_tracker.wins_count_today,
                    "losses_count_today": self.session_tracker.losses_count_today,
                    "known_closed_tickets": list(self.known_closed_tickets),
                    "consecutive_losses": self.consecutive_losses,
                    "last_loss_time": self.last_loss_time.isoformat() if self.last_loss_time else None,
                })
                current_bal = self.session_tracker.starting_balance + self.session_tracker.closed_pnl_today
                logger.info(
                    f"[4. ปิดจริง / REAL-ORDER-CLOSED] {self.symbol} Ticket #{ticket} ออเดอร์ปิดแล้วในตลาด! "
                    f"| ราคาปิด: {t.get('close_price', 'N/A')} "
                    f"| กำไร/ขาดทุนจริง (Realized PnL): ${pnl:+.2f} "
                    f"| Balance พอร์ตล่าสุด: ${current_bal:,.2f}"
                )

                # Older bridge telemetry contains only ticket/symbol/PnL for a
                # closed deal.  It is enough for accounting, but not enough to
                # construct a TradeOutcome.  Never let an incomplete broker
                # record crash the whole squad (and therefore bypass risk
                # monitoring for the other assets).
                required_fields = ("type", "open_price", "close_price", "lots")
                missing = [field for field in required_fields if field not in t]
                if missing:
                    logger.warning(
                        "[%s Specialist] Recorded PnL for closed ticket #%s but skipped "
                        "autopsy; bridge telemetry is missing: %s",
                        self.symbol, ticket, ", ".join(missing),
                    )
                    continue

                # Resolve the TRUE exit reason instead of guessing from the sign of the PnL.
                broker_reason = t.get("exit_reason")
                close_p = t["close_price"]
                tp_p = t.get("tp") or 0.0
                # A trailed ticket has its SL parked at be_level, so it either stopped there or
                # ran to TP. Whichever level the close landed nearer to is what happened — the
                # paper broker reports its own stop-out as a plain "SL_HIT".
                stopped_at_be = bool(be_level) and (not tp_p or abs(close_p - be_level) < abs(close_p - tp_p))

                if smart_reason:
                    resolved_exit = smart_reason
                elif stopped_at_be:
                    resolved_exit = "BE_STOP"
                elif broker_reason and broker_reason != "MANUAL_CLOSE":
                    resolved_exit = broker_reason
                else:
                    resolved_exit = "TP_HIT" if pnl > 0 else "SL_HIT"

                # Perform post-trade autopsy & learning
                entry_ctx = self._entry_context.pop(int(ticket), {})
                outcome = TradeOutcome(
                    ticket=ticket,
                    symbol=t.get("symbol", self.symbol),
                    order_type=t["type"],
                    open_time=t.get("open_time", datetime.now().isoformat()),
                    close_time=t.get("close_time", datetime.now().isoformat()),
                    entry_price=t["open_price"],
                    close_price=t["close_price"],
                    lot_size=t["lots"],
                    sl_price=t.get("sl", 0.0),
                    tp_price=t.get("tp", 0.0),
                    pnl_usd=pnl,
                    pnl_pct=round((pnl / self.session_tracker.starting_balance) * 100, 2),
                    exit_reason=resolved_exit,
                    confluence_score=75.0,
                    pattern_detected=self.strategy_name,
                    # Real values logged at entry when available; the old
                    # placeholders (entry price / 50) hid every EMA200 mistake.
                    ema_200=float(entry_ctx.get("ema_200") or entry_ctx.get("htf_ema_200") or t.get("open_price", 0.0)),
                    atr=float(entry_ctx.get("atr", self.min_sl_dist)),
                    rsi=float(entry_ctx.get("rsi") if entry_ctx.get("rsi") is not None else 50.0),
                    entry_reason=entry_ctx.get("reason") or None,
                    news_reason=entry_ctx.get("news_reason") or None,
                    spread=entry_ctx.get("spread"),
                )
                res = self.reflector.process_closed_trade(outcome)
                logger.info(
                    f"[4. ปิดจริง / AUTOPSY-SAVED] {self.symbol} บันทึกบทเรียนการเทรดสำเร็จ: "
                    f"รหัสชันสูตร: {res['diagnosis_code']} ➔ ไฟล์: {res['autopsy_path']}"
                )

    def _manage_active_position(self, pos: Dict[str, Any], df_main: Optional[pd.DataFrame] = None) -> bool:
        """
        Monitors real open position in the market:
        1. Executes Dynamic Trailing Break-Even (+0.50R trigger).
        2. Executes Smart Profit Exit (Opposite Signal, Wick Rejection, Band Touch, Stagnation)
           STRICTLY when net profit > 0, closing the position before hitting hard TP/SL.
        Returns: True if position was closed, False otherwise.
        """
        ticket = pos.get("ticket")
        p_type = pos.get("type", "UNKNOWN")
        lots = pos.get("lots", 0.0)
        open_price = float(pos.get("open_price", 0.0))
        sl = float(pos.get("sl", 0.0))
        tp = float(pos.get("tp", 0.0))
        bid = float(pos.get("bid", 0.0))
        ask = float(pos.get("ask", 0.0))
        current_p = bid if p_type == "BUY" else ask
        if current_p <= 0.0:
            if df_main is not None and len(df_main) > 0:
                current_p = float(df_main['close'].iloc[-1])
            elif hasattr(self.broker, "current_price"):
                current_p = float(self.broker.current_price)
            else:
                current_p = open_price

        # Accurate profit calculation across Live MT5 and Paper brokers
        calc_profit = (current_p - open_price) * lots * self.contract_size if p_type == "BUY" else (open_price - current_p) * lots * self.contract_size
        profit = float(pos.get("profit", pos.get("unrealized_pnl", calc_profit)))
        
        # Track holding duration
        if ticket and ticket not in self.position_open_times:
            self.position_open_times[ticket] = datetime.now()
        held_sec = (datetime.now() - self.position_open_times[ticket]).total_seconds() if ticket else 0.0

        logger.info(
            f"[มอนิเตอร์ออเดอร์จริง / REAL-POSITION] {self.symbol} Ticket #{ticket} ({p_type} {lots} lots) "
            f"| ราคาเข้า: {open_price:,.2f} ➔ ราคาสดตลาด: {current_p:,.2f} "
            f"| SL: {sl:,.2f} | TP: {tp:,.2f} "
            f"| กำไรลอยตัว (Floating PnL): ${profit:+.2f}"
        )

        # 1. Dynamic Trailing Break-Even (+0.50R Trigger)
        if getattr(config, "trailing_be_enabled", True) and ticket and ticket not in self.trailed_tickets and open_price > 0:
            sl_dist = abs(open_price - sl) if sl > 0 else (self.min_sl_dist * 1.5)
            trigger_dist = sl_dist * getattr(config, "trailing_be_trigger_r", 0.50)
            spread = config.spread_points if "XAU" in self.symbol else (15.0 if "BTC" in self.symbol else 1.0)
            
            if p_type == "BUY":
                profit_dist = current_p - open_price
                if profit_dist >= trigger_dist and (sl < open_price or sl == 0.0):
                    new_sl = round(open_price + spread + (0.05 * self.min_sl_dist), 2)
                    try:
                        self.broker.modify_order(ticket=ticket, sl=new_sl, tp=tp, magic=self.magic)
                        self.trailed_tickets.add(ticket)
                        self.be_sl_levels[ticket] = new_sl
                        logger.info(
                            f"[🎯 DYNAMIC-BE-ACTIVE] {self.symbol} Ticket #{ticket} กำไรบวกแตะ +${profit_dist:,.2f} "
                            f"(>= เป้าหมาย Trailing +${trigger_dist:,.2f}) -> เลื่อน SL มาบังหน้าทุนที่ ${new_sl:,.2f} สำเร็จ (ตัดความเสี่ยงขาดทุน 100%)!"
                        )
                    except Exception as e:
                        logger.warning(f"{self.symbol} Trailing modify failed for #{ticket}: {e}")

            elif p_type == "SELL":
                profit_dist = open_price - current_p
                if profit_dist >= trigger_dist and (sl > open_price or sl == 0.0):
                    new_sl = round(open_price - spread - (0.05 * self.min_sl_dist), 2)
                    try:
                        self.broker.modify_order(ticket=ticket, sl=new_sl, tp=tp, magic=self.magic)
                        self.trailed_tickets.add(ticket)
                        self.be_sl_levels[ticket] = new_sl
                        logger.info(
                            f"[🎯 DYNAMIC-BE-ACTIVE] {self.symbol} Ticket #{ticket} กำไรบวกแตะ +${profit_dist:,.2f} "
                            f"(>= เป้าหมาย Trailing +${trigger_dist:,.2f}) -> เลื่อน SL มาบังหน้าทุนที่ ${new_sl:,.2f} สำเร็จ (ตัดความเสี่ยงขาดทุน 100%)!"
                        )
                    except Exception as e:
                        logger.warning(f"{self.symbol} Trailing modify failed for #{ticket}: {e}")

        # 2. Smart Profit Exit Engine (Active early profit-taking without waiting for TP/SL lines)
        smart_exit_enabled = getattr(config, "smart_exit_enabled", True)
        min_profit_usd = getattr(config, "smart_exit_min_profit_usd", 0.20)
        
        # STRICT CONSTRAINT: Must be in profit (> 0 and >= min_profit_usd)
        if smart_exit_enabled and profit >= min_profit_usd and ticket:
            if df_main is None:
                try:
                    df_main = self.broker.get_market_data(symbol=self.symbol, timeframe=self.timeframe, bars=30)
                except Exception:
                    df_main = None

            if df_main is not None and len(df_main) >= 20:
                try:
                    df_ind = compute_all_indicators(df_main)
                    last_row = df_ind.iloc[-1]
                    prev_row = df_ind.iloc[-2]
                    
                    curr_close = float(last_row['close'])
                    curr_ema9 = float(last_row.get('ema_9', curr_close))
                    curr_ema21 = float(last_row.get('ema_21', curr_close))
                    curr_ema50 = float(last_row.get('ema_50', curr_close))
                    prev_ema9 = float(prev_row.get('ema_9', curr_close))
                    prev_ema21 = float(prev_row.get('ema_21', curr_close))
                    rsi = float(last_row.get('rsi_14', 50.0))
                    
                    rm = df_ind['close'].rolling(20).mean()
                    rstd = df_ind['close'].rolling(20).std()
                    upper_bb = float(rm.iloc[-1] + (rstd.iloc[-1] * 2.0))
                    lower_bb = float(rm.iloc[-1] - (rstd.iloc[-1] * 2.0))
                    
                    candle_p = analyze_candlestick_patterns(last_row, prev_row)
                    
                    should_close = False
                    exit_reason = ""
                    
                    # A. Opposite Technical Signal
                    if p_type == "BUY":
                        if (prev_ema9 >= prev_ema21 and curr_ema9 < curr_ema21) or (curr_close < curr_ema50):
                            should_close = True
                            exit_reason = "Opposite Signal (Bearish EMA Cross / Breakdown under EMA 50)"
                        elif rsi >= 70.0 and (last_row['close'] < last_row['open']):
                            should_close = True
                            exit_reason = f"RSI Overbought Reversal (RSI: {rsi:.1f})"
                    elif p_type == "SELL":
                        if (prev_ema9 <= prev_ema21 and curr_ema9 > curr_ema21) or (curr_close > curr_ema50):
                            should_close = True
                            exit_reason = "Opposite Signal (Bullish EMA Cross / Breakout above EMA 50)"
                        elif rsi <= 30.0 and (last_row['close'] > last_row['open']):
                            should_close = True
                            exit_reason = f"RSI Oversold Reversal (RSI: {rsi:.1f})"
                    
                    # B. Wick Rejection / Momentum Stall Exit
                    if not should_close:
                        wick_thresh = getattr(config, "smart_exit_wick_threshold", 0.35)
                        if p_type == "BUY" and (candle_p.get("upper_wick_ratio", 0.0) >= wick_thresh or candle_p.get("bearish_pin", False)):
                            should_close = True
                            exit_reason = f"Upper Wick Rejection ({candle_p.get('upper_wick_ratio', 0.0)*100:.0f}%)"
                        elif p_type == "SELL" and (candle_p.get("lower_wick_ratio", 0.0) >= wick_thresh or candle_p.get("bullish_pin", False)):
                            should_close = True
                            exit_reason = f"Lower Wick Rejection ({candle_p.get('lower_wick_ratio', 0.0)*100:.0f}%)"
                    
                    # C. Bollinger Band Extreme Touch Exit
                    if not should_close and upper_bb > 0:
                        if p_type == "BUY" and current_p >= upper_bb:
                            should_close = True
                            exit_reason = f"Upper Bollinger Band Touch ({current_p:,.2f} >= {upper_bb:,.2f})"
                        elif p_type == "SELL" and current_p <= lower_bb:
                            should_close = True
                            exit_reason = f"Lower Bollinger Band Touch ({current_p:,.2f} <= {lower_bb:,.2f})"
                    
                    # D. Stagnation Timeout
                    if not should_close:
                        max_hold = getattr(config, "smart_exit_max_hold_sec", 1200)
                        if held_sec >= max_hold and len(df_ind) >= 3:
                            if p_type == "BUY" and (df_ind['high'].iloc[-1] <= df_ind['high'].iloc[-2]):
                                should_close = True
                                exit_reason = f"Stagnation Timeout ({int(held_sec/60)}m in profit, momentum stalled)"
                            elif p_type == "SELL" and (df_ind['low'].iloc[-1] >= df_ind['low'].iloc[-2]):
                                should_close = True
                                exit_reason = f"Stagnation Timeout ({int(held_sec/60)}m in profit, momentum stalled)"
                                
                    if should_close:
                        logger.info(
                            f"[🎯 SMART-PROFIT-EXIT] {self.symbol} Ticket #{ticket} ({p_type} {lots} lots) "
                            f"-> ปิดทำกำไรก่อนชนเส้น TP ทันที! เหตุผล: {exit_reason} | กำไร: +${profit:,.2f}"
                        )
                        self.broker.close_order(ticket, magic=self.magic)
                        # Only attribute the exit once the close actually went through:
                        # a rejected close leaves the position open on its hard SL.
                        self.exit_reasons[ticket] = f"SMART_EXIT:{exit_reason}"
                        self.position_open_times.pop(ticket, None)
                        self._reconcile_closed_trades()
                        return True
                except Exception as e:
                    logger.warning(f"{self.symbol} Error evaluating smart profit exit for #{ticket}: {e}")

        return False

    def _check_entry_cooldown(self) -> Tuple[bool, str]:
        """Ensures at least min_entry_interval_sec (e.g. 10 minutes) between new entries."""
        if self.last_entry_time is None:
            return True, "No recent entry"
        elapsed = (datetime.now() - self.last_entry_time).total_seconds()
        if elapsed < self.min_entry_interval_sec:
            rem = int(self.min_entry_interval_sec - elapsed)
            return False, f"Cadence cooldown active ({rem}s remaining for 10-min target)"
        return True, f"Cooldown cleared ({int(elapsed)}s since last entry)"

    def _rejection_wick_block_reason(self, action: str, df_main: pd.DataFrame, price: float) -> Optional[str]:
        """Do not buy under a failed upside break, or sell above a failed downside break."""
        if action not in ("BUY", "SELL") or df_main is None or len(df_main) < 3:
            return None
        # The last row is usually still forming. Judge the last closed bar.
        closed = df_main.iloc[-2]
        pattern = analyze_candlestick_patterns(closed)
        high_p = float(closed["high"])
        low_p = float(closed["low"])
        close_p = float(closed["close"])
        midpoint = (high_p + low_p) / 2.0
        if action == "BUY" and price < high_p and close_p <= midpoint and (
            pattern.get("bearish_pin") or float(pattern.get("upper_wick_ratio", 0.0)) >= 0.50
        ):
            return (
                f"REJECTION_WICK_BLOCKED: last closed bar rejected {high_p:.2f} "
                f"(upper wick {float(pattern.get('upper_wick_ratio', 0.0)):.0%}); wait for a close above it"
            )
        if action == "SELL" and price > low_p and close_p >= midpoint and (
            pattern.get("bullish_pin") or float(pattern.get("lower_wick_ratio", 0.0)) >= 0.50
        ):
            return (
                f"REJECTION_WICK_BLOCKED: last closed bar rejected {low_p:.2f} "
                f"(lower wick {float(pattern.get('lower_wick_ratio', 0.0)):.0%}); wait for a close below it"
            )
        return None

    def _chase_block_reason(self, action: str, price: float, ema_20: float, atr: float) -> Optional[str]:
        """Block entries that are already extended more than max_chase_atr from EMA20."""
        limit = float(getattr(config, "max_chase_atr", 2.0) or 0.0)
        if action not in ("BUY", "SELL") or limit <= 0 or atr <= 0:
            return None
        dist = (price - ema_20) / atr
        if action == "BUY" and dist > limit:
            return f"CHASE_BLOCKED: price is {dist:.2f} ATR above EMA20 (limit {limit:.1f})"
        if action == "SELL" and -dist > limit:
            return f"CHASE_BLOCKED: price is {-dist:.2f} ATR below EMA20 (limit {limit:.1f})"
        return None

    def _loss_cooldown_block_reason(self, now: Optional[datetime] = None) -> Optional[str]:
        """Pause new entries after consecutive SL losses to avoid machine-gunning into a reversal."""
        if self.consecutive_losses < 2 or self.last_loss_time is None:
            return None
        cooldown_sec = (
            int(getattr(config, "loss_streak_cooldown_3_sec", 3600))
            if self.consecutive_losses >= 3
            else int(getattr(config, "loss_streak_cooldown_2_sec", 1800))
        )
        if cooldown_sec <= 0:
            return None
        ref_now = now or datetime.now(timezone.utc)
        last_ts = self.last_loss_time
        if last_ts.tzinfo is None:
            last_ts = last_ts.replace(tzinfo=timezone.utc)
        elapsed = (ref_now - last_ts).total_seconds()
        if elapsed < cooldown_sec:
            remaining = int(cooldown_sec - elapsed)
            return (
                f"LOSS_COOLDOWN_ACTIVE: {self.consecutive_losses} consecutive losses; "
                f"cooling down {remaining}s / {cooldown_sec}s"
            )
        return None

    def _entry_quality_block_reason(
        self,
        action: str,
        df_main: pd.DataFrame,
        price: float,
        ema_20: float,
        ema_50: float,
        atr: float,
        rsi: float,
    ) -> Optional[str]:
        """Enforce short-term trend alignment, anti-falling-knife, RSI bounds, and closed-bar confirmation."""
        if not getattr(config, "entry_quality_gate_enabled", True):
            return None
        if self.timeframe != "M5":
            return None  # M15 Strategy D has its own MTF trend rules (backtest: +0.284R raw vs +0.216R gated)
        if action not in ("BUY", "SELL") or atr <= 0:
            return None

        # 1. Short-term trend alignment for trend specialists (do not buy into EMA20 < EMA50 crash)
        if self.strategy_type == "trend":
            if action == "BUY" and ema_20 < ema_50:
                return f"ENTRY_QUALITY_BLOCKED: BUY counter to short-term downtrend (EMA20 {ema_20:.2f} < EMA50 {ema_50:.2f})"
            if action == "SELL" and ema_20 > ema_50:
                return f"ENTRY_QUALITY_BLOCKED: SELL counter to short-term uptrend (EMA20 {ema_20:.2f} > EMA50 {ema_50:.2f})"

        # 2. Anti-falling-knife / anti-exhaustion distance from EMA20 + RSI bounds
        dist_atr = (price - ema_20) / atr
        if action == "BUY":
            if dist_atr < -0.8:
                return f"ENTRY_QUALITY_BLOCKED: falling-knife BUY ({dist_atr:.2f} ATR below EMA20)"
            if rsi < 42.0:
                return f"ENTRY_QUALITY_BLOCKED: weak bullish momentum (RSI {rsi:.1f} < 42)"
            if rsi > 68.0:
                return f"ENTRY_QUALITY_BLOCKED: overbought BUY exhaustion (RSI {rsi:.1f} > 68)"
        else:
            if dist_atr > 0.8:
                return f"ENTRY_QUALITY_BLOCKED: parabolic-surge SELL (+{dist_atr:.2f} ATR above EMA20)"
            if rsi > 58.0:
                return f"ENTRY_QUALITY_BLOCKED: weak bearish momentum (RSI {rsi:.1f} > 58)"
            if rsi < 32.0:
                return f"ENTRY_QUALITY_BLOCKED: oversold SELL exhaustion (RSI {rsi:.1f} < 32)"

        # 3. Last closed candle must not be a strong opposite impulse bar
        if df_main is not None and len(df_main) >= 3:
            closed = df_main.iloc[-2]
            o_p = float(closed["open"])
            h_p = float(closed["high"])
            l_p = float(closed["low"])
            c_p = float(closed["close"])
            rng = max(h_p - l_p, 1e-9)
            body_ratio = abs(c_p - o_p) / rng
            pat = analyze_candlestick_patterns(closed)
            if action == "BUY" and c_p < o_p and body_ratio > 0.50 and float(pat.get("lower_wick_ratio", 0.0)) < 0.30:
                return f"ENTRY_QUALITY_BLOCKED: last closed bar is a strong bearish dump (body {body_ratio:.0%})"
            if action == "SELL" and c_p > o_p and body_ratio > 0.50 and float(pat.get("upper_wick_ratio", 0.0)) < 0.30:
                return f"ENTRY_QUALITY_BLOCKED: last closed bar is a strong bullish surge (body {body_ratio:.0%})"
        return None

    def _sr_obstacle_block_reason(
        self,
        action: str,
        df_main: pd.DataFrame,
        price: float,
        atr: float,
    ) -> Optional[str]:
        """Block BUY right under intraday swing resistance or SELL right above swing support (Room-to-Run)."""
        if not getattr(config, "sr_obstacle_gate_enabled", True):
            return None
        if action not in ("BUY", "SELL") or df_main is None or len(df_main) < 15 or atr <= 0:
            return None

        recent = df_main.iloc[:-1].tail(80)  # closed bars only
        highs = recent["high"].values
        lows = recent["low"].values
        win = 5
        if len(recent) < 2 * win + 1:
            return None

        swing_highs = []
        swing_lows = []
        for i in range(win, len(recent) - win):
            if all(highs[i] >= highs[i - j] for j in range(1, win + 1)) and all(highs[i] >= highs[i + j] for j in range(1, win + 1)):
                swing_highs.append(float(highs[i]))
            if all(lows[i] <= lows[i - j] for j in range(1, win + 1)) and all(lows[i] <= lows[i + j] for j in range(1, win + 1)):
                swing_lows.append(float(lows[i]))

        min_room = 1.0 * atr
        if action == "BUY":
            above = [h for h in swing_highs if h > price]
            if above:
                nearest_res = min(above)
                if (nearest_res - price) < min_room:
                    return (
                        f"SR_OBSTACLE_BLOCKED: BUY too close to swing resistance {nearest_res:.2f} "
                        f"(room ${nearest_res - price:.2f} < 1.0 ATR ${min_room:.2f})"
                    )
        else:
            below = [l for l in swing_lows if l < price]
            if below:
                nearest_sup = max(below)
                if (price - nearest_sup) < min_room:
                    return (
                        f"SR_OBSTACLE_BLOCKED: SELL too close to swing support {nearest_sup:.2f} "
                        f"(room ${price - nearest_sup:.2f} < 1.0 ATR ${min_room:.2f})"
                    )
        return None

    def _quote_spread(self) -> Optional[float]:
        """Return current bid/ask spread, or None when the feed is unavailable."""
        getter = getattr(self.broker, "get_quote", None)
        if not callable(getter):
            return None
        try:
            quote = getter(self.symbol)
        except Exception as exc:
            logger.warning("[SPREAD-CAP] quote lookup failed: %s", exc)
            return None
        if not quote:
            return None
        bid = quote.get("bid")
        ask = quote.get("ask")
        if bid is None or ask is None:
            return None
        try:
            spread = float(ask) - float(bid)
        except (TypeError, ValueError):
            return None
        if spread < 0:
            return None
        return spread

    def _normal_spread_for_symbol(self) -> float:
        symbol = str(self.symbol or "").upper()
        if "BTC" in symbol:
            return float(getattr(config, "btc_normal_spread", 12.0))
        return float(getattr(config, "xau_normal_spread", 0.25))

    def _hard_spread_cap_block(self) -> Optional[Dict[str, Any]]:
        """Block new entries when spread exceeds multiplier * normal. Fail-open if feed is down."""
        if not getattr(config, "spread_cap_enabled", True):
            return None
        spread = self._quote_spread()
        if spread is None:
            return None
        multiplier = float(getattr(config, "spread_cap_multiplier", 2.5))
        cap = self._normal_spread_for_symbol() * multiplier
        if spread > cap:
            return self._gate_result(
                "SPREAD_CAP",
                f"SPREAD_CAP: {spread:.4f} > cap {cap:.4f} ({multiplier:.2f}x normal)",
            )
        return None

    def _radar_signal_path(self) -> Path:
        configured = str(getattr(config, "x_radar_signal_path", "") or os.getenv("X_RADAR_SIGNAL_PATH", "")).strip()
        if configured:
            return Path(configured)
        journal = Path(self.journal_dir)
        if journal.name.lower() in {
            "xauusd", "btcusd", "ethusd", "xagusd", "gbpusd", "eurusd", "xptusd", "ukoil", "xngusd"
        }:
            return journal.parent / "x_radar_signal.json"
        return journal / "x_radar_signal.json"

    def _parse_radar_time(self, value: Any) -> Optional[datetime]:
        text = str(value or "").strip()
        if not text:
            return None
        if text.endswith("Z"):
            text = text[:-1] + "+00:00"
        try:
            parsed = datetime.fromisoformat(text)
        except ValueError:
            return None
        if parsed.tzinfo is None:
            parsed = parsed.replace(tzinfo=timezone.utc)
        return parsed

    def _radar_symbol_keys(self) -> list:
        raw = str(self.symbol or "").strip()
        upper = raw.upper()
        keys = [raw, upper]
        if upper.endswith("C") and len(upper) > 1:
            keys.append(upper[:-1])
        else:
            keys.append(upper + "C")
            keys.append(upper + "c")
        if "XAU" in upper:
            keys.extend(["XAUUSDc", "XAUUSD", "XAU"])
        if "BTC" in upper:
            keys.extend(["BTCUSDc", "BTCUSD", "BTC"])
        seen = []
        for key in keys:
            if key and key not in seen:
                seen.append(key)
        return seen

    def _pair_pauses_entries(self, state: Any) -> bool:
        if not isinstance(state, dict):
            return False
        status = str(state.get("status") or "").strip().lower()
        severity = str(state.get("severity") or "").strip().lower()
        pause_entries = state.get("pause_entries")
        if status == "pause":
            return True
        if severity in {"high", "critical"}:
            return True
        if pause_entries is True or str(pause_entries).strip().lower() in {"1", "true", "yes"}:
            return True
        return False

    def _news_spike_block(self) -> Optional[Dict[str, Any]]:
        """Fail-open news-spike circuit breaker reading x_radar_signal.json."""
        if not getattr(config, "news_spike_breaker_enabled", True):
            return None
        try:
            path = self._radar_signal_path()
            if not path.exists():
                return None
            payload = json.loads(path.read_text(encoding="utf-8"))
            if not isinstance(payload, dict):
                return None
            now = datetime.now(timezone.utc)
            expires_at = self._parse_radar_time(payload.get("expires_at"))
            if expires_at is not None and now > expires_at:
                return None
            updated_at = self._parse_radar_time(payload.get("updated_at"))
            ttl = int(getattr(config, "x_radar_ttl_sec", 900) or 900)
            env_ttl = os.getenv("X_RADAR_TTL_SEC", "").strip()
            if env_ttl:
                try:
                    ttl = int(env_ttl)
                except ValueError:
                    pass
            if updated_at is not None and (now - updated_at) > timedelta(seconds=max(ttl, 0)):
                return None
            if expires_at is None and updated_at is None:
                return None

            top_severity = str(payload.get("severity") or "").strip().lower()
            top_pause = payload.get("pause_entries")
            triggered = top_severity in {"high", "critical"} or top_pause is True or str(top_pause).strip().lower() in {
                "1", "true", "yes"
            }
            pair_state = None
            pairs = payload.get("pairs") or {}
            if isinstance(pairs, dict):
                for key in self._radar_symbol_keys():
                    if key in pairs:
                        pair_state = pairs.get(key)
                        break
                    for pair_key, value in pairs.items():
                        if str(pair_key).upper() == str(key).upper():
                            pair_state = value
                            break
                    if pair_state is not None:
                        break
            if self._pair_pauses_entries(pair_state):
                triggered = True
            if not triggered:
                return None
            headline = ""
            reason = ""
            status = ""
            severity = top_severity
            if isinstance(pair_state, dict):
                headline = str(pair_state.get("headline") or "")
                reason = str(pair_state.get("reason") or "")
                status = str(pair_state.get("status") or "")
                severity = str(pair_state.get("severity") or severity)
            pause_reason = (
                f"NEWS_SPIKE_PAUSE: หยุดเปิดออเดอร์ใหม่ / pause new entries for {self.symbol} "
                f"(status={status or 'n/a'} severity={severity or 'n/a'} headline={headline or 'n/a'} "
                f"reason={reason or 'radar pause'})"
            )
            return self._gate_result("NEWS_SPIKE_PAUSE", pause_reason)
        except Exception as exc:
            logger.warning("[NEWS-SPIKE] fail-open: %s", exc)
            return None

    def _go_arena_signal_file(self) -> Path:
        configured = str(getattr(config, "go_arena_signal_path", "") or os.getenv("GO_ARENA_SIGNAL_PATH", "")).strip()
        if configured:
            return Path(configured)
        journal = Path(self.journal_dir)
        if journal.name.lower() in {
            "xauusd", "btcusd", "ethusd", "xagusd", "gbpusd", "eurusd", "xptusd", "ukoil", "xngusd"
        }:
            return journal.parent / "go_arena_signal.json"
        return journal / "go_arena_signal.json"

    def _go_arena_six_gate_readiness(self, df: pd.DataFrame) -> Dict[str, Any]:
        from agents.entry_readiness import (
            _apply_gate_lists,
            compute_strategy_readiness,
            evaluate_live_gates,
        )

        scored = compute_strategy_readiness(df=df)
        extra_passed, extra_missing, _notes = evaluate_live_gates(
            self,
            str(scored.get("bias") or "NEUTRAL"),
            df,
            "WAITING_FOR_SETUP",
            "go-arena readiness",
        )
        return _apply_gate_lists(scored, extra_passed, extra_missing)

    def _go_arena_symbol_row(self, payload: Dict[str, Any]) -> Optional[Dict[str, Any]]:
        symbols = payload.get("symbols")
        if not isinstance(symbols, dict):
            return None
        for key in self._radar_symbol_keys():
            if key in symbols and isinstance(symbols.get(key), dict):
                return symbols.get(key)
            for pair_key, value in symbols.items():
                if str(pair_key).upper() == str(key).upper() and isinstance(value, dict):
                    return value
        return None

    def _go_arena_risk_multiplier(self, signal: Dict[str, Any]) -> float:
        if str(signal.get("signal_type") or "") != "GO_ARENA_BREAKOUT":
            return 1.0
        try:
            scale = float(signal.get("risk_scale", getattr(config, "go_arena_breakout_risk_scale", 0.75)))
        except (TypeError, ValueError):
            scale = float(getattr(config, "go_arena_breakout_risk_scale", 0.75) or 0.75)
        if scale <= 0:
            return 1.0
        return scale

    def _maybe_apply_go_arena_bridge(self, signal: Dict[str, Any], df_main: pd.DataFrame) -> Dict[str, Any]:
        """Promote a 5/6 Strategy D HOLD only when the Go arena snapshot agrees. Fail-open."""
        try:
            if not getattr(config, "go_arena_bridge_enabled", False):
                return signal
            if str(getattr(self, "strategy_name", "") or "") != "MTF_Momentum_Cross_D":
                return signal
            if str(signal.get("action") or "HOLD") != "HOLD":
                return signal
            scored = self._go_arena_six_gate_readiness(df_main)
            missing = [str(item) for item in (scored.get("missing_conditions") or [])]
            passed_count = int(scored.get("passed_count") or 0)
            total_count = int(scored.get("total_count") or 0)
            bias = str(scored.get("bias") or "").upper()
            if passed_count != 5 or total_count != 6 or missing != ["mtf_cross"]:
                return signal
            if bias not in {"BUY", "SELL"}:
                return signal

            path = self._go_arena_signal_file()
            if not path.exists():
                return signal
            payload = json.loads(path.read_text(encoding="utf-8"))
            if not isinstance(payload, dict):
                return signal
            stamped = self._parse_radar_time(payload.get("ts"))
            if stamped is None:
                return signal
            ttl = int(getattr(config, "go_arena_ttl_sec", 60) or 60)
            age = datetime.now(timezone.utc) - stamped.astimezone(timezone.utc)
            if age > timedelta(seconds=max(ttl, 0)):
                return signal
            row = self._go_arena_symbol_row(payload)
            if not isinstance(row, dict):
                return signal
            regime = str(row.get("regime") or "").strip().upper()
            if regime not in {"BREAKOUT_SQUEEZE", "TRENDING"}:
                return signal
            veto = str(row.get("veto_reason") or "").strip()
            if veto:
                return signal
            direction = str(row.get("consensus_direction") or "").strip().upper()
            if direction != bias or direction not in {"BUY", "SELL"}:
                return signal
            try:
                confidence = float(row.get("confidence"))
            except (TypeError, ValueError):
                return signal
            min_conf = float(getattr(config, "go_arena_min_conf", 0.60) or 0.60)
            if confidence < min_conf:
                return signal
            scale = float(getattr(config, "go_arena_breakout_risk_scale", 0.75) or 0.75)
            promoted = dict(signal)
            promoted["action"] = direction
            promoted["reason"] = (
                f"[GO-ARENA-BREAKOUT] {regime} {direction} conf={confidence:.2f} "
                f"(5/6 missing mtf_cross, risk_scale={scale:.2f})"
            )
            promoted["signal_type"] = "GO_ARENA_BREAKOUT"
            promoted["risk_scale"] = scale
            logger.info(
                "[GO-ARENA-BREAKOUT] %s promote HOLD -> %s regime=%s conf=%.2f risk_scale=%.2f",
                self.symbol,
                direction,
                regime,
                confidence,
                scale,
            )
            return promoted
        except Exception as exc:
            logger.warning("[GO-ARENA] fail-open HOLD: %s", exc)
            return signal

    def _spread_block(
        self,
        action: str,
        entry: float,
        sl: float,
        tp: float,
        news_reason: str,
    ) -> Optional[Dict[str, Any]]:
        """Fail closed when the live quote is missing, wide, or ruins net R:R."""
        self._last_entry_meta = {"spread": None, "net_rr": None, "news_reason": news_reason}
        if not getattr(config, "spread_gate_enabled", True):
            return None
        getter = getattr(self.broker, "get_quote", None)
        quote = None
        if callable(getter):
            try:
                quote = getter(self.symbol)
            except Exception as exc:
                logger.warning("[SPREAD-GATE] quote lookup failed: %s", exc)
                quote = None
        age = None if not quote else quote.get("age_sec")
        bid = None if not quote else quote.get("bid")
        ask = None if not quote else quote.get("ask")
        max_age = float(getattr(config, "spread_quote_max_age_sec", 30))
        if bid is None or ask is None or age is None or float(age) > max_age:
            return self._gate_result("SPREAD_UNAVAILABLE", "SPREAD_UNAVAILABLE: no fresh bid/ask")
        spread = float(ask) - float(bid)
        if spread < 0:
            return self._gate_result("SPREAD_UNAVAILABLE", "SPREAD_UNAVAILABLE: ask below bid")
        cap = float(config.max_entry_spread_xauusd) if "XAU" in self.symbol.upper() else entry * 0.001
        if spread > cap:
            return self._gate_result("SPREAD_WIDE", f"SPREAD_WIDE: {spread:.4f} > cap {cap:.4f}")
        risk = abs(entry - float(sl)) + spread
        reward = abs(float(tp) - entry) - spread
        net_rr = reward / risk if risk > 0 else 0.0
        self._last_entry_meta = {"spread": round(spread, 5), "net_rr": round(net_rr, 3), "news_reason": news_reason}
        if net_rr < float(config.min_rr_ratio):
            return self._gate_result(
                "NET_RR_TOO_LOW",
                f"NET_RR_TOO_LOW: {net_rr:.2f} after spread {spread:.4f} < min {config.min_rr_ratio}",
            )
        return None

    def _gate_result(self, status: str, reason: str) -> Dict[str, Any]:
        return {
            "symbol": self.symbol,
            "asset": self.asset_name,
            "iteration": self.iteration_count,
            "status": status,
            "reason": reason,
        }

    def _append_entry_log(
        self,
        ticket: Any,
        action: str,
        entry: float,
        sl: float,
        tp: float,
        reason: str,
        signal_type: str,
        news_reason: str,
        atr: float,
        ema_20: float,
        ema_200: Optional[float] = None,
        htf_ema_200: Optional[float] = None,
        rsi: Optional[float] = None,
    ) -> None:
        meta = self._last_entry_meta or {}
        record = {
            "time_utc": datetime.now(timezone.utc).isoformat(),
            "ticket": ticket,
            "symbol": self.symbol,
            "side": action,
            "entry": entry,
            "sl": sl,
            "tp": tp,
            "signal_type": signal_type,
            "reason": reason,
            "news_reason": news_reason or meta.get("news_reason", ""),
            "spread": meta.get("spread"),
            "net_rr": meta.get("net_rr"),
            "atr": atr,
            "ema20_distance_atr": round((entry - ema_20) / atr, 3) if atr else None,
        }
        # Real indicator context for the post-trade autopsy (it used to stamp
        # ema_200=entry price and rsi=50 on every trade). Only real values are logged.
        for key, value in (("ema_200", ema_200), ("htf_ema_200", htf_ema_200), ("rsi", rsi)):
            if value is not None:
                record[key] = round(float(value), 4)
        if ticket is not None:
            self._entry_context[int(ticket)] = record
        try:
            path = Path(self.journal_dir) / "entry_log.jsonl"
            path.parent.mkdir(parents=True, exist_ok=True)
            with path.open("a", encoding="utf-8") as handle:
                handle.write(json.dumps(record) + "\n")
        except OSError as exc:
            logger.warning("[ENTRY-LOG] could not append: %s", exc)

    def step(self, allow_new_entry: bool = True, risk_band: str = "NORMAL") -> Dict[str, Any]:
        """
        Executes one complete autonomous analysis and execution cycle for this asset.
        Readiness logging is observational only and cannot change the returned decision.
        """
        result = self._step_cycle(allow_new_entry=allow_new_entry, risk_band=risk_band)
        try:
            from agents.entry_readiness import log_specialist_readiness
            log_specialist_readiness(self, result)
        except Exception as exc:
            logger.debug("entry readiness hook skipped: %s", exc)
        return result

    def _step_cycle(self, allow_new_entry: bool = True, risk_band: str = "NORMAL") -> Dict[str, Any]:
        """
        Executes one complete autonomous analysis and execution cycle for this asset.
        """
        self.iteration_count += 1
        self.last_ml_confidence = None
        prefix = f"[{self.symbol} Specialist #{self.iteration_count}]"

        # 1. Reconcile closed trades
        self._reconcile_closed_trades()

        # 2. Query Account State & Daily Target Status
        account_info = self.broker.get_account_info()
        current_balance = account_info["balance"]
        current_equity = account_info["equity"]
        self.session_tracker.check_new_session(current_balance)
        self.session_tracker.observe_equity(current_equity, current_balance)
        summary = self.session_tracker.get_summary()

        # 3. Check Open Positions for this Symbol & Manage them (Dynamic BE, Trailing, Smart Exit)
        all_open = self.broker.get_open_positions()
        symbol_positions = [
            p for p in all_open
            if normalize_symbol(str(p.get("symbol", ""))) == normalize_symbol(self.symbol)
            and p.get("magic", 888999) == self.magic
        ]
        
        df_bars = None
        if symbol_positions:
            try:
                df_bars = self.broker.get_market_data(symbol=self.symbol, timeframe=self.timeframe, bars=30)
            except Exception as e:
                logger.debug(f"{prefix} Could not fetch market data for position management: {e}")

        active_positions = []
        for pos in symbol_positions:
            closed = self._manage_active_position(pos, df_main=df_bars)
            if not closed:
                active_positions.append(pos)
        symbol_positions = active_positions

        # 4. Check Risk Gates & Allowance for opening NEW positions
        if not allow_new_entry:
            if symbol_positions:
                return {
                    "symbol": self.symbol,
                    "asset": self.asset_name,
                    "iteration": self.iteration_count,
                    "status": "MONITORING_POSITION",
                    "reason": "Portfolio risk budget limit reached; monitoring active positions",
                    "position": symbol_positions[0],
                    "positions": symbol_positions,
                    "session_summary": summary
                }
            return {
                "symbol": self.symbol,
                "asset": self.asset_name,
                "iteration": self.iteration_count,
                "status": "PORTFOLIO_RISK_BUDGET_REACHED",
                "reason": "Existing open-position risk consumes the portfolio daily loss budget.",
                "session_summary": summary
            }

        can_trade, gate_reason = self.session_tracker.can_open_new_trade()
        if not can_trade:
            logger.info(f"{prefix} Standby: {gate_reason}")
            return {
                "symbol": self.symbol,
                "asset": self.asset_name,
                "iteration": self.iteration_count,
                "status": "MONITORING_POSITION" if symbol_positions else "LOCKED",
                "reason": gate_reason,
                "position": symbol_positions[0] if symbol_positions else None,
                "positions": symbol_positions,
                "session_summary": summary
            }

        news_spike = self._news_spike_block()
        if news_spike:
            logger.info(f"{prefix} [NEWS-SPIKE] {news_spike['reason']}")
            news_spike["session_summary"] = summary
            news_spike["position"] = symbol_positions[0] if symbol_positions else None
            news_spike["positions"] = symbol_positions
            return news_spike

        news_status = {"blackout": False, "derisk": False, "reason": "disabled"}
        if getattr(config, "news_blackout_enabled", True):
            calendar, freshness = load_news_calendar(
                self.news_calendar_cache_file,
                fetch_fn=fetch_ff_calendar,
                ttl_sec=config.news_calendar_cache_ttl_sec,
                none_ttl_sec=config.news_calendar_none_ttl_sec,
                stale_max_sec=config.news_calendar_stale_max_sec,
            )
            news_status = get_news_window_status(
                datetime.now(timezone.utc), calendar, config.news_blackout_window_min
            )
            if freshness == "stale" and not news_status["blackout"]:
                news_status["reason"] = f"stale calendar in use; {news_status['reason']}"
            if news_status["blackout"]:
                logger.info(f"{prefix} [NEWS-BLACKOUT] {news_status['reason']}")
                return {
                    "symbol": self.symbol,
                    "asset": self.asset_name,
                    "iteration": self.iteration_count,
                    "status": "NEWS_BLACKOUT_ACTIVE",
                    "reason": news_status["reason"],
                    "position": symbol_positions[0] if symbol_positions else None,
                    "positions": symbol_positions,
                    "session_summary": summary
                }

        if len(symbol_positions) >= self.max_open_positions:
            logger.info(
                f"{prefix} Max open positions reached ({len(symbol_positions)}/{self.max_open_positions}). Monitoring active scalp trades."
            )
            return {
                "symbol": self.symbol,
                "asset": self.asset_name,
                "iteration": self.iteration_count,
                "status": "MONITORING_POSITION",
                "position": symbol_positions[0],
                "positions": symbol_positions,
                "session_summary": summary
            }

        # Enforce cadence spacing -- also throttles retries after a FAILED
        # dispatch, which leaves no open position but must still cool down.
        can_enter, cooldown_reason = self._check_entry_cooldown()
        if not can_enter:
            status_note = f"Monitoring {len(symbol_positions)} position(s). " if symbol_positions else ""
            logger.info(f"{prefix} {status_note}{cooldown_reason}")
            return {
                "symbol": self.symbol,
                "asset": self.asset_name,
                "iteration": self.iteration_count,
                "status": "MONITORING_POSITION" if symbol_positions else "COOLDOWN",
                "reason": cooldown_reason,
                "position": symbol_positions[0] if symbol_positions else None,
                "positions": symbol_positions,
                "session_summary": summary
            }

        # 5. Fetch Market Data (Main Execution Timeframe e.g. M5)
        try:
            df_main = self.broker.get_market_data(symbol=self.symbol, timeframe=self.timeframe, bars=250)
        except MarketDataStale as exc:
            logger.info(f"{prefix} Market closed / feed frozen, no entry: {exc}")
            return {
                "symbol": self.symbol,
                "asset": self.asset_name,
                "iteration": self.iteration_count,
                "status": "MARKET_CLOSED",
                "reason": str(exc),
                "session_summary": summary
            }
        if len(df_main) < 30:
            logger.warning(f"{prefix} Insufficient bars ({len(df_main)}) for {self.symbol}.")
            return {
                "symbol": self.symbol,
                "asset": self.asset_name,
                "iteration": self.iteration_count,
                "status": "INSUFFICIENT_DATA"
            }

        # Compute technical indicators (EMA 20/50/200, ATR 14, RSI 14)
        df_main = compute_all_indicators(df_main)
        latest = df_main.iloc[-1]
        current_price = float(latest["close"])
        atr = float(latest.get("atr_14", self.min_sl_dist))
        ema_20 = float(latest.get("ema_20", current_price))
        ema_50 = float(latest.get("ema_50", current_price))
        # EMA200 seeded on a short window is not a real 200-bar average.
        ema_200_valid = len(df_main) >= 200
        ema_200 = float(latest.get("ema_200", current_price)) if ema_200_valid else current_price
        rsi = float(latest.get("rsi_14", 50.0))

        # 5b. Multi-Timeframe (MTF) Macro Filter: Fetch HTF trend (M15) if running on M5
        htf_ema_200 = ema_200
        htf_ema_200_valid = False
        if self.timeframe == "M5" and getattr(config, "timeframe_htf", "M15"):
            try:
                df_htf = self.broker.get_market_data(symbol=self.symbol, timeframe=config.timeframe_htf, bars=250)
                if len(df_htf) >= 200:
                    df_htf = compute_all_indicators(df_htf)
                    htf_ema_200 = float(df_htf.iloc[-1].get("ema_200", ema_200))
                    htf_ema_200_valid = True
            except Exception as e:
                logger.debug(f"{prefix} HTF fetch note: {e}")

        logger.info(
            f"[1. ได้รับค่าจริง / REAL-FEED] {self.symbol} ({self.timeframe}) "
            f"ราคาสด: ${current_price:,.2f} | Balance: ${current_balance:,.2f} | Equity: ${current_equity:,.2f} "
            f"| EMA(20/50/200): {ema_20:,.2f}/{ema_50:,.2f}/{ema_200:,.2f} | HTF EMA200: {htf_ema_200:,.2f} "
            f"| ATR: ${atr:,.2f} | RSI: {rsi:.1f}"
        )

        # 6. Candlestick Chart Generation
        chart_filename = f"{self.symbol.lower()}_{self.timeframe.lower()}.png"
        self.last_chart_path = generate_candlestick_chart(
            df=df_main,
            timeframe=self.timeframe,
            symbol=self.symbol,
            save_path=config.artifacts_dir / chart_filename
        )

        # 7. Evaluate Strategy Signal
        signal = self.evaluate_strategy_signal(df_main, risk_band)
        # Per-specialist entry pause (e.g. ETH: no validated edge, qualabinance
        # 2026-11-21). Blocks BOTH strategy and cadence-pacer entries; open
        # position management above is unaffected.
        if not getattr(self, "entries_enabled", True):
            signal = {"action": "HOLD", "reason": "ENTRIES_PAUSED: no validated edge (see improvement_backlog.md)"}
        self.last_signal = signal
        signal = self._maybe_apply_go_arena_bridge(signal, df_main)
        self.last_signal = signal
        action = signal.get("action", "HOLD")
        reason = signal.get("reason", "Waiting for setup confirmation")

        logger.info(
            f"[2. คิดวิเคราะห์จริง / STRATEGY-ANALYSIS] {self.symbol} กลยุทธ์ [{self.strategy_name}] "
            f"➔ การตัดสินใจ: {action} ({reason})"
        )

        if action not in ["BUY", "SELL"]:
            # Cadence Pacer: Guarantee at least 1 order every 10 minutes (600s) on active market
            can_pacer = (
                getattr(config, "cadence_pacer_enabled", True)
                and getattr(self, "entries_enabled", True)
                and getattr(self, "pacer_enabled", True)
                and len(symbol_positions) < self.max_open_positions
            )
            elapsed = (datetime.now() - self.last_entry_time).total_seconds() if self.last_entry_time else 999999
            # Market must be actively ticking (exclude flat/closed weekend forex)
            is_market_active = (len(df_main) >= 5) and (df_main['close'].iloc[-1] != df_main['close'].iloc[-5])

            if can_pacer and elapsed >= self.min_entry_interval_sec and is_market_active:
                sl_dist = max(1.3 * atr, self.min_sl_dist)
                # Was hardcoded 1.5R, so the config RR never reached live M5
                # entries (backtest used 1.44, sweep says 2.5 is best OOS).
                tp_dist = round(getattr(config, "target_rr_ratio", 1.5) * sl_dist, 2)
                if current_price >= htf_ema_200:
                    action = "BUY"
                    sl_candidate = round(current_price - sl_dist, 2)
                    tp_candidate = round(current_price + tp_dist, 2)
                    reason = f"{self.symbol} M5 Rapid Cadence Entry (Macro Bullish)"
                else:
                    action = "SELL"
                    sl_candidate = round(current_price + sl_dist, 2)
                    tp_candidate = round(current_price - tp_dist, 2)
                    reason = f"{self.symbol} M5 Rapid Cadence Entry (Macro Bearish)"

                signal = {"action": action, "sl": sl_candidate, "tp": tp_candidate, "reason": reason, "signal_type": "CADENCE_PACER"}
                self.last_signal = signal
                logger.info(
                    f"[⏱️ CADENCE-PACER] {self.symbol} ครบกำหนด Cadence ({self.min_entry_interval_sec}s) "
                    f"-> ออกออเดอร์ตามเทรนด์ M5 ทันที: {action} (SL: ${sl_candidate:,.2f}, TP: ${tp_candidate:,.2f})"
                )
            else:
                return {
                    "symbol": self.symbol,
                    "asset": self.asset_name,
                    "iteration": self.iteration_count,
                    "status": "WAITING_FOR_SETUP",
                    "action": "HOLD",
                    "signal": signal,
                    "session_summary": summary
                }

        # 7a. Consecutive-loss cooldown brake (prevents rapid-fire losses into a reversal)
        cooldown_reason = self._loss_cooldown_block_reason()
        if cooldown_reason:
            logger.info(f"{prefix} [LOSS-COOLDOWN] {cooldown_reason}")
            return {
                "symbol": self.symbol,
                "asset": self.asset_name,
                "iteration": self.iteration_count,
                "status": "LOSS_COOLDOWN_ACTIVE",
                "action": "HOLD",
                "reason": cooldown_reason,
                "session_summary": summary,
            }

        rejection_reason = self._rejection_wick_block_reason(action, df_main, current_price)
        if rejection_reason:
            logger.info(f"{prefix} [REJECTION-GATE] {rejection_reason}")
            return {
                "symbol": self.symbol,
                "asset": self.asset_name,
                "iteration": self.iteration_count,
                "status": "REJECTION_WICK_BLOCKED",
                "reason": rejection_reason,
                "session_summary": summary,
            }

        quality_reason = self._entry_quality_block_reason(action, df_main, current_price, ema_20, ema_50, atr, rsi)
        if quality_reason:
            logger.info(f"{prefix} [ENTRY-QUALITY-GATE] {quality_reason}")
            return {
                "symbol": self.symbol,
                "asset": self.asset_name,
                "iteration": self.iteration_count,
                "status": "ENTRY_QUALITY_BLOCKED",
                "reason": quality_reason,
                "session_summary": summary,
            }

        sr_reason = self._sr_obstacle_block_reason(action, df_main, current_price, atr)
        if sr_reason:
            logger.info(f"{prefix} [SR-GATE] {sr_reason}")
            return {
                "symbol": self.symbol,
                "asset": self.asset_name,
                "iteration": self.iteration_count,
                "status": "SR_OBSTACLE_BLOCKED",
                "reason": sr_reason,
                "session_summary": summary,
            }

        chase_reason = self._chase_block_reason(action, current_price, ema_20, atr)
        if chase_reason:
            logger.info(f"{prefix} [CHASE-GATE] {chase_reason}")
            return {
                "symbol": self.symbol,
                "asset": self.asset_name,
                "iteration": self.iteration_count,
                "status": "CHASE_BLOCKED",
                "reason": chase_reason,
                "session_summary": summary,
            }

        # 7b. Multi-Timeframe Macro Trend Alignment Gating (only with a real EMA200)
        if self.timeframe == "M5" and config.timeframe_htf and htf_ema_200_valid:
            if action == "BUY" and current_price < htf_ema_200:
                logger.info(f"{prefix} [MTF-GATE] Vetoed BUY: Price (${current_price:,.2f}) is below HTF {config.timeframe_htf} EMA 200 (${htf_ema_200:,.2f})")
                return {
                    "symbol": self.symbol,
                    "asset": self.asset_name,
                    "iteration": self.iteration_count,
                    "status": "VETOED_BY_MTF_MACRO",
                    "reason": f"Price below HTF {config.timeframe_htf} EMA 200",
                    "session_summary": summary
                }
            elif action == "SELL" and current_price > htf_ema_200:
                logger.info(f"{prefix} [MTF-GATE] Vetoed SELL: Price (${current_price:,.2f}) is above HTF {config.timeframe_htf} EMA 200 (${htf_ema_200:,.2f})")
                return {
                    "symbol": self.symbol,
                    "asset": self.asset_name,
                    "iteration": self.iteration_count,
                    "status": "VETOED_BY_MTF_MACRO",
                    "reason": f"Price above HTF {config.timeframe_htf} EMA 200",
                    "session_summary": summary
                }

        # SL and TP from strategy or dynamic ATR
        sl_candidate = signal.get("sl")
        tp_candidate = signal.get("tp")
        if sl_candidate is None or tp_candidate is None:
            sl_candidate, tp_candidate, _ = self.risk_manager.compute_sl_tp(
                action=action,
                entry_price=current_price,
                atr=atr
            )

        # 8. Pre-Trade Filter against Asset's Learned Rules
        rule_passed, rule_reason = self.pre_trade_filter.evaluate_proposal(
            action=action,
            entry_price=current_price,
            sl_price=sl_candidate,
            ema_200=ema_200,
            atr=atr,
            signal_type=signal.get("signal_type")
        )

        logger.info(
            f"[2. คิดวิเคราะห์จริง / RULES-CHECK] {self.symbol} ตรวจสอบกฎความปลอดภัย (Pre-Trade Filter): "
            f"{'✅ ผ่านเงื่อนไข' if rule_passed else f'❌ ติดกฎข้อห้าม: ' + rule_reason}"
        )

        if not rule_passed:
            logger.warning(f"{prefix} PREVENTED MISTAKE by {self.symbol} learned rules: {rule_reason}")
            return {
                "symbol": self.symbol,
                "asset": self.asset_name,
                "iteration": self.iteration_count,
                "status": "VETOED_BY_LEARNED_RULE",
                "reason": rule_reason,
                "session_summary": summary
            }

        # 8b. Machine Learning Meta-Labeling Confidence Gate
        if getattr(config, "ml_filter_enabled", True):
            is_cadence = (signal.get("signal_type") == "CADENCE_PACER")
            default_thresh = getattr(config, "ml_confidence_threshold", 0.75)
            ml_threshold = 0.75 if is_cadence else default_thresh
            ml_passed, ml_conf, ml_details = self.ml_filter.evaluate_proposal(
                signal=signal,
                df_window=df_main,
                asset_symbol=self.symbol,
                custom_threshold=ml_threshold
            )
            self.last_ml_confidence = float(ml_conf)
            logger.info(
                f"[2. คิดวิเคราะห์จริง / ML-GATE] {self.symbol} ML Win Probability: {ml_conf:.1%} "
                f"(Threshold: {ml_threshold:.1%}) -> {'✅ ผ่านเงื่อนไข (PASS)' if ml_passed else '❌ ต่ำกว่าเกณฑ์ความมั่นใจ (VETOED)'}"
            )
            if not ml_passed:
                return {
                    "symbol": self.symbol,
                    "asset": self.asset_name,
                    "iteration": self.iteration_count,
                    "status": "VETOED_BY_ML_CONFIDENCE",
                    "reason": f"ML Confidence {ml_conf:.1%} below threshold {ml_threshold:.1%}",
                    "session_summary": summary
                }

        # 9. Risk Sizing & Order Validation
        news_extra_multiplier = config.daily_target_derisk_factor if news_status["derisk"] else 1.0
        news_extra_multiplier *= self._go_arena_risk_multiplier(signal)
        is_valid, risk_reason, lot_size = self.risk_manager.validate_trade_proposal(
            action=action,
            entry_price=current_price,
            sl_price=sl_candidate,
            tp_price=tp_candidate,
            equity=current_equity,
            extra_multiplier=news_extra_multiplier
        )

        sl_dist = abs(current_price - sl_candidate)
        tp_dist = abs(tp_candidate - current_price)
        rr_ratio = tp_dist / max(sl_dist, 0.001)

        logger.info(
            f"[2. คิดวิเคราะห์จริง / RISK-SIZING] {self.symbol} คำนวณความเสี่ยงและขนาดสัญญา: "
            f"Lot Size = {lot_size} lots | Entry = ${current_price:,.2f} | SL = ${sl_candidate:,.2f} (เสี่ยง: ${sl_dist:,.2f}) "
            f"| TP = ${tp_candidate:,.2f} (เป้าหมาย: ${tp_dist:,.2f}) | R:R = 1:{rr_ratio:.1f} | ผลตรวจ: {risk_reason}"
        )

        if not is_valid:
            logger.warning(f"{prefix} Risk rejected trade: {risk_reason}")
            return {
                "symbol": self.symbol,
                "asset": self.asset_name,
                "iteration": self.iteration_count,
                "status": "RISK_REJECTED",
                "reason": risk_reason,
                "session_summary": summary
            }

        hard_spread = self._hard_spread_cap_block()
        if hard_spread:
            logger.info(f"{prefix} [SPREAD-CAP] {hard_spread['reason']}")
            hard_spread["session_summary"] = summary
            return hard_spread

        spread_block = self._spread_block(action, current_price, sl_candidate, tp_candidate, news_status.get("reason", ""))
        if spread_block:
            logger.info(f"{prefix} [SPREAD-GATE] {spread_block['reason']}")
            spread_block["session_summary"] = summary
            return spread_block

        # 10. Execute Order via Broker
        logger.info(
            f"[3. สั่งซื้อจริง / REAL-ORDER-DISPATCH] {self.symbol} กำลังส่งคำสั่ง {action} {lot_size} lots "
            f"ไปยังโบรกเกอร์ (SL: ${sl_candidate:,.2f}, TP: ${tp_candidate:,.2f})..."
        )
        try:
            order_res = self.broker.open_order(
                symbol=self.symbol,
                order_type=action,
                lots=lot_size,
                sl=sl_candidate,
                tp=tp_candidate,
                comment=f"{self.symbol}_{self.strategy_name[:8]}",
                magic=self.magic
            )
        except Exception as e:
            self.last_entry_time = datetime.now()
            logger.error(
                f"[3. สั่งซื้อจริง / ORDER-FAILED] {self.symbol} ส่งคำสั่งล้มเหลว: {type(e).__name__}: {e}"
            )
            return {
                "symbol": self.symbol,
                "asset": self.asset_name,
                "iteration": self.iteration_count,
                "status": "BROKER_ERROR",
                "reason": f"{type(e).__name__}: {e}",
                "session_summary": summary
            }

        if order_res.get("confirmed") is False:
            self.last_entry_time = datetime.now()
            logger.warning(
                f"{prefix} ORDER UNCONFIRMED: {action} {lot_size} lots {self.symbol} "
                f"queued as {order_res.get('command_id')} but the EA did not confirm. "
                f"Is the EA attached to a chart and WebRequest allowed?"
            )
            return {
                "symbol": self.symbol,
                "asset": self.asset_name,
                "iteration": self.iteration_count,
                "status": "ORDER_UNCONFIRMED",
                "action": action,
                "order": order_res,
                "strategy": self.strategy_name,
                "session_summary": summary
            }

        ticket = order_res.get("ticket")
        self.last_entry_time = datetime.now()
        self._append_entry_log(
            ticket=ticket,
            action=action,
            entry=current_price,
            sl=sl_candidate,
            tp=tp_candidate,
            reason=reason,
            signal_type=signal.get("signal_type", ""),
            news_reason=news_status.get("reason", ""),
            atr=atr,
            ema_20=ema_20,
            ema_200=ema_200 if ema_200_valid else None,
            htf_ema_200=htf_ema_200 if htf_ema_200_valid else None,
            rsi=rsi,
        )
        logger.info(
            f"[3. สั่งซื้อจริง / REAL-ORDER-FILLED] {self.symbol} โบรกเกอร์ยืนยันคำสั่งสำเร็จ! "
            f"Ticket: #{ticket} | {action} {lot_size} lots @ ${current_price:,.2f} "
            f"(SL: ${sl_candidate:,.2f}, TP: ${tp_candidate:,.2f})"
        )
        return {
            "symbol": self.symbol,
            "asset": self.asset_name,
            "iteration": self.iteration_count,
            "status": "ORDER_PLACED",
            "action": action,
            "order": order_res,
            "strategy": self.strategy_name,
            "session_summary": summary
        }
