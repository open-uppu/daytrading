"""Anti-Exhaustion / Late-Entry Guard (GB-124).

Prevents selling (buying) after an extended intraday move when price is already
sitting at the bottom (top) of its recent range without a pullback toward EMA20,
and applies a stricter extension/RSI check to Go Arena breakout promotions that
happen while mtf_cross is still missing.

Pure functions only: no broker calls, no state. Returns None when the entry is
allowed, otherwise a human-readable reason that starts with [ANTI-EXHAUSTION].
Fails open (returns None) on missing/invalid data so a data glitch never halts
the bot.
"""

from __future__ import annotations

import math
from typing import Any, Dict, Optional

import pandas as pd

from config import config

TAG = "[ANTI-EXHAUSTION]"


def _cfg_bool(name: str, default: bool) -> bool:
    value = getattr(config, name, default)
    if isinstance(value, str):
        return value.strip().lower() not in {"0", "false", "no", "off", ""}
    return bool(value)


def _cfg_float(name: str, default: float) -> float:
    try:
        value = float(getattr(config, name, default))
    except (TypeError, ValueError):
        return default
    return value if math.isfinite(value) else default


def _num(value: Any) -> Optional[float]:
    try:
        out = float(value)
    except (TypeError, ValueError):
        return None
    return out if math.isfinite(out) else None


def is_enabled() -> bool:
    return _cfg_bool("anti_exhaustion_enabled", True)


def lookback_range(df: pd.DataFrame, lookback: int) -> Optional[Dict[str, float]]:
    """High/low of the last `lookback` bars of df (the current forming bar included)."""
    if df is None or len(df) == 0 or "high" not in df.columns or "low" not in df.columns:
        return None
    window = df.iloc[-max(int(lookback), 1):]
    hi = _num(window["high"].max())
    lo = _num(window["low"].min())
    if hi is None or lo is None or hi <= lo:
        return None
    return {"high": hi, "low": lo, "bars": int(len(window))}


def extended_move_block_reason(
    action: str,
    df: pd.DataFrame,
    price: float,
    ema_20: float,
    atr: float,
) -> Optional[str]:
    """Rule 1: extended intraday move + price parked at the range extreme without a pullback."""
    if action not in ("BUY", "SELL"):
        return None
    price_v, ema_v, atr_v = _num(price), _num(ema_20), _num(atr)
    if price_v is None or ema_v is None or atr_v is None or atr_v <= 0:
        return None
    lookback = int(_cfg_float("exhaustion_lookback_bars", 32))
    max_move = _cfg_float("exhaustion_max_atr_move", 4.0)
    extreme = _cfg_float("exhaustion_extreme_pct", 0.20)
    pullback = _cfg_float("exhaustion_pullback_atr", 0.60)
    if max_move <= 0:
        return None
    rng = lookback_range(df, lookback)
    if rng is None:
        return None
    hi, lo, bars = rng["high"], rng["low"], int(rng["bars"])
    hours = bars * 0.25
    pos = (price_v - lo) / (hi - lo)  # 0 = at lookback low, 1 = at lookback high
    ema_dist = abs(price_v - ema_v) / atr_v
    pulled_back = ema_dist <= pullback

    if action == "SELL":
        drop_atr = (hi - price_v) / atr_v
        if drop_atr >= max_move and pos <= extreme and not pulled_back:
            return (
                f"{TAG} late SELL blocked / บล็อก SELL ปลายเทรนด์: price fell {drop_atr:.2f} ATR "
                f"from {bars}-bar ({hours:.0f}h) high {hi:,.2f} (limit {max_move:.1f} ATR), sits at "
                f"{pos:.0%} of the range (bottom {extreme:.0%}), {ema_dist:.2f} ATR below EMA20 "
                f"(no pullback toward EMA20; pullback <= {pullback:.2f} ATR)"
            )
    else:
        rise_atr = (price_v - lo) / atr_v
        if rise_atr >= max_move and pos >= 1.0 - extreme and not pulled_back:
            return (
                f"{TAG} late BUY blocked / บล็อก BUY ปลายเทรนด์: price rallied {rise_atr:.2f} ATR "
                f"from {bars}-bar ({hours:.0f}h) low {lo:,.2f} (limit {max_move:.1f} ATR), sits at "
                f"{pos:.0%} of the range (top {extreme:.0%}), {ema_dist:.2f} ATR above EMA20 "
                f"(no pullback toward EMA20; pullback <= {pullback:.2f} ATR)"
            )
    return None


def go_arena_extension_block_reason(
    action: str,
    price: float,
    ema_20: float,
    atr: float,
    rsi: float,
) -> Optional[str]:
    """Rule 2: Go Arena promotion (5/6 missing mtf_cross) must be a fresh breakout, not a late chase."""
    if action not in ("BUY", "SELL"):
        return None
    price_v, ema_v, atr_v = _num(price), _num(ema_20), _num(atr)
    rsi_v = _num(rsi)
    max_ext = _cfg_float("exhaustion_arena_max_extension_atr", 1.5)
    sell_rsi_min = _cfg_float("exhaustion_arena_sell_rsi_min", 32.0)
    buy_rsi_max = _cfg_float("exhaustion_arena_buy_rsi_max", 68.0)

    if price_v is not None and ema_v is not None and atr_v is not None and atr_v > 0 and max_ext > 0:
        dist = (price_v - ema_v) / atr_v
        if action == "SELL" and -dist > max_ext:
            return (
                f"{TAG} late Go Arena SELL blocked / บล็อก Go Arena SELL ที่ไล่ราคา: price is "
                f"{-dist:.2f} ATR below EMA20 (limit {max_ext:.1f} ATR, mtf_cross missing)"
            )
        if action == "BUY" and dist > max_ext:
            return (
                f"{TAG} late Go Arena BUY blocked / บล็อก Go Arena BUY ที่ไล่ราคา: price is "
                f"{dist:.2f} ATR above EMA20 (limit {max_ext:.1f} ATR, mtf_cross missing)"
            )
    if rsi_v is not None:
        if action == "SELL" and rsi_v < sell_rsi_min:
            return (
                f"{TAG} late Go Arena SELL blocked / บล็อก Go Arena SELL ตอน oversold: RSI "
                f"{rsi_v:.1f} < {sell_rsi_min:.0f} (mtf_cross missing)"
            )
        if action == "BUY" and rsi_v > buy_rsi_max:
            return (
                f"{TAG} late Go Arena BUY blocked / บล็อก Go Arena BUY ตอน overbought: RSI "
                f"{rsi_v:.1f} > {buy_rsi_max:.0f} (mtf_cross missing)"
            )
    return None


def anti_exhaustion_block_reason(
    action: str,
    df: pd.DataFrame,
    price: float,
    ema_20: float,
    atr: float,
    rsi: float,
    go_arena_promoted: bool = False,
) -> Optional[str]:
    """Combined guard. None = allowed."""
    if not is_enabled() or action not in ("BUY", "SELL"):
        return None
    try:
        if go_arena_promoted:
            reason = go_arena_extension_block_reason(action, price, ema_20, atr, rsi)
            if reason:
                return reason
        return extended_move_block_reason(action, df, price, ema_20, atr)
    except Exception:
        return None
