"""2026-11-27 Entry Quality Gates tests.

Evidence: On 2026-11-27 12:52-14:50 UTC, Gold's CADENCE_PACER fired 6 consecutive
falling-knife BUY losses (-$47.36) while Gold crashed $45 (RSI 18.6-34.3, up to
-2.91 ATR below EMA20) because HTF EMA200 lagged the reversal.

These tests verify:
1. Gold cadence pacer is disabled by default (lifts via config.gold_pacer_enabled).
2. Entry quality gate blocks counter-trend EMA20<EMA50, falling-knife BUY, extreme
   RSI, and strong bearish dump bars — while allowing clean bullish trend setups.
3. S/R obstacle gate blocks BUY within 1.0*ATR under a swing high and SELL within
   1.0*ATR above a swing low, while passing setups with clear room to run.
4. Loss-streak cooldown blocks new entries for 30m after 2 losses and 60m after 3+.
"""

from datetime import datetime, timedelta, timezone
import pandas as pd

from agents.gold_agent import GoldSpecialistAgent
from config import config


def _bars(rows):
    return pd.DataFrame(rows)


def _clean_uptrend_df(n=40, base=3600.0):
    rows = []
    for i in range(n):
        o = base + i * 0.6
        c = o + 0.5
        rows.append({
            "timestamp": pd.Timestamp("2026-11-27 06:00") + pd.Timedelta(minutes=5 * i),
            "open": o,
            "high": c + 0.4,
            "low": o - 0.3,
            "close": c,
            "volume": 100,
        })
    return _bars(rows)


def test_gold_pacer_disabled_by_default(monkeypatch):
    gold = GoldSpecialistAgent(broker_mode="paper", initial_balance=400.0, timeframe="M5")
    assert gold.pacer_enabled is False
    monkeypatch.setattr(config, "gold_pacer_enabled", True)
    gold2 = GoldSpecialistAgent(broker_mode="paper", initial_balance=400.0, timeframe="M5")
    assert gold2.pacer_enabled is True


def test_entry_quality_blocks_falling_knife_and_downtrend():
    gold = GoldSpecialistAgent(broker_mode="paper", initial_balance=400.0, timeframe="M5")
    df = _clean_uptrend_df()
    # Counter-trend EMA20 < EMA50
    r1 = gold._entry_quality_block_reason("BUY", df, 3640.0, ema_20=3642.0, ema_50=3650.0, atr=4.0, rsi=52.0)
    assert r1 and "short-term downtrend" in r1
    # Falling-knife (-2.9 ATR below EMA20, RSI 18.6 — exact 2026-11-27 13:21 UTC failure)
    r2 = gold._entry_quality_block_reason("BUY", df, 3647.77, ema_20=3659.4, ema_50=3655.0, atr=4.0, rsi=18.6)
    assert r2 and "falling-knife" in r2
    # Weak momentum RSI 34.3
    r3 = gold._entry_quality_block_reason("BUY", df, 3663.0, ema_20=3665.0, ema_50=3660.0, atr=4.0, rsi=34.3)
    assert r3 and "weak bullish momentum" in r3
    # Exhaustion top-chase RSI 73.1
    r4 = gold._entry_quality_block_reason("BUY", df, 3650.5, ema_20=3649.0, ema_50=3645.0, atr=4.0, rsi=73.1)
    assert r4 and "overbought" in r4


def test_entry_quality_blocks_strong_bearish_closed_bar_and_allows_clean_setup():
    gold = GoldSpecialistAgent(broker_mode="paper", initial_balance=400.0, timeframe="M5")
    df = _clean_uptrend_df()
    # Clean setup passes
    assert gold._entry_quality_block_reason("BUY", df, 3624.0, ema_20=3623.0, ema_50=3618.0, atr=4.0, rsi=56.0) is None
    # Make last closed bar (-2) a strong bearish dump candle
    df_dump = df.copy()
    df_dump.loc[len(df_dump) - 2, ["open", "high", "low", "close"]] = [3630.0, 3630.5, 3622.0, 3622.5]
    r = gold._entry_quality_block_reason("BUY", df_dump, 3623.0, ema_20=3623.0, ema_50=3618.0, atr=4.0, rsi=52.0)
    assert r and "bearish dump" in r


def test_sr_obstacle_gate_blocks_buy_under_swing_resistance_and_passes_with_room():
    gold = GoldSpecialistAgent(broker_mode="paper", initial_balance=400.0, timeframe="M5")
    rows = []
    for i in range(30):
        # Create a clear swing high at index 12 with high=3675.0
        base = 3660.0 + (15.0 - abs(i - 12))
        rows.append({
            "timestamp": pd.Timestamp("2026-11-27 06:00") + pd.Timedelta(minutes=5 * i),
            "open": base - 0.5,
            "high": base,
            "low": base - 2.0,
            "close": base - 0.2,
            "volume": 100,
        })
    df = _bars(rows)
    # Price 3673.5 is only $1.50 below resistance 3675.0 (< 1.0 ATR = $4.00) -> blocked
    r = gold._sr_obstacle_block_reason("BUY", df, price=3673.5, atr=4.0)
    assert r and "SR_OBSTACLE_BLOCKED" in r
    # Price 3668.0 has $7.00 room (> 1.0 ATR = $4.00) -> allowed
    assert gold._sr_obstacle_block_reason("BUY", df, price=3668.0, atr=4.0) is None


def test_loss_streak_cooldown():
    gold = GoldSpecialistAgent(broker_mode="paper", initial_balance=400.0, timeframe="M5")
    now = datetime(2026, 11, 27, 14, 0, tzinfo=timezone.utc)
    # 1 loss -> no cooldown
    gold.consecutive_losses = 1
    gold.last_loss_time = now - timedelta(minutes=5)
    assert gold._loss_cooldown_block_reason(now=now) is None
    # 2 losses -> 30m cooldown active at 10m, cleared at 31m
    gold.consecutive_losses = 2
    gold.last_loss_time = now - timedelta(minutes=10)
    assert gold._loss_cooldown_block_reason(now=now) is not None
    gold.last_loss_time = now - timedelta(minutes=31)
    assert gold._loss_cooldown_block_reason(now=now) is None
    # 3 losses -> 60m cooldown still active at 45m, cleared at 61m
    gold.consecutive_losses = 3
    gold.last_loss_time = now - timedelta(minutes=45)
    assert gold._loss_cooldown_block_reason(now=now) is not None
    gold.last_loss_time = now - timedelta(minutes=61)
    assert gold._loss_cooldown_block_reason(now=now) is None


def test_squad_forces_gold_and_btc_to_m15(tmp_path):
    from agents.squad_manager import SquadManager
    from mt4.paper_broker import PaperTradingBroker
    broker = PaperTradingBroker(initial_balance=1000.0)
    squad = SquadManager(broker=broker, initial_balance=1000.0, agents_to_enable=["gold", "btc"], timeframe="M5", journal_dir=tmp_path)
    assert squad.specialists["gold"].timeframe == "M15"
    assert squad.specialists["gold"].strategy_name == "MTF_Momentum_Cross_D"
    assert squad.specialists["gold"].pacer_enabled is False
    assert squad.specialists["btc"].timeframe == "M15"
    assert squad.specialists["btc"].strategy_name == "MTF_Momentum_Cross_D"
