"""
Verified D1 -> H4 -> H1 Live Strategy (System B: H1 20-Bar Breakout + All-MTF Alignment).

Exact Python port of the backtested winner in gb127-h1/engine.go (System B):
- Closed-bar evaluation ONLY (zero lookahead: drops forming bar on every TF).
- D1 trend bias: tf_score(D1).direction (+1 BULL / -1 BEAR / 0 FLAT).
- H4 setup alignment: tf_score(H4).direction must match D1.
- H1 entry trigger: closed H1 bar breaks above previous 20-bar high (BUY) or below
  previous 20-bar low (SELL).
- M15 & M30 MTF confirmation: tf_score(M15).score and tf_score(M30).score must
  agree in sign with D1/H4.
- H1 anti-exhaustion guard: blocks entries extended >= 4 ATR from 24-bar extreme,
  closing in outer 20% of 24-bar range, and > 0.6 ATR from H1 EMA20.
- Risk/Reward: SL = max(1.5 * H1_ATR, min_sl_dist), TP = 2.0 * SL (2R).
"""

from __future__ import annotations

import logging
import math
from pathlib import Path
from typing import Any, Dict, List, Optional, Tuple

import numpy as np
import pandas as pd

logger = logging.getLogger("d1_h4_h1_strategy")

TF_SECONDS: Dict[str, int] = {
    "M5": 300,
    "M15": 900,
    "M30": 1800,
    "H1": 3600,
    "H4": 14400,
    "D1": 86400,
}


def _ema(values: np.ndarray, n: int) -> np.ndarray:
    out = np.zeros(len(values), dtype=float)
    if len(values) == 0:
        return out
    k = 2.0 / float(n + 1)
    out[0] = float(values[0])
    for i in range(1, len(values)):
        out[i] = float(values[i]) * k + out[i - 1] * (1.0 - k)
    return out


def _atr(highs: np.ndarray, lows: np.ndarray, closes: np.ndarray, n: int = 14) -> np.ndarray:
    length = len(closes)
    out = np.zeros(length, dtype=float)
    if length == 0:
        return out
    prev = 0.0
    for i in range(length):
        tr = float(highs[i] - lows[i])
        if i > 0:
            tr = max(tr, abs(float(highs[i] - closes[i - 1])), abs(float(lows[i] - closes[i - 1])))
        if i == 0:
            prev = tr
        elif i < n:
            prev = (prev * float(i) + tr) / float(i + 1)
        else:
            prev = (prev * float(n - 1) + tr) / float(n)
        out[i] = prev
    return out


def _rsi(closes: np.ndarray, n: int = 14) -> np.ndarray:
    length = len(closes)
    out = np.zeros(length, dtype=float)
    ag = 0.0
    al = 0.0
    for i in range(length):
        if i == 0:
            out[i] = 50.0
            continue
        d = float(closes[i] - closes[i - 1])
        g = max(d, 0.0)
        l = max(-d, 0.0)
        if i <= n:
            ag += g / float(n)
            al += l / float(n)
        else:
            ag = (ag * float(n - 1) + g) / float(n)
            al = (al * float(n - 1) + l) / float(n)
        if al == 0.0:
            out[i] = 100.0
        else:
            out[i] = 100.0 - 100.0 / (1.0 + ag / al)
    return out


def _normalize_ts_series(df: pd.DataFrame) -> pd.DataFrame:
    """Return sorted copy with numeric epoch-second 'timestamp' and OHLC float columns."""
    if df is None or len(df) == 0:
        return pd.DataFrame(columns=["timestamp", "open", "high", "low", "close", "volume"])
    out = df.copy()
    if "timestamp" not in out.columns and "time" in out.columns:
        out["timestamp"] = out["time"]
    if "timestamp" in out.columns:
        ts = out["timestamp"]
        if pd.api.types.is_datetime64_any_dtype(ts):
            out["timestamp"] = (ts.astype("int64") // 10**9).astype("int64")
        elif ts.dtype == object:
            parsed = pd.to_numeric(ts, errors="coerce")
            if parsed.isna().any():
                dt = pd.to_datetime(ts, utc=True, errors="coerce")
                parsed = (dt.astype("int64") // 10**9)
            out["timestamp"] = parsed.astype("int64")
        else:
            out["timestamp"] = ts.astype("int64")
    else:
        out["timestamp"] = np.arange(len(out), dtype="int64")
    for col in ("open", "high", "low", "close"):
        out[col] = pd.to_numeric(out[col], errors="coerce").astype(float)
    if "volume" not in out.columns:
        out["volume"] = 0.0
    else:
        out["volume"] = pd.to_numeric(out["volume"], errors="coerce").fillna(0.0).astype(float)
    out = out.dropna(subset=["open", "high", "low", "close"]).drop_duplicates(
        subset=["timestamp"], keep="last"
    )
    out = out.sort_values("timestamp").reset_index(drop=True)
    return out[["timestamp", "open", "high", "low", "close", "volume"]]


def compute_tf_score(df: pd.DataFrame, min_bars: int = 60) -> Tuple[float, int, Dict[str, float]]:
    """
    Compute gb127-h1 System B timeframe score in [-1, 1] and discrete direction (+1/-1/0)
    on the final bar of a CLOSED-bar DataFrame.
    """
    norm = _normalize_ts_series(df)
    n = len(norm)
    if n <= min_bars:
        return 0.0, 0, {"ema20": 0.0, "ema50": 0.0, "atr": 0.0, "rsi": 50.0, "close": 0.0}

    highs = norm["high"].to_numpy(dtype=float)
    lows = norm["low"].to_numpy(dtype=float)
    closes = norm["close"].to_numpy(dtype=float)

    ema20 = _ema(closes, 20)
    ema50 = _ema(closes, 50)
    atr14 = _atr(highs, lows, closes, 14)
    rsi14 = _rsi(closes, 14)

    i = n - 1
    a = float(atr14[i])
    c = float(closes[i])
    e20 = float(ema20[i])
    e50 = float(ema50[i])
    r = float(rsi14[i])

    if a <= 0.0 or math.isnan(a):
        return 0.0, 0, {"ema20": e20, "ema50": e50, "atr": 0.0, "rsi": r, "close": c}

    x1 = math.tanh((e20 - e50) / a)
    x2 = math.tanh((c - e20) / a)
    x3 = max(-1.0, min(1.0, (r - 50.0) / 50.0))
    score = 0.5 * x1 + 0.3 * x2 + 0.2 * x3

    v = 0
    v += 1 if e20 > e50 else -1
    v += 1 if c > e20 else -1
    v += 1 if r > 50.0 else -1
    direction = 1 if v >= 2 else (-1 if v <= -2 else 0)

    return score, direction, {"ema20": e20, "ema50": e50, "atr": a, "rsi": r, "close": c}


def is_h1_exhausted(
    h1_close: float,
    h1_atr: float,
    h1_ema20: float,
    hi24: float,
    lo24: float,
    direction: int,
) -> bool:
    """Exact port of gb127-h1/engine.go exhausted(f, dir)."""
    rng = hi24 - lo24
    if h1_atr <= 0.0 or rng <= 0.0:
        return False
    pos = (h1_close - lo24) / rng
    if direction > 0:
        return (h1_close - lo24) >= 4.0 * h1_atr and pos >= 0.8 and (h1_close - h1_ema20) > 0.6 * h1_atr
    return (hi24 - h1_close) >= 4.0 * h1_atr and pos <= 0.2 and (h1_ema20 - h1_close) > 0.6 * h1_atr


def _dir_label(d: int) -> str:
    return "BULL" if d > 0 else ("BEAR" if d < 0 else "FLAT")


def evaluate_d1_h4_h1(
    frames: Dict[str, pd.DataFrame],
    live_price: Optional[float] = None,
    min_sl_dist: float = 2.0,
    sl_atr_mult: float = 1.5,
    rr_ratio: float = 2.0,
    breakout_bars: int = 20,
    drop_forming: bool = True,
) -> Dict[str, Any]:
    """
    Evaluate System B (D1 -> H4 -> H1 + M15/M30 MTF alignment + H1 anti-exhaustion).

    When drop_forming=True (default), the last bar of every timeframe is excluded so
    all indicators, breakouts, and directional votes use strictly CLOSED bars (zero lookahead).
    """
    closed: Dict[str, pd.DataFrame] = {}
    for tf in ("D1", "H4", "H1", "M30", "M15"):
        raw = frames.get(tf)
        if raw is None or len(raw) == 0:
            closed[tf] = pd.DataFrame(columns=["timestamp", "open", "high", "low", "close", "volume"])
            continue
        norm = _normalize_ts_series(raw)
        if drop_forming and len(norm) > 1:
            norm = norm.iloc[:-1].reset_index(drop=True)
        closed[tf] = norm

    # Minimum history check
    for req_tf in ("D1", "H4", "H1"):
        if len(closed[req_tf]) <= 60:
            return {
                "action": "HOLD",
                "reason": f"INSUFFICIENT_{req_tf}_BARS ({len(closed[req_tf])} <= 60)",
                "signal_type": "D1_H4_H1_SYSTEM_B",
                "d1_dir": 0,
                "h4_dir": 0,
                "h1_bar_ts": 0,
            }

    d1_score, d1_dir, d1_meta = compute_tf_score(closed["D1"])
    h4_score, h4_dir, h4_meta = compute_tf_score(closed["H4"])
    h1_score, h1_dir, h1_meta = compute_tf_score(closed["H1"])

    has_m15 = len(closed["M15"]) > 60
    has_m30 = len(closed["M30"]) > 60
    m15_score, m15_dir, _ = compute_tf_score(closed["M15"]) if has_m15 else (0.0, 0, {})
    m30_score, m30_dir, _ = compute_tf_score(closed["M30"]) if has_m30 else (0.0, 0, {})

    h1_df = closed["H1"]
    i = len(h1_df) - 1
    h1_highs = h1_df["high"].to_numpy(dtype=float)
    h1_lows = h1_df["low"].to_numpy(dtype=float)
    h1_close = float(h1_meta["close"])
    h1_atr = float(h1_meta["atr"])
    h1_ema20 = float(h1_meta["ema20"])
    h1_bar_ts = int(h1_df["timestamp"].iloc[i])

    brk_hi = float(np.max(h1_highs[i - breakout_bars : i]))
    brk_lo = float(np.min(h1_lows[i - breakout_bars : i]))
    hi24 = float(np.max(h1_highs[i - 23 : i + 1]))
    lo24 = float(np.min(h1_lows[i - 23 : i + 1]))

    base_meta: Dict[str, Any] = {
        "signal_type": "D1_H4_H1_SYSTEM_B",
        "h1_bar_ts": h1_bar_ts,
        "d1_dir": d1_dir,
        "d1_bias": _dir_label(d1_dir),
        "d1_score": round(d1_score, 4),
        "h4_dir": h4_dir,
        "h4_setup": _dir_label(h4_dir),
        "h4_score": round(h4_score, 4),
        "h1_dir": h1_dir,
        "h1_score": round(h1_score, 4),
        "h1_close": round(h1_close, 4),
        "h1_atr": round(h1_atr, 4),
        "h1_ema20": round(h1_ema20, 4),
        "brk_hi": round(brk_hi, 4),
        "brk_lo": round(brk_lo, 4),
        "m15_score": round(m15_score, 4),
        "m30_score": round(m30_score, 4),
        "exhausted": False,
    }

    if h1_atr <= 0.0:
        return {**base_meta, "action": "HOLD", "reason": "H1_ATR_ZERO"}

    # Check D1 + H4 alignment first
    if d1_dir == 0 or h4_dir == 0 or d1_dir != h4_dir:
        return {
            **base_meta,
            "action": "HOLD",
            "reason": f"D1/H4 misaligned (D1={_dir_label(d1_dir)}, H4={_dir_label(h4_dir)})",
        }

    # Check H1 20-bar closed breakout
    if d1_dir > 0:
        if not (h1_close > brk_hi):
            return {
                **base_meta,
                "action": "HOLD",
                "reason": f"No H1 bullish breakout (close={h1_close:.2f} <= BrkHi={brk_hi:.2f})",
            }
        if has_m15 and not (m15_score > 0.0):
            return {
                **base_meta,
                "action": "HOLD",
                "reason": f"M15 score not bullish ({m15_score:+.3f})",
            }
        if has_m30 and not (m30_score > 0.0):
            return {
                **base_meta,
                "action": "HOLD",
                "reason": f"M30 score not bullish ({m30_score:+.3f})",
            }
        if is_h1_exhausted(h1_close, h1_atr, h1_ema20, hi24, lo24, 1):
            return {
                **base_meta,
                "exhausted": True,
                "action": "HOLD",
                "reason": "H1 anti-exhaustion blocked bullish breakout",
            }
        action = "BUY"
    else:
        if not (h1_close < brk_lo):
            return {
                **base_meta,
                "action": "HOLD",
                "reason": f"No H1 bearish breakout (close={h1_close:.2f} >= BrkLo={brk_lo:.2f})",
            }
        if has_m15 and not (m15_score < 0.0):
            return {
                **base_meta,
                "action": "HOLD",
                "reason": f"M15 score not bearish ({m15_score:+.3f})",
            }
        if has_m30 and not (m30_score < 0.0):
            return {
                **base_meta,
                "action": "HOLD",
                "reason": f"M30 score not bearish ({m30_score:+.3f})",
            }
        if is_h1_exhausted(h1_close, h1_atr, h1_ema20, hi24, lo24, -1):
            return {
                **base_meta,
                "exhausted": True,
                "action": "HOLD",
                "reason": "H1 anti-exhaustion blocked bearish breakout",
            }
        action = "SELL"

    entry_px = float(live_price) if (live_price is not None and live_price > 0) else h1_close
    sl_dist = max(float(sl_atr_mult) * h1_atr, float(min_sl_dist))
    tp_dist = float(rr_ratio) * sl_dist

    if action == "BUY":
        sl = round(entry_px - sl_dist, 2)
        tp = round(entry_px + tp_dist, 2)
    else:
        sl = round(entry_px + sl_dist, 2)
        tp = round(entry_px - tp_dist, 2)

    return {
        **base_meta,
        "action": action,
        "entry": round(entry_px, 2),
        "sl": sl,
        "tp": tp,
        "sl_dist": round(sl_dist, 4),
        "tp_dist": round(tp_dist, 4),
        "rr_ratio": float(rr_ratio),
        "reason": (
            f"D1={_dir_label(d1_dir)}({d1_score:+.2f}) + H4={_dir_label(h4_dir)}({h4_score:+.2f}) "
            f"+ H1 20-bar breakout ({h1_close:.2f} vs {brk_hi if action == 'BUY' else brk_lo:.2f}) "
            f"+ M15({m15_score:+.2f})/M30({m30_score:+.2f}) aligned"
        ),
    }


def resample_m15_to_tf(df_m15: pd.DataFrame, tf_sec: int) -> pd.DataFrame:
    """Resample M15 OHLCV bars onto exact epoch-aligned higher-timeframe buckets."""
    norm = _normalize_ts_series(df_m15)
    if len(norm) == 0:
        return norm
    buckets = (norm["timestamp"] // int(tf_sec)) * int(tf_sec)
    grouped = norm.assign(_bucket=buckets).groupby("_bucket", sort=True)
    res = pd.DataFrame(
        {
            "timestamp": grouped["timestamp"].first().index.astype("int64"),
            "open": grouped["open"].first().to_numpy(dtype=float),
            "high": grouped["high"].max().to_numpy(dtype=float),
            "low": grouped["low"].min().to_numpy(dtype=float),
            "close": grouped["close"].last().to_numpy(dtype=float),
            "volume": grouped["volume"].sum().to_numpy(dtype=float),
        }
    )
    return res.reset_index(drop=True)


def stitch_tf_bars(
    base_df: Optional[pd.DataFrame],
    df_m15: pd.DataFrame,
    tf: str,
    max_bars: int = 500,
) -> pd.DataFrame:
    """
    Merge historical seed/cache bars with live M15-resampled bars without
    corrupting older higher-TF bars with partial left-edge M15 slices.
    """
    tf_sec = TF_SECONDS[tf.upper()]
    m15_norm = _normalize_ts_series(df_m15)
    resampled = resample_m15_to_tf(m15_norm, tf_sec)
    base = _normalize_ts_series(base_df) if base_df is not None and len(base_df) > 0 else pd.DataFrame(
        columns=["timestamp", "open", "high", "low", "close", "volume"]
    )
    if len(base) == 0:
        return resampled.tail(max_bars).reset_index(drop=True)
    if len(resampled) == 0:
        return base.tail(max_bars).reset_index(drop=True)

    m15_min_ts = int(m15_norm["timestamp"].iloc[0])
    base_last_ts = int(base["timestamp"].iloc[-1])

    # Keep only resampled buckets that either start at/after m15_min_ts (full left edge)
    # OR are newer than base_last_ts (live progress).
    valid_res = resampled[(resampled["timestamp"] >= m15_min_ts) | (resampled["timestamp"] > base_last_ts)]
    combined = pd.concat([base, valid_res], ignore_index=True)
    combined = combined.drop_duplicates(subset=["timestamp"], keep="last").sort_values("timestamp")
    return combined.tail(max_bars).reset_index(drop=True)


def load_mtf_frames(
    broker: Any,
    symbol: str,
    df_m15: pd.DataFrame,
    seed_dir: Optional[Path] = None,
    cache_dir: Optional[Path] = None,
) -> Dict[str, pd.DataFrame]:
    """
    Load live M15 + M30 + H1 + H4 + D1 frames for a symbol.

    Tries broker.get_market_data(symbol, tf, bars=250) first for each higher TF;
    if the bridge only serves M5/M15 (current MT5 EA behavior), stitches
    seed_dir/{SYMBOL}_{TF}.csv + cache_dir/{SYMBOL}_{TF}.csv with live M15-resampled bars
    and persists the updated series into cache_dir so restarts never lose history.
    """
    canon = symbol.upper().rstrip("C") if symbol.upper().endswith("USDC") else symbol.upper()
    frames: Dict[str, pd.DataFrame] = {"M15": _normalize_ts_series(df_m15)}

    if cache_dir is not None:
        try:
            cache_dir.mkdir(parents=True, exist_ok=True)
        except Exception:
            cache_dir = None

    for tf in ("M30", "H1", "H4", "D1"):
        df_tf: Optional[pd.DataFrame] = None
        # 1. Try native broker endpoint first
        if broker is not None:
            try:
                cand = broker.get_market_data(symbol=symbol, timeframe=tf, bars=250)
                if cand is not None and len(cand) > 60:
                    df_tf = _normalize_ts_series(cand)
            except Exception:
                df_tf = None

        # 2. Fallback: stitch seed + journal cache + live M15 resampled bars
        if df_tf is None:
            base_parts: List[pd.DataFrame] = []
            if seed_dir is not None:
                seed_path = Path(seed_dir) / f"{canon}_{tf}.csv"
                if seed_path.exists():
                    try:
                        base_parts.append(_normalize_ts_series(pd.read_csv(seed_path)))
                    except Exception as exc:
                        logger.warning(f"[D1->H4->H1] Failed reading seed {seed_path}: {exc}")
            if cache_dir is not None:
                cache_path = Path(cache_dir) / f"{canon}_{tf}.csv"
                if cache_path.exists():
                    try:
                        base_parts.append(_normalize_ts_series(pd.read_csv(cache_path)))
                    except Exception as exc:
                        logger.warning(f"[D1->H4->H1] Failed reading cache {cache_path}: {exc}")

            base_df = (
                pd.concat(base_parts, ignore_index=True)
                .drop_duplicates(subset=["timestamp"], keep="last")
                .sort_values("timestamp")
                .reset_index(drop=True)
                if base_parts
                else None
            )
            df_tf = stitch_tf_bars(base_df, frames["M15"], tf=tf, max_bars=500)

            if cache_dir is not None and len(df_tf) > 0:
                try:
                    df_tf.to_csv(Path(cache_dir) / f"{canon}_{tf}.csv", index=False)
                except Exception as exc:
                    logger.debug(f"[D1->H4->H1] Could not write cache {canon}_{tf}.csv: {exc}")

        frames[tf] = df_tf

    return frames
