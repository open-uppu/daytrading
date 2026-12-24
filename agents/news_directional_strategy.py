"""
Engine 4: NewsEvent_Directional (NEWS_DIR) — Independent Directional News Entry Engine.

Reads live news/macro context from x_radar_signal.json:
- Hawkish / Rate Hike / Hot Inflation -> SELL bias for Gold (XAU) & Bitcoin (BTC)
- Dovish / Rate Cut / Cool Inflation / Easing -> BUY bias for Gold & BTC
- Geopolitical Safe-Haven Shock (war, missile, crisis, sanctions) -> BUY Gold, SELL BTC
- Scheduled High-Impact Event without surprise direction yet -> post-release closed M15
  breakout confirmation (> 1.2 * ATR14 breaking prior 6-bar range)

Safety Guards:
- Normal spread required (if spread > spread_cap_multiplier * normal_spread -> HOLD)
- Closed M15 bar must confirm the classified news direction (opposing candle -> HOLD)
- SL = max(1.5 * ATR14_M15, min_sl_dist), TP = 2.0 * SL_dist (2R)
"""

from typing import Any, Dict, Optional, Tuple
import numpy as np
import pandas as pd

from agents.d1_h4_h1_strategy import _atr, _normalize_ts_series

_HAWKISH_KEYWORDS = (
    "rate hike",
    "lifts rates",
    "lift rates",
    "raises rates",
    "raise rates",
    "raised rates",
    "hike",
    "hikes rates",
    "hawkish",
    "tightening",
    "higher than expected",
    "hot inflation",
    "upside surprise",
    "inflation surges",
    "inflation jumps",
    "boj raises",
    "boj lifts",
    "fed raises",
)

_DOVISH_KEYWORDS = (
    "rate cut",
    "cuts rates",
    "cut rates",
    "lowers rates",
    "dovish",
    "easing",
    "lower than expected",
    "cool inflation",
    "cooling inflation",
    "inflation falls",
    "inflation cools",
    "stimulus",
    "quantitative easing",
    "liquidity injection",
)

_GEOPOLITICAL_KEYWORDS = (
    "war",
    "missile",
    "escalation",
    "sanctions",
    "crisis",
    "airstrike",
    "invasion",
    "military strike",
    "geopolitical shock",
)

_SCHEDULED_EVENT_KEYWORDS = (
    "core pce",
    "pce price",
    "cpi",
    "nonfarm",
    "non-farm",
    "nfp",
    "fomc",
    "payroll",
    "gdp",
    "interest rate decision",
    "boj",
    "ecb",
    "fed decision",
    "ppi",
    "retail sales",
    "unemployment",
)


def classify_news_bias(
    symbol: str,
    headline: str,
    reason: str = "",
    status: str = "",
    severity: str = "",
) -> Tuple[str, str]:
    """
    Deterministic macro-to-direction classifier.
    Returns (bias, category) where bias in {'BUY', 'SELL', 'BREAKOUT_WAIT', 'NONE'}.
    """
    text = f"{headline or ''} {reason or ''}".strip().lower()
    sym_upper = str(symbol or "").upper()
    is_gold = "XAU" in sym_upper or "GOLD" in sym_upper
    is_btc = "BTC" in sym_upper

    if not text:
        return ("NONE", "NO_ACTIVE_NEWS")

    # 1. Geopolitical safe-haven shock
    if any(kw in text for kw in _GEOPOLITICAL_KEYWORDS):
        if is_gold:
            return ("BUY", "GEOPOLITICAL_SAFE_HAVEN")
        if is_btc:
            return ("SELL", "GEOPOLITICAL_RISK_OFF")
        return ("NONE", "GEOPOLITICAL_UNMAPPED")

    # 2. Hawkish / Rate Hike / Hot Inflation -> SELL Gold & BTC
    if any(kw in text for kw in _HAWKISH_KEYWORDS):
        return ("SELL", "HAWKISH_TIGHTENING")

    # 3. Dovish / Rate Cut / Cool Inflation -> BUY Gold & BTC
    if any(kw in text for kw in _DOVISH_KEYWORDS):
        return ("BUY", "DOVISH_EASING")

    # 4. Scheduled high-impact calendar event without surprise direction yet
    st = str(status or "").strip().lower()
    sev = str(severity or "").strip().lower()
    if (st == "pause" or sev in {"high", "critical"}) and any(kw in text for kw in _SCHEDULED_EVENT_KEYWORDS):
        return ("BREAKOUT_WAIT", "SCHEDULED_EVENT")

    return ("NONE", "NEUTRAL_OR_UNCLASSIFIED")


def evaluate_news_directional(
    symbol: str,
    df_m15: Optional[pd.DataFrame],
    radar_pair_state: Optional[Dict[str, Any]],
    spread: Optional[float] = None,
    normal_spread: Optional[float] = None,
    spread_cap_multiplier: float = 2.5,
    live_price: Optional[float] = None,
    min_sl_dist: float = 2.0,
    sl_atr_mult: float = 1.5,
    rr_ratio: float = 2.0,
    drop_forming: bool = True,
) -> Dict[str, Any]:
    """
    Evaluate Engine 4 (NEWS_DIR) on closed M15 bars + fresh x_radar_signal.json pair state.
    """
    state = radar_pair_state if isinstance(radar_pair_state, dict) else {}
    headline = str(state.get("headline") or "").strip()
    radar_reason = str(state.get("reason") or "").strip()
    status = str(state.get("status") or "normal").strip().lower()
    severity = str(state.get("severity") or "none").strip().lower()

    bias, category = classify_news_bias(
        symbol=symbol,
        headline=headline,
        reason=radar_reason,
        status=status,
        severity=severity,
    )

    base_out: Dict[str, Any] = {
        "action": "HOLD",
        "sl": None,
        "tp": None,
        "reason": "NO_DIRECTIONAL_NEWS",
        "signal_type": "NEWS_DIRECTIONAL",
        "strategy_tag": "NEWS_DIR",
        "timeframe": "M15",
        "news_bias": bias,
        "news_category": category,
        "headline": headline or radar_reason,
        "m15_atr": 0.0,
        "bar_ts": 0,
    }

    if bias == "NONE":
        return base_out

    # Spread safety check (CRITICAL: never fire into a 5x widened spread)
    if (
        spread is not None
        and normal_spread is not None
        and normal_spread > 0
        and float(spread) > float(normal_spread) * float(spread_cap_multiplier)
    ):
        base_out["reason"] = (
            f"SPREAD_TOO_WIDE (spread={float(spread):.3f} > "
            f"{float(spread_cap_multiplier):.1f}x normal={float(normal_spread):.3f})"
        )
        return base_out

    if df_m15 is None or len(df_m15) < 21:
        base_out["reason"] = "INSUFFICIENT_M15_BARS"
        return base_out

    norm = _normalize_ts_series(df_m15)
    closed = norm.iloc[:-1].reset_index(drop=True) if (drop_forming and len(norm) > 1) else norm
    if len(closed) < 20:
        base_out["reason"] = "INSUFFICIENT_CLOSED_M15_BARS"
        return base_out

    opens = closed["open"].astype(float).to_numpy()
    highs = closed["high"].astype(float).to_numpy()
    lows = closed["low"].astype(float).to_numpy()
    closes = closed["close"].astype(float).to_numpy()
    atr_arr = _atr(highs, lows, closes, 14)

    i = len(closed) - 1
    o = float(opens[i])
    h = float(highs[i])
    l = float(lows[i])
    c = float(closes[i])
    atr = float(atr_arr[i])
    bar_ts = int(closed["timestamp"].iloc[i]) if "timestamp" in closed.columns else i

    base_out.update({"m15_atr": round(atr, 4), "bar_ts": bar_ts})

    if atr <= 0:
        base_out["reason"] = "INVALID_M15_ATR"
        return base_out

    confirmed_action = "HOLD"
    if bias == "BUY":
        if c > o:
            confirmed_action = "BUY"
        else:
            base_out["reason"] = f"OPPOSING_PRICE_ACTION (news=BUY, closed_M15 bearish {o:.2f}->{c:.2f})"
            return base_out
    elif bias == "SELL":
        if c < o:
            confirmed_action = "SELL"
        else:
            base_out["reason"] = f"OPPOSING_PRICE_ACTION (news=SELL, closed_M15 bullish {o:.2f}->{c:.2f})"
            return base_out
    elif bias == "BREAKOUT_WAIT":
        pre_hi = float(np.max(highs[i - 6 : i]))
        pre_lo = float(np.min(lows[i - 6 : i]))
        bar_range = h - l
        if bar_range > 1.2 * atr:
            if c > pre_hi and c > o:
                confirmed_action = "BUY"
            elif c < pre_lo and c < o:
                confirmed_action = "SELL"
            else:
                base_out["reason"] = "SCHEDULED_EVENT_NO_BREAKOUT"
                return base_out
        else:
            base_out["reason"] = f"SCHEDULED_EVENT_WEAK_EXPANSION (range={bar_range:.2f}<=1.2xATR={1.2*atr:.2f})"
            return base_out

    entry_ref = float(live_price) if (live_price is not None and live_price > 0) else c
    sl_dist = max(sl_atr_mult * atr, min_sl_dist)
    tp_dist = rr_ratio * sl_dist

    if confirmed_action == "BUY":
        sl = round(entry_ref - sl_dist, 2)
        tp = round(entry_ref + tp_dist, 2)
    else:
        sl = round(entry_ref + sl_dist, 2)
        tp = round(entry_ref - tp_dist, 2)

    base_out.update({
        "action": confirmed_action,
        "sl": sl,
        "tp": tp,
        "reason": f"NEWS_DIR_{confirmed_action}: [{category}] {(headline or radar_reason)[:90]} (M15 confirmed)",
    })
    return base_out
