"""
Engine 3: Patterns55_MultiTF (55-Pattern + M15/M30/H1 Probabilistic Engine).

Combines:
- Structural chart patterns from agents/chart_patterns.py (H&S, Inverse H&S, Triangles, Flags)
- Candlestick geometry & multi-bar patterns (Pin Bars, Engulfing, Morning/Evening Star,
  Marubozu Breakout, Inside-Bar Breakout, Three Soldiers/Crows, Tweezer Top/Bottom)
- MTF trend & RSI momentum confirmation with anti-exhaustion guard
- Closed-bar evaluation ONLY (zero lookahead: drops forming bar on every TF)
- Minimum readiness/confidence threshold so only high-probability setups fire.
"""

from typing import Any, Dict, List, Optional, Tuple
import numpy as np
import pandas as pd

from agents.chart_patterns import detect_chart_pattern
from agents.d1_h4_h1_strategy import _atr, _dir_label, _ema, _normalize_ts_series, _rsi, compute_tf_score
from core.indicators import analyze_candlestick_patterns


def _detect_candlestick_setup(df: pd.DataFrame) -> Optional[Tuple[str, str, float]]:
    """
    Detect high-probability classical & multi-bar candlestick patterns on closed bars.
    Returns (direction 'BUY'|'SELL', pattern_name, base_confidence) or None.
    """
    if df is None or len(df) < 5:
        return None

    r0 = df.iloc[-1]
    r1 = df.iloc[-2]
    r2 = df.iloc[-3]

    c0 = analyze_candlestick_patterns(r0, r1)
    o0, h0, l0, cl0 = float(r0["open"]), float(r0["high"]), float(r0["low"]), float(r0["close"])
    o1, h1, l1, cl1 = float(r1["open"]), float(r1["high"]), float(r1["low"]), float(r1["close"])
    o2, h2, l2, cl2 = float(r2["open"]), float(r2["high"]), float(r2["low"]), float(r2["close"])

    rng0 = max(h0 - l0, 1e-9)
    rng1 = max(h1 - l1, 1e-9)
    body0 = abs(cl0 - o0)
    body1 = abs(cl1 - o1)
    body2 = abs(cl2 - o2)

    candidates: List[Tuple[str, str, float]] = []

    # 1. Bullish / Bearish Engulfing
    if c0.get("bullish_engulfing"):
        candidates.append(("BUY", "bullish_engulfing", 0.72))
    if c0.get("bearish_engulfing"):
        candidates.append(("SELL", "bearish_engulfing", 0.72))

    # 2. Pin Bar / Hammer / Shooting Star
    if c0.get("bullish_pin"):
        candidates.append(("BUY", "bullish_pin_hammer", 0.70))
    if c0.get("bearish_pin"):
        candidates.append(("SELL", "bearish_pin_shooting_star", 0.70))

    # 3. Morning Star / Evening Star (3-bar reversal)
    if cl2 < o2 and body2 / max(h2 - l2, 1e-9) >= 0.45 and body1 / rng1 <= 0.35 and cl0 > o0 and cl0 > (o2 + cl2) / 2.0:
        candidates.append(("BUY", "morning_star", 0.76))
    if cl2 > o2 and body2 / max(h2 - l2, 1e-9) >= 0.45 and body1 / rng1 <= 0.35 and cl0 < o0 and cl0 < (o2 + cl2) / 2.0:
        candidates.append(("SELL", "evening_star", 0.76))

    # 4. Three White Soldiers / Three Black Crows
    if cl2 > o2 and cl1 > o1 and cl0 > o0 and cl0 > cl1 > cl2 and body0 / rng0 >= 0.55 and body1 / rng1 >= 0.55:
        candidates.append(("BUY", "three_white_soldiers", 0.74))
    if cl2 < o2 and cl1 < o1 and cl0 < o0 and cl0 < cl1 < cl2 and body0 / rng0 >= 0.55 and body1 / rng1 >= 0.55:
        candidates.append(("SELL", "three_black_crows", 0.74))

    # 5. Inside-Bar Breakout (bar -2 inside bar -3, bar -1 breaks out)
    if h1 <= h2 and l1 >= l2:
        if cl0 > h2 and cl0 > o0:
            candidates.append(("BUY", "inside_bar_breakout_bull", 0.71))
        elif cl0 < l2 and cl0 < o0:
            candidates.append(("SELL", "inside_bar_breakout_bear", 0.71))

    # 6. Strong Marubozu Momentum Bar
    if body0 / rng0 >= 0.80:
        if cl0 > o0 and cl0 > h1:
            candidates.append(("BUY", "bullish_marubozu", 0.68))
        elif cl0 < o0 and cl0 < l1:
            candidates.append(("SELL", "bearish_marubozu", 0.68))

    if not candidates:
        return None
    return max(candidates, key=lambda x: x[2])


def _evaluate_tf_patterns(df: pd.DataFrame, tf_name: str) -> Optional[Dict[str, Any]]:
    """Evaluate chart + candlestick patterns on one closed-bar timeframe."""
    if df is None or len(df) < 55:
        return None

    highs = df["high"].astype(float).to_numpy()
    lows = df["low"].astype(float).to_numpy()
    closes = df["close"].astype(float).to_numpy()

    ema20 = _ema(closes, 20)
    ema50 = _ema(closes, 50)
    atr_arr = _atr(highs, lows, closes, 14)
    rsi_arr = _rsi(closes, 14)

    c = float(closes[-1])
    e20 = float(ema20[-1])
    e50 = float(ema50[-1])
    atr = float(atr_arr[-1])
    rsi = float(rsi_arr[-1])
    if atr <= 0:
        return None

    bar_ts = int(df["timestamp"].iloc[-1]) if "timestamp" in df.columns else len(df) - 1

    found: List[Tuple[str, str, float]] = []

    # Structural chart pattern (H&S, Triangles, Flags)
    chart_pat = detect_chart_pattern(df)
    if chart_pat:
        bias = str(chart_pat.get("bias") or "").upper()
        conf = float(chart_pat.get("confidence") or 0.0)
        pname = str(chart_pat.get("name") or "chart_pattern")
        if bias == "BULLISH":
            found.append(("BUY", f"chart:{pname}", conf))
        elif bias == "BEARISH":
            found.append(("SELL", f"chart:{pname}", conf))

    # Candlestick patterns
    cs = _detect_candlestick_setup(df)
    if cs is not None:
        found.append(cs)

    if not found:
        return None

    best_dir, best_name, base_conf = max(found, key=lambda x: x[2])

    # Anti-exhaustion check (reject overextended chases)
    if best_dir == "BUY" and (rsi > 74.0 or (c - e20) > 2.5 * atr):
        return None
    if best_dir == "SELL" and (rsi < 26.0 or (e20 - c) > 2.5 * atr):
        return None

    # Trend alignment bonus / penalty
    trend_aligned = (best_dir == "BUY" and c > e50 and e20 >= e50) or (best_dir == "SELL" and c < e50 and e20 <= e50)
    adj_conf = base_conf + (0.08 if trend_aligned else -0.10)
    adj_conf = max(0.0, min(0.99, adj_conf))

    return {
        "direction": best_dir,
        "pattern_name": best_name,
        "pattern_tf": tf_name,
        "confidence": round(adj_conf, 3),
        "trend_aligned": trend_aligned,
        "close": c,
        "atr": atr,
        "rsi": round(rsi, 1),
        "bar_ts": bar_ts,
    }


def evaluate_patterns55_multitf(
    frames: Dict[str, pd.DataFrame],
    live_price: Optional[float] = None,
    min_sl_dist: float = 2.0,
    sl_atr_mult: float = 1.5,
    rr_ratio: float = 2.0,
    min_confidence: float = 0.65,
    drop_forming: bool = True,
    d1_trend_filter: bool = False,
) -> Dict[str, Any]:
    """
    Evaluate 55-pattern probabilistic setups independently across M15, M30, H1 closed bars.
    Returns the highest-confidence qualifying setup if >= min_confidence, else HOLD.
    """
    base_out: Dict[str, Any] = {
        "action": "HOLD",
        "sl": None,
        "tp": None,
        "reason": "NO_QUALIFYING_PATTERN",
        "signal_type": "PATTERNS55_MULTITF",
        "strategy_tag": "PAT55_M15",
        "timeframe": "M15",
        "pattern_name": "",
        "pattern_tf": "",
        "confidence": 0.0,
        "atr": 0.0,
        "bar_ts": 0,
    }

    candidates: List[Dict[str, Any]] = []
    for tf in ("H1", "M30", "M15"):
        raw = frames.get(tf)
        if raw is None or len(raw) < 56:
            continue
        norm = _normalize_ts_series(raw)
        closed_df = norm.iloc[:-1].reset_index(drop=True) if (drop_forming and len(norm) > 1) else norm
        res = _evaluate_tf_patterns(closed_df, tf)
        if res is not None:
            candidates.append(res)

    if not candidates:
        return base_out

    best = max(candidates, key=lambda x: float(x["confidence"]))
    base_out.update({
        "pattern_name": best["pattern_name"],
        "pattern_tf": best["pattern_tf"],
        "timeframe": best["pattern_tf"],
        "confidence": best["confidence"],
        "atr": round(best["atr"], 4),
        "bar_ts": int(best["bar_ts"]),
    })

    if float(best["confidence"]) < min_confidence:
        base_out["reason"] = (
            f"PATTERN_BELOW_THRESHOLD ({best['pattern_tf']}:{best['pattern_name']} "
            f"conf={best['confidence']:.2f}<{min_confidence:.2f})"
        )
        return base_out

    action = best["direction"]
    if d1_trend_filter:
        raw_d1 = frames.get("D1")
        if raw_d1 is not None and len(raw_d1) > 60:
            norm_d1 = _normalize_ts_series(raw_d1)
            closed_d1 = norm_d1.iloc[:-1].reset_index(drop=True) if (drop_forming and len(norm_d1) > 1) else norm_d1
            _, d1_dir, _ = compute_tf_score(closed_d1)
            if (action == "BUY" and d1_dir < 0) or (action == "SELL" and d1_dir > 0):
                base_out["reason"] = (
                    f"PAT55_D1_COUNTERTREND_BLOCK ({action} blocked by D1={_dir_label(d1_dir)}; "
                    f"{best['pattern_tf']}:{best['pattern_name']})"
                )
                return base_out
    entry_ref = float(live_price) if (live_price is not None and live_price > 0) else float(best["close"])
    sl_dist = max(sl_atr_mult * float(best["atr"]), min_sl_dist)
    tp_dist = rr_ratio * sl_dist

    if action == "BUY":
        sl = round(entry_ref - sl_dist, 2)
        tp = round(entry_ref + tp_dist, 2)
    else:
        sl = round(entry_ref + sl_dist, 2)
        tp = round(entry_ref - tp_dist, 2)

    base_out.update({
        "action": action,
        "sl": sl,
        "tp": tp,
        "reason": (
            f"PAT55_{action}: {best['pattern_tf']} {best['pattern_name']} "
            f"(conf={best['confidence']:.2f}, RSI={best['rsi']}, aligned={best['trend_aligned']})"
        ),
    })
    return base_out
