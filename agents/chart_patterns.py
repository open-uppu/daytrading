"""Read-only chart pattern detection for entry-readiness logging.

Detection never raises and never mutates the input frame. A miss returns None.
"""
from __future__ import annotations

import math
from typing import Any, Dict, List, Optional, Sequence, Tuple

import pandas as pd

MIN_BARS = 30
LOOKBACK = 120
PIVOT_WIDTH = 2

PATTERN_META = {
    "head_shoulders": ("หัวไหล่", "BEAR"),
    "inverse_head_shoulders": ("หัวไหล่กลับหัว", "BULL"),
    "bull_flag": ("ธงขาขึ้น", "BULL"),
    "bear_flag": ("ธงขาลง", "BEAR"),
    "ascending_triangle": ("สามเหลี่ยมขาขึ้น", "BULL"),
    "descending_triangle": ("สามเหลี่ยมขาลง", "BEAR"),
    "symmetrical_triangle": ("สามเหลี่ยมสมมาตร", "NEUTRAL"),
}


def format_pattern_tag(result: Optional[Dict[str, Any]]) -> str:
    try:
        if not isinstance(result, dict):
            return ""
        label = str(result.get("label_th") or "").strip()
        bias = str(result.get("bias") or "").strip()
        if not label or not bias:
            return ""
        return f"แพทเทิร์น: {label} ({bias})"
    except Exception:
        return ""


def detect_chart_pattern(df: Any) -> Optional[Dict[str, Any]]:
    try:
        framed = _prepare_ohlc(df)
        if framed is None:
            return None
        highs = framed["high"].tolist()
        lows = framed["low"].tolist()
        closes = framed["close"].tolist()
        swing_highs, swing_lows = _fractal_pivots(highs, lows, PIVOT_WIDTH)
        candidates: List[Dict[str, Any]] = []
        for detector in (
            lambda: _detect_head_shoulders(highs, lows, swing_highs, swing_lows, inverse=False),
            lambda: _detect_head_shoulders(highs, lows, swing_highs, swing_lows, inverse=True),
            lambda: _detect_triangle(highs, lows, swing_highs, swing_lows),
            lambda: _detect_flag(highs, lows, closes),
        ):
            found = detector()
            if found:
                candidates.append(found)
        if not candidates:
            return None
        best = max(candidates, key=lambda item: float(item.get("confidence") or 0.0))
        if float(best.get("confidence") or 0.0) < 0.55:
            return None
        return best
    except Exception:
        return None


def _prepare_ohlc(df: Any) -> Optional[pd.DataFrame]:
    if df is None or not isinstance(df, pd.DataFrame) or df.empty:
        return None
    columns = {str(col).strip().lower(): col for col in df.columns}
    needed = ("open", "high", "low", "close")
    if any(name not in columns for name in needed):
        return None
    framed = pd.DataFrame(
        {
            "open": pd.to_numeric(df[columns["open"]], errors="coerce"),
            "high": pd.to_numeric(df[columns["high"]], errors="coerce"),
            "low": pd.to_numeric(df[columns["low"]], errors="coerce"),
            "close": pd.to_numeric(df[columns["close"]], errors="coerce"),
        }
    )
    framed = framed.replace([math.inf, -math.inf], math.nan).dropna()
    if len(framed) < MIN_BARS:
        return None
    framed = framed.tail(LOOKBACK).reset_index(drop=True)
    if (framed["high"] < framed["low"]).any():
        return None
    return framed


def _fractal_pivots(
    highs: Sequence[float],
    lows: Sequence[float],
    width: int,
) -> Tuple[List[int], List[int]]:
    swing_highs: List[int] = []
    swing_lows: List[int] = []
    n = len(highs)
    for i in range(width, n - width):
        high_window = highs[i - width : i + width + 1]
        low_window = lows[i - width : i + width + 1]
        if highs[i] >= max(high_window) and highs[i] > max(highs[i - width : i]) and highs[i] >= max(highs[i + 1 : i + width + 1]):
            swing_highs.append(i)
        if lows[i] <= min(low_window) and lows[i] < min(lows[i - width : i]) and lows[i] <= min(lows[i + 1 : i + width + 1]):
            swing_lows.append(i)
    return swing_highs, swing_lows


def _result(name: str, confidence: float) -> Dict[str, Any]:
    label, bias = PATTERN_META[name]
    return {
        "name": name,
        "label_th": label,
        "bias": bias,
        "confidence": round(max(0.0, min(1.0, float(confidence))), 3),
    }


def _mean(values: Sequence[float]) -> float:
    return sum(values) / float(len(values))


def _spread(values: Sequence[float]) -> float:
    return max(values) - min(values)


def _rel_close(a: float, b: float, scale: float, tol: float) -> bool:
    denom = max(abs(scale), 1e-9)
    return abs(a - b) / denom <= tol


def _detect_head_shoulders(
    highs: Sequence[float],
    lows: Sequence[float],
    swing_highs: Sequence[int],
    swing_lows: Sequence[int],
    inverse: bool,
) -> Optional[Dict[str, Any]]:
    peaks = list(swing_lows if inverse else swing_highs)
    troughs = list(swing_highs if inverse else swing_lows)
    series = lows if inverse else highs
    if len(peaks) < 3 or len(troughs) < 2:
        return None
    left_i, head_i, right_i = peaks[-3], peaks[-2], peaks[-1]
    left, head, right = series[left_i], series[head_i], series[right_i]
    if inverse:
        if not (head < left and head < right):
            return None
    else:
        if not (head > left and head > right):
            return None
    between_left = [idx for idx in troughs if left_i < idx < head_i]
    between_right = [idx for idx in troughs if head_i < idx < right_i]
    if not between_left or not between_right:
        return None
    neck_a = (highs if inverse else lows)[between_left[-1]]
    neck_b = (highs if inverse else lows)[between_right[0]]
    neck = _mean([neck_a, neck_b])
    head_height = abs(head - neck)
    if head_height <= 0:
        return None
    shoulder_gap = abs(left - right)
    if shoulder_gap / head_height > 0.45:
        return None
    if abs(left - neck) / head_height < 0.25 or abs(right - neck) / head_height < 0.25:
        return None
    if abs(neck_a - neck_b) / head_height > 0.45:
        return None
    prominence = min(abs(head - left), abs(head - right)) / head_height
    symmetry = 1.0 - min(1.0, shoulder_gap / head_height)
    confidence = 0.55 + 0.25 * min(1.0, prominence) + 0.20 * symmetry
    name = "inverse_head_shoulders" if inverse else "head_shoulders"
    return _result(name, confidence)


def _last_pivots(indices: Sequence[int], count: int) -> Optional[List[int]]:
    if len(indices) < count:
        return None
    return list(indices[-count:])


def _detect_triangle(
    highs: Sequence[float],
    lows: Sequence[float],
    swing_highs: Sequence[int],
    swing_lows: Sequence[int],
) -> Optional[Dict[str, Any]]:
    high_idx = _last_pivots(swing_highs, 3)
    low_idx = _last_pivots(swing_lows, 3)
    if high_idx is None or low_idx is None:
        return None
    high_vals = [highs[i] for i in high_idx]
    low_vals = [lows[i] for i in low_idx]
    price_scale = max(_mean(high_vals + low_vals), 1e-9)
    high_span = _spread(high_vals)
    low_span = _spread(low_vals)
    highs_flat = high_span / price_scale <= 0.012
    lows_flat = low_span / price_scale <= 0.012
    lows_rising = low_vals[0] < low_vals[1] < low_vals[2]
    highs_falling = high_vals[0] > high_vals[1] > high_vals[2]
    highs_rising = high_vals[0] < high_vals[1] < high_vals[2]
    lows_falling = low_vals[0] > low_vals[1] > low_vals[2]
    converging = (high_vals[-1] - low_vals[-1]) < (high_vals[0] - low_vals[0]) * 0.92

    if highs_flat and lows_rising and not lows_flat:
        confidence = 0.62 + min(0.3, (low_vals[-1] - low_vals[0]) / price_scale * 4.0)
        return _result("ascending_triangle", confidence)
    if lows_flat and highs_falling and not highs_flat:
        confidence = 0.62 + min(0.3, (high_vals[0] - high_vals[-1]) / price_scale * 4.0)
        return _result("descending_triangle", confidence)
    if highs_falling and lows_rising and converging and not highs_flat and not lows_flat:
        shrink = 1.0 - ((high_vals[-1] - low_vals[-1]) / max(high_vals[0] - low_vals[0], 1e-9))
        confidence = 0.60 + min(0.3, max(0.0, shrink))
        return _result("symmetrical_triangle", confidence)
    if highs_rising or lows_falling:
        return None
    return None


def _slope(values: Sequence[float]) -> float:
    n = len(values)
    if n < 2:
        return 0.0
    x_mean = (n - 1) / 2.0
    y_mean = _mean(values)
    num = 0.0
    den = 0.0
    for i, value in enumerate(values):
        dx = i - x_mean
        num += dx * (value - y_mean)
        den += dx * dx
    if den == 0:
        return 0.0
    return num / den


def _detect_flag(
    highs: Sequence[float],
    lows: Sequence[float],
    closes: Sequence[float],
) -> Optional[Dict[str, Any]]:
    n = len(closes)
    if n < 36:
        return None
    split = int(n * 0.62)
    if split < 16 or n - split < 10:
        return None
    pole = closes[:split]
    flag = closes[split:]
    pole_move = pole[-1] - pole[0]
    pole_range = max(highs[:split]) - min(lows[:split])
    flag_range = max(highs[split:]) - min(lows[split:])
    if pole_range <= 0 or flag_range <= 0:
        return None
    if abs(pole_move) / max(abs(pole[0]), 1e-9) < 0.08:
        return None
    if flag_range > pole_range * 0.55:
        return None
    retrace = abs(flag[-1] - pole[-1]) / abs(pole_move)
    if retrace > 0.55:
        return None
    flag_slope = _slope(flag)
    pole_slope = _slope(pole)
    if pole_move > 0 and pole_slope > 0 and flag_slope <= pole_slope * 0.15:
        confidence = 0.60 + min(0.3, abs(pole_move) / pole_range * 0.3)
        return _result("bull_flag", confidence)
    if pole_move < 0 and pole_slope < 0 and flag_slope >= pole_slope * 0.15:
        confidence = 0.60 + min(0.3, abs(pole_move) / pole_range * 0.3)
        return _result("bear_flag", confidence)
    return None
