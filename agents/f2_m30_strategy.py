"""
Engine 2: F2 M30 Donchian Breakout + H1/H4 Trend Alignment.

Exact Python port of sigF2 from gb133-freq/engine.go:
- Closed-bar evaluation ONLY (zero lookahead: drops forming bar on every TF).
- M30 20-bar Donchian breakout (strictly previous 20 completed bars, excluding current closed bar).
- M30 EMA20/EMA50 alignment on the breakout bar.
- H1 & H4 trend alignment: close > EMA50 and EMA20 > EMA50 (+1), mirror (-1).
- SL = max(1.5 * ATR14_M30, min_sl_dist), TP = 2.0 * SL_dist (2R).
"""

from typing import Any, Dict, Optional
import numpy as np
import pandas as pd

from agents.d1_h4_h1_strategy import _atr, _ema, _normalize_ts_series


def compute_f2_trend(df: Optional[pd.DataFrame], min_bars: int = 60) -> int:
    """
    Exact port of gb133-freq trend(s, j):
    +1 if close > EMA50 and EMA20 > EMA50,
    -1 if close < EMA50 and EMA20 < EMA50,
     0 otherwise (or insufficient bars).
    Expects closed bars only.
    """
    if df is None or len(df) <= min_bars:
        return 0
    closes = df["close"].astype(float).to_numpy()
    ema20 = _ema(closes, 20)
    ema50 = _ema(closes, 50)
    c = float(closes[-1])
    e20 = float(ema20[-1])
    e50 = float(ema50[-1])
    if c > e50 and e20 > e50:
        return 1
    if c < e50 and e20 < e50:
        return -1
    return 0


def _trend_label(d: int) -> str:
    return "BULL" if d > 0 else ("BEAR" if d < 0 else "FLAT")


def evaluate_f2_m30(
    frames: Dict[str, pd.DataFrame],
    live_price: Optional[float] = None,
    min_sl_dist: float = 2.0,
    sl_atr_mult: float = 1.5,
    rr_ratio: float = 2.0,
    donchian_bars: int = 20,
    drop_forming: bool = True,
) -> Dict[str, Any]:
    """Evaluate F2 M30 Donchian Breakout + H1/H4 trend alignment on closed bars."""
    closed: Dict[str, pd.DataFrame] = {}
    for tf in ("M30", "H1", "H4"):
        raw = frames.get(tf)
        if raw is None or len(raw) == 0:
            closed[tf] = pd.DataFrame()
            continue
        norm = _normalize_ts_series(raw)
        closed[tf] = norm.iloc[:-1].reset_index(drop=True) if (drop_forming and len(norm) > 1) else norm

    m30 = closed["M30"]
    h1 = closed["H1"]
    h4 = closed["H4"]

    h1_trend = compute_f2_trend(h1, min_bars=60)
    h4_trend = compute_f2_trend(h4, min_bars=60)

    base_out: Dict[str, Any] = {
        "action": "HOLD",
        "sl": None,
        "tp": None,
        "reason": "NO_SIGNAL",
        "signal_type": "F2_M30_DONCHIAN",
        "strategy_tag": "F2_M30",
        "timeframe": "M30",
        "h1_trend": _trend_label(h1_trend),
        "h4_trend": _trend_label(h4_trend),
        "m30_close": 0.0,
        "donch_hi": 0.0,
        "donch_lo": 0.0,
        "m30_atr": 0.0,
        "bar_ts": 0,
    }

    min_m30 = max(61, donchian_bars + 2)
    if len(m30) < min_m30:
        base_out["reason"] = f"INSUFFICIENT_M30_BARS ({len(m30)}<{min_m30})"
        return base_out

    highs = m30["high"].astype(float).to_numpy()
    lows = m30["low"].astype(float).to_numpy()
    closes = m30["close"].astype(float).to_numpy()
    ema20 = _ema(closes, 20)
    ema50 = _ema(closes, 50)
    atr_arr = _atr(highs, lows, closes, 14)

    i = len(m30) - 1
    c = float(closes[i])
    e20 = float(ema20[i])
    e50 = float(ema50[i])
    atr = float(atr_arr[i])
    donch_hi = float(np.max(highs[i - donchian_bars : i]))
    donch_lo = float(np.min(lows[i - donchian_bars : i]))
    bar_ts = int(m30["timestamp"].iloc[i]) if "timestamp" in m30.columns else i

    base_out.update({
        "m30_close": round(c, 4),
        "donch_hi": round(donch_hi, 4),
        "donch_lo": round(donch_lo, 4),
        "m30_atr": round(atr, 4),
        "bar_ts": bar_ts,
    })

    if atr <= 0:
        base_out["reason"] = "INVALID_M30_ATR"
        return base_out

    if h1_trend == 0 or h4_trend == 0 or h1_trend != h4_trend:
        base_out["reason"] = f"HTF_NOT_ALIGNED (H1={_trend_label(h1_trend)} H4={_trend_label(h4_trend)})"
        return base_out

    entry_ref = float(live_price) if (live_price is not None and live_price > 0) else c
    sl_dist = max(sl_atr_mult * atr, min_sl_dist)
    tp_dist = rr_ratio * sl_dist

    if h1_trend > 0 and c > donch_hi and e20 > e50:
        sl = round(entry_ref - sl_dist, 2)
        tp = round(entry_ref + tp_dist, 2)
        base_out.update({
            "action": "BUY",
            "sl": sl,
            "tp": tp,
            "reason": f"F2_M30_BUY: close({c:.2f})>Donch20({donch_hi:.2f}) EMA20>EMA50 H1+H4=BULL",
        })
        return base_out

    if h1_trend < 0 and c < donch_lo and e20 < e50:
        sl = round(entry_ref + sl_dist, 2)
        tp = round(entry_ref - tp_dist, 2)
        base_out.update({
            "action": "SELL",
            "sl": sl,
            "tp": tp,
            "reason": f"F2_M30_SELL: close({c:.2f})<Donch20({donch_lo:.2f}) EMA20<EMA50 H1+H4=BEAR",
        })
        return base_out

    base_out["reason"] = (
        f"NO_M30_DONCHIAN_BREAK (close={c:.2f} range=[{donch_lo:.2f}..{donch_hi:.2f}] "
        f"H1={_trend_label(h1_trend)} H4={_trend_label(h4_trend)})"
    )
    return base_out
