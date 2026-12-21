"""Entry-readiness observability helpers.

These functions only score and log. They must never change a trading decision.
"""
from __future__ import annotations

import json
import logging
import math
import os
from datetime import datetime, timedelta, timezone
from pathlib import Path
from typing import Any, Dict, Iterable, List, Optional, Tuple

import pandas as pd

from config import config
from core.indicators import compute_all_indicators

logger = logging.getLogger("specialist_agent")

BANGKOK = timezone(timedelta(hours=7))
SPECIALIST_SUBDIRS = {
    "xauusd",
    "btcusd",
    "ethusd",
    "xagusd",
    "gbpusd",
    "eurusd",
    "xptusd",
    "ukoil",
    "xngusd",
}
STRATEGY_CONDITIONS = ("mtf_cross", "macro_trend", "rsi_confirm")
EARLY_EXIT_STATUSES = {
    "MARKET_CLOSED",
    "INSUFFICIENT_DATA",
    "COOLDOWN",
    "LOCKED",
    "NEWS_BLACKOUT_ACTIVE",
    "PORTFOLIO_RISK_BUDGET_REACHED",
    "MONITORING_POSITION",
    "LOSS_COOLDOWN_ACTIVE",
}
NEWS_NOT_YET_STATUSES = {
    "PORTFOLIO_RISK_BUDGET_REACHED",
    "LOCKED",
}
POST_ML_STATUSES = {
    "RISK_REJECTED",
    "SPREAD_UNAVAILABLE",
    "SPREAD_WIDE",
    "NET_RR_TOO_LOW",
    "BROKER_ERROR",
    "ORDER_UNCONFIRMED",
    "ORDER_PLACED",
}
POST_SPREAD_STATUSES = {
    "BROKER_ERROR",
    "ORDER_UNCONFIRMED",
    "ORDER_PLACED",
}


def readiness_pct(passed: int, total: int) -> Optional[int]:
    if total <= 0:
        return None
    return int(round(100.0 * float(passed) / float(total)))


def _finite(value: Any) -> Optional[float]:
    try:
        number = float(value)
    except (TypeError, ValueError):
        return None
    if not math.isfinite(number):
        return None
    return number


def snapshot_from_df(df: Optional[pd.DataFrame]) -> Optional[Dict[str, float]]:
    """Mirror strategy_mtf_momentum: indicators on the last 50 bars only."""
    if df is None or len(df) < 50:
        return None
    framed = compute_all_indicators(df.tail(50))
    latest = framed.iloc[-1]
    prev = framed.iloc[-2]
    snap = {
        "close": _finite(latest.get("close")),
        "ema20": _finite(latest.get("ema_20")),
        "ema50": _finite(latest.get("ema_50")),
        "ema200": _finite(latest.get("ema_200")),
        "prev_ema20": _finite(prev.get("ema_20")),
        "prev_ema50": _finite(prev.get("ema_50")),
        "rsi": _finite(latest.get("rsi_14")),
        "atr": _finite(latest.get("atr_14")),
    }
    if any(value is None for value in snap.values()):
        return None
    return snap  # type: ignore[return-value]


def _side_flags(snapshot: Dict[str, Any], side: str) -> Dict[str, bool]:
    close_p = _finite(snapshot.get("close"))
    ema_20 = _finite(snapshot.get("ema20"))
    ema_50 = _finite(snapshot.get("ema50"))
    ema_200 = _finite(snapshot.get("ema200"))
    prev_ema_20 = _finite(snapshot.get("prev_ema20"))
    prev_ema_50 = _finite(snapshot.get("prev_ema50"))
    rsi = _finite(snapshot.get("rsi"))
    if None in (close_p, ema_20, ema_50, ema_200, prev_ema_20, prev_ema_50, rsi):
        return {name: False for name in STRATEGY_CONDITIONS}
    if side == "BUY":
        return {
            "mtf_cross": (prev_ema_20 <= prev_ema_50) and (ema_20 > ema_50),
            "macro_trend": close_p > ema_200,
            "rsi_confirm": 45.0 <= rsi <= 65.0,
        }
    return {
        "mtf_cross": (prev_ema_20 >= prev_ema_50) and (ema_20 < ema_50),
        "macro_trend": close_p < ema_200,
        "rsi_confirm": 35.0 <= rsi <= 55.0,
    }


def _choose_bias(snapshot: Dict[str, Any]) -> str:
    buy_score = sum(1 for passed in _side_flags(snapshot, "BUY").values() if passed)
    sell_score = sum(1 for passed in _side_flags(snapshot, "SELL").values() if passed)
    if buy_score > sell_score:
        return "BUY"
    if sell_score > buy_score:
        return "SELL"
    ema_20 = _finite(snapshot.get("ema20"))
    ema_50 = _finite(snapshot.get("ema50"))
    if ema_20 is None or ema_50 is None:
        return "NEUTRAL"
    if ema_20 > ema_50:
        return "BUY"
    if ema_20 < ema_50:
        return "SELL"
    return "NEUTRAL"


def compute_strategy_readiness(
    snapshot: Optional[Dict[str, Any]] = None,
    df: Optional[pd.DataFrame] = None,
    signal: Optional[Dict[str, Any]] = None,
) -> Dict[str, Any]:
    """Score Strategy D conditions. Does not mutate snapshot, df, or signal."""
    del signal  # accepted so callers can prove invariance; unused on purpose
    resolved = snapshot
    if resolved is None and df is not None:
        resolved = snapshot_from_df(df)
    if not resolved:
        return {
            "bias": "NEUTRAL",
            "readiness_pct": None,
            "passed_count": 0,
            "total_count": 0,
            "passed_conditions": [],
            "missing_conditions": [],
            "indicators": {},
        }
    bias = _choose_bias(resolved)
    side = "SELL" if bias == "SELL" else "BUY"
    flags = _side_flags(resolved, side)
    passed = [name for name in STRATEGY_CONDITIONS if flags.get(name)]
    missing = [name for name in STRATEGY_CONDITIONS if not flags.get(name)]
    indicators = {
        key: _finite(resolved.get(src))
        for key, src in (
            ("close", "close"),
            ("ema20", "ema20"),
            ("ema50", "ema50"),
            ("ema200", "ema200"),
            ("rsi", "rsi"),
            ("atr", "atr"),
        )
    }
    ema_20 = indicators.get("ema20")
    ema_50 = indicators.get("ema50")
    atr = indicators.get("atr")
    rsi = indicators.get("rsi")
    closeness = {}
    if ema_20 is not None and ema_50 is not None and atr:
        closeness["ema20_ema50_atr"] = round((ema_20 - ema_50) / atr, 4)
    if rsi is not None:
        if side == "BUY":
            closeness["rsi_band_distance"] = round(0.0 if 45.0 <= rsi <= 65.0 else min(abs(rsi - 45.0), abs(rsi - 65.0)), 4)
        else:
            closeness["rsi_band_distance"] = round(0.0 if 35.0 <= rsi <= 55.0 else min(abs(rsi - 35.0), abs(rsi - 55.0)), 4)
    return {
        "bias": bias,
        "readiness_pct": readiness_pct(len(passed), len(STRATEGY_CONDITIONS)),
        "passed_count": len(passed),
        "total_count": len(STRATEGY_CONDITIONS),
        "passed_conditions": passed,
        "missing_conditions": missing,
        "indicators": indicators,
        "closeness": closeness,
    }


READINESS_LABELS = {
    "mtf_cross": "โมเมนตัม",
    "macro_trend": "เทรนด์",
    "rsi_confirm": "RSI",
    "news": "ข่าว",
    "sr_obstacle": "แนวรับ/ต้าน",
    "chase": "ไล่ราคา",
    "market_closed": "ตลาดปิด",
    "entry_quality": "คุณภาพเข้า",
    "spread": "สเปรด",
    "ml": "ML",
}


def _short_readiness_symbol(symbol: str) -> str:
    raw = str(symbol or "")
    upper = raw.strip().upper()
    if upper.endswith("USDC"):
        short = upper[:-4]
    elif upper.endswith("USD"):
        short = upper[:-3]
    elif upper.endswith("C") and "USD" in upper:
        short = upper[:-1]
    else:
        return raw
    return short or raw


def _readiness_label(token: Any) -> str:
    key = str(token or "")
    if key in READINESS_LABELS:
        return READINESS_LABELS[key]
    if len(key) > 24:
        return key[:24]
    return key


def _readiness_summary(readiness_pct_value: Optional[int], missing_conditions: Iterable[str]) -> str:
    missing = [str(item) for item in (missing_conditions or [])]
    labels = [_readiness_label(item) for item in missing]
    if readiness_pct_value is None:
        token = labels[0] if labels else "n/a"
        return f"ยังประเมินไม่ได้: {token}"
    if not labels:
        return "ครบทุกเงื่อนไข พร้อมเข้า!"
    if len(labels) == 1:
        return f"ขาดแค่ {labels[0]}"
    return "ขาด " + ", ".join(labels)


def format_readiness_log_line(
    symbol: str,
    bias: str,
    readiness_pct_value: Optional[int],
    passed_count: int,
    total_count: int,
    passed_conditions: Iterable[str],
    missing_conditions: Iterable[str],
    decision: str,
    now: Optional[datetime] = None,
    radar_note: Optional[str] = None,
    pattern_tag: Optional[str] = None,
) -> str:
    try:
        stamp = (now or datetime.now(BANGKOK)).strftime("%H:%M")
        short_symbol = _short_readiness_symbol(symbol)
        if readiness_pct_value is None:
            readiness_txt = "n/a"
        else:
            readiness_txt = f"{int(readiness_pct_value)}% ({int(passed_count)}/{int(total_count)})"
        badges = [f"✓{_readiness_label(item)}" for item in (passed_conditions or [])]
        badges.extend(f"✗{_readiness_label(item)}" for item in (missing_conditions or []))
        badge_txt = " ".join(badges) if badges else "-"
        summary = _readiness_summary(readiness_pct_value, missing_conditions)
        line = (
            f"[ENTRY-READINESS] {stamp} {short_symbol} {bias} {readiness_txt} | "
            f"{badge_txt} | {decision} | {summary}"
        )
        if radar_note:
            line = f"{line} | {radar_note}"
        if pattern_tag:
            line = f"{line} | {pattern_tag}"
        return line.replace("\n", " ").replace("\r", " ")
    except Exception:
        return f"[ENTRY-READINESS] {symbol} | {bias} | n/a | {decision}"


def resolve_readiness_log_path(journal_dir: Path) -> Path:
    path = Path(journal_dir)
    if path.name.lower() in SPECIALIST_SUBDIRS:
        return path.parent / "entry_readiness.jsonl"
    return path / "entry_readiness.jsonl"


def resolve_radar_signal_path(journal_dir: Path) -> Path:
    return resolve_readiness_log_path(journal_dir).parent / "x_radar_signal.json"


def _normalize_radar_symbol(symbol: str) -> Optional[str]:
    token = str(symbol or "").strip().upper()
    if token in {"XAUUSDC", "XAUUSD", "XAU"}:
        return "XAUUSDc"
    if token in {"BTCUSDC", "BTCUSD", "BTC"}:
        return "BTCUSDc"
    return None


def _parse_radar_expiry(value: Any) -> Optional[datetime]:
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


def read_x_radar_note(journal_dir: Path, symbol: str, now: Optional[datetime] = None) -> Optional[str]:
    try:
        pair = _normalize_radar_symbol(symbol)
        if not pair:
            return None
        path = resolve_radar_signal_path(Path(journal_dir))
        payload = json.loads(path.read_text(encoding="utf-8"))
        if not isinstance(payload, dict):
            return None
        expires_at = _parse_radar_expiry(payload.get("expires_at"))
        if expires_at is None:
            return None
        moment = now or datetime.now(timezone.utc)
        if moment.tzinfo is None:
            moment = moment.replace(tzinfo=timezone.utc)
        if moment > expires_at:
            return None
        pairs = payload.get("pairs") or {}
        state = pairs.get(pair) if isinstance(pairs, dict) else None
        if not isinstance(state, dict):
            return None
        status = str(state.get("status") or "").lower()
        if status not in {"caution", "pause"}:
            return None
        headline = str(state.get("headline") or "").replace("\n", " ").strip()
        if len(headline) > 70:
            headline = headline[:70]
        return f"⚠ข่าวด่วน: {headline}"
    except Exception:
        return None


def _json_safe(value: Any) -> Any:
    if isinstance(value, float) and not math.isfinite(value):
        return None
    if isinstance(value, dict):
        return {str(k): _json_safe(v) for k, v in value.items()}
    if isinstance(value, (list, tuple)):
        return [_json_safe(v) for v in value]
    return value


def append_readiness_jsonl(path: Path, record: Dict[str, Any]) -> None:
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open("a", encoding="utf-8") as handle:
        handle.write(json.dumps(_json_safe(record), ensure_ascii=True) + "\n")


def _decision_from_result(decision_result: Optional[Dict[str, Any]]) -> Tuple[str, str, str]:
    result = decision_result or {}
    status = str(result.get("status") or "")
    reason = str(result.get("reason") or status or "")
    if status == "ORDER_PLACED":
        decision = str(result.get("action") or "HOLD")
    else:
        decision = "HOLD"
    return decision, reason, status


def _looks_market_closed(status: str = "", reason: str = "") -> bool:
    blob = f"{status} {reason}".strip().lower()
    return (
        str(status or "").upper() == "MARKET_CLOSED"
        or "market_closed" in blob
        or "market closed" in blob
        or "stale" in blob
        or "feed frozen" in blob
    )


def _early_missing_token(status: str, reason: str) -> str:
    if _looks_market_closed(status, reason):
        return "market_closed"
    token = (status or reason or "hold").strip().lower()
    return token or "hold"


def _market_closed_reason(original: str) -> str:
    text = str(original or "").strip()
    if text.upper().startswith("MARKET_CLOSED"):
        return text
    if text:
        return f"MARKET_CLOSED: {text}"
    return "MARKET_CLOSED"


def _apply_gate_lists(
    scored: Dict[str, Any],
    extra_passed: List[str],
    extra_missing: List[str],
) -> Dict[str, Any]:
    passed = list(scored.get("passed_conditions") or []) + extra_passed
    missing = list(scored.get("missing_conditions") or []) + extra_missing
    total = len(passed) + len(missing)
    scored = dict(scored)
    scored["passed_conditions"] = passed
    scored["missing_conditions"] = missing
    scored["passed_count"] = len(passed)
    scored["total_count"] = total
    scored["readiness_pct"] = readiness_pct(len(passed), total)
    return scored


def evaluate_live_gates(
    agent: Any,
    bias: str,
    df: Optional[pd.DataFrame],
    status: str,
    reason: str,
) -> Tuple[List[str], List[str], Dict[str, str]]:
    """Evaluate enabled gates without placing orders or writing state."""
    passed: List[str] = []
    missing: List[str] = []
    notes: Dict[str, str] = {}
    action = bias if bias in ("BUY", "SELL") else None

    # news
    if not getattr(config, "news_blackout_enabled", True):
        notes["news"] = "disabled"
    elif status == "NEWS_BLACKOUT_ACTIVE":
        missing.append("news")
    elif status in NEWS_NOT_YET_STATUSES or (
        status == "MONITORING_POSITION" and "risk budget" in (reason or "").lower()
    ):
        notes["news"] = "not_evaluated"
    elif status:
        passed.append("news")
    else:
        notes["news"] = "not_evaluated"

    if df is None or action is None:
        for gate in ("entry_quality", "sr_obstacle", "chase"):
            notes[gate] = "not_evaluated"
    else:
        framed = df if "ema_20" in df.columns else compute_all_indicators(df)
        latest = framed.iloc[-1]
        price = _finite(latest.get("close"))
        ema_20 = _finite(latest.get("ema_20"))
        ema_50 = _finite(latest.get("ema_50"))
        atr = _finite(latest.get("atr_14"))
        rsi = _finite(latest.get("rsi_14"))

        if not getattr(config, "entry_quality_gate_enabled", True) or getattr(agent, "timeframe", "") != "M5":
            notes["entry_quality"] = "disabled"
        elif None in (price, ema_20, ema_50, atr, rsi):
            notes["entry_quality"] = "not_evaluated"
        else:
            blocked = agent._entry_quality_block_reason(action, framed, price, ema_20, ema_50, atr, rsi)
            (missing if blocked else passed).append("entry_quality")

        if not getattr(config, "sr_obstacle_gate_enabled", True):
            notes["sr_obstacle"] = "disabled"
        elif None in (price, atr):
            notes["sr_obstacle"] = "not_evaluated"
        else:
            blocked = agent._sr_obstacle_block_reason(action, framed, price, atr)
            (missing if blocked else passed).append("sr_obstacle")

        chase_limit = float(getattr(config, "max_chase_atr", 2.0) or 0.0)
        if chase_limit <= 0:
            notes["chase"] = "disabled"
        elif None in (price, ema_20, atr):
            notes["chase"] = "not_evaluated"
        else:
            blocked = agent._chase_block_reason(action, price, ema_20, atr)
            (missing if blocked else passed).append("chase")

    if not getattr(config, "spread_gate_enabled", True):
        notes["spread"] = "disabled"
    elif status in ("SPREAD_UNAVAILABLE", "SPREAD_WIDE", "NET_RR_TOO_LOW"):
        missing.append("spread")
    elif status in POST_SPREAD_STATUSES:
        passed.append("spread")
    else:
        notes["spread"] = "not_evaluated"

    if not getattr(config, "ml_filter_enabled", True):
        notes["ml"] = "disabled"
    elif status == "VETOED_BY_ML_CONFIDENCE":
        missing.append("ml")
    elif status in POST_ML_STATUSES:
        passed.append("ml")
    else:
        notes["ml"] = "not_evaluated"

    return passed, missing, notes


def _display_symbol(agent: Any) -> str:
    cache = getattr(getattr(agent, "broker", None), "_broker_symbol_cache", None)
    if isinstance(cache, dict):
        cached = cache.get(getattr(agent, "symbol", ""), None)
        if cached:
            return str(cached)
    return str(getattr(agent, "symbol", "") or "")


def _last_bar_timestamp(df: Optional[pd.DataFrame]) -> Optional[Any]:
    if df is None or len(df) == 0:
        return None
    latest = df.iloc[-1]
    for key in ("timestamp", "time", "datetime"):
        if key in df.columns:
            value = latest.get(key)
            if value is None or (isinstance(value, float) and not math.isfinite(value)):
                continue
            if hasattr(value, "isoformat"):
                try:
                    return value.isoformat()
                except Exception:
                    return str(value)
            return value if not isinstance(value, float) else int(value) if float(value).is_integer() else value
    return None


def _bars_payload_to_df(bars_list: Any, bars: int = 250) -> Optional[pd.DataFrame]:
    if not bars_list:
        return None
    df = pd.DataFrame(bars_list)
    required = {"open", "high", "low", "close"}
    if df.empty or not required.issubset(df.columns):
        return None
    framed = df.tail(bars).copy().reset_index(drop=True)
    if len(framed) < 50:
        return None
    return framed


def _cached_broker_symbol(broker: Any, symbol: str) -> Optional[str]:
    cache = getattr(broker, "_broker_symbol_cache", None)
    if isinstance(cache, dict):
        cached = cache.get(symbol)
        if cached:
            return str(cached)
    suffix = getattr(broker, "_broker_suffix", None)
    if suffix:
        return f"{symbol}{suffix}"
    return None


def _http_get_cached_bars(base_url: str, symbol: str, timeframe: str) -> Tuple[List[Any], Dict[str, Any]]:
    import httpx

    response = httpx.get(
        f"{str(base_url).rstrip('/')}/api/mt5/bars",
        params={"symbol": symbol, "timeframe": timeframe},
        timeout=3.0,
    )
    if getattr(response, "status_code", None) != 200:
        return [], {}
    payload = response.json() if callable(getattr(response, "json", None)) else {}
    if not isinstance(payload, dict):
        return [], {}
    bars_list = payload.get("bars") or []
    if not isinstance(bars_list, list):
        return [], payload
    return bars_list, payload


def _fetch_cached_bars_readonly(agent: Any) -> Tuple[Optional[pd.DataFrame], Optional[Any]]:
    """Read last cached bridge bars. HTTP GET only; never raises; never writes."""
    try:
        broker = getattr(agent, "broker", None)
        base_url = getattr(broker, "base_url", None)
        if not base_url:
            return None, None
        symbol = str(getattr(agent, "symbol", "") or "")
        timeframe = str(getattr(agent, "timeframe", "") or "")
        bars_list, payload = _http_get_cached_bars(base_url, symbol, timeframe)
        if not bars_list:
            broker_sym = _cached_broker_symbol(broker, symbol)
            if broker_sym and broker_sym != symbol:
                bars_list, payload = _http_get_cached_bars(base_url, broker_sym, timeframe)
        df = _bars_payload_to_df(bars_list, bars=250)
        if df is None:
            return None, None
        last_ts = _last_bar_timestamp(df)
        if last_ts is None:
            last_ts = payload.get("changed_at") or payload.get("received_at")
        return df, last_ts
    except Exception:
        return None, None


def _fetch_bars_readonly(agent: Any) -> Tuple[Optional[pd.DataFrame], Dict[str, Any]]:
    meta: Dict[str, Any] = {"data_stale": False, "stale_reason": None, "last_bar_ts": None}
    broker = getattr(agent, "broker", None)
    getter = getattr(broker, "get_market_data", None)
    df = None
    if callable(getter):
        try:
            df = getter(symbol=agent.symbol, timeframe=agent.timeframe, bars=250)
        except Exception as exc:
            meta["stale_reason"] = str(exc)
            if _looks_market_closed("", str(exc)) or type(exc).__name__ == "MarketDataStale":
                meta["data_stale"] = True
            df = None
    if df is not None and len(df) >= 50:
        meta["last_bar_ts"] = _last_bar_timestamp(df)
        return df, meta
    cached_df, last_ts = _fetch_cached_bars_readonly(agent)
    if cached_df is not None:
        meta["data_stale"] = True
        meta["last_bar_ts"] = last_ts
        return cached_df, meta
    return None, meta


def _pytest_blocks_repo_write(path: Path) -> bool:
    if not os.environ.get("PYTEST_CURRENT_TEST"):
        return False
    try:
        path.resolve().relative_to(Path(config.project_root).resolve())
        return True
    except ValueError:
        return False


def emit_entry_readiness(
    journal_dir: Path,
    symbol: str,
    timeframe: str,
    strategy: str,
    snapshot: Optional[Dict[str, Any]] = None,
    decision_result: Optional[Dict[str, Any]] = None,
    early_exit_reason: Optional[str] = None,
    df: Optional[pd.DataFrame] = None,
    agent: Any = None,
    data_stale: bool = False,
    last_bar_ts: Optional[Any] = None,
) -> Optional[Dict[str, Any]]:
    """Build, log, and append one readiness record. Never raises."""
    try:
        decision, reason, status = _decision_from_result(decision_result)
        if early_exit_reason:
            reason = early_exit_reason
            decision = "HOLD"
        scored = compute_strategy_readiness(snapshot=snapshot, df=df)
        gate_notes: Dict[str, str] = {}
        if agent is not None and scored.get("readiness_pct") is not None:
            extra_passed, extra_missing, gate_notes = evaluate_live_gates(
                agent, str(scored.get("bias") or "NEUTRAL"), df, status, reason
            )
            scored = _apply_gate_lists(scored, extra_passed, extra_missing)
        market_closed = bool(data_stale) or _looks_market_closed(status, reason) or _looks_market_closed(
            "", early_exit_reason or ""
        )
        if scored.get("readiness_pct") is None and (early_exit_reason or status in EARLY_EXIT_STATUSES or market_closed):
            token = "market_closed" if market_closed else _early_missing_token(status, early_exit_reason or reason or status)
            scored["missing_conditions"] = [token]
            scored["passed_conditions"] = []
            scored["passed_count"] = 0
            scored["total_count"] = 0
        elif market_closed and scored.get("readiness_pct") is not None:
            missing = list(scored.get("missing_conditions") or [])
            if "market_closed" not in missing:
                missing.append("market_closed")
            scored["missing_conditions"] = missing
            scored["passed_count"] = len(scored.get("passed_conditions") or [])
            scored["total_count"] = scored["passed_count"] + len(missing)
            scored["readiness_pct"] = readiness_pct(scored["passed_count"], scored["total_count"])
        record = {
            "ts": datetime.now(BANGKOK).isoformat(),
            "symbol": symbol,
            "timeframe": timeframe,
            "strategy": strategy,
            "bias": scored.get("bias"),
            "readiness_pct": scored.get("readiness_pct"),
            "passed_count": scored.get("passed_count"),
            "total_count": scored.get("total_count"),
            "passed_conditions": scored.get("passed_conditions") or [],
            "missing_conditions": scored.get("missing_conditions") or [],
            "decision": decision,
            "reason": reason,
        }
        indicators = scored.get("indicators") or {}
        for key in ("close", "ema20", "ema50", "ema200", "rsi", "atr"):
            if indicators.get(key) is not None:
                record[key] = indicators[key]
        if scored.get("closeness"):
            record["closeness"] = scored["closeness"]
        if gate_notes:
            record["gate_notes"] = gate_notes
        if data_stale or market_closed:
            record["data_stale"] = True
        if last_bar_ts is not None:
            record["last_bar_ts"] = last_bar_ts
        chart_pattern = None
        pattern_tag = None
        try:
            from agents.chart_patterns import detect_chart_pattern, format_pattern_tag

            chart_pattern = detect_chart_pattern(df)
            tag = format_pattern_tag(chart_pattern)
            pattern_tag = tag or None
        except Exception:
            chart_pattern = None
            pattern_tag = None
        record["chart_pattern"] = chart_pattern
        line = format_readiness_log_line(
            symbol=symbol,
            bias=str(record["bias"]),
            readiness_pct_value=record["readiness_pct"],
            passed_count=int(record["passed_count"] or 0),
            total_count=int(record["total_count"] or 0),
            passed_conditions=record["passed_conditions"],
            missing_conditions=record["missing_conditions"],
            decision=decision,
            radar_note=read_x_radar_note(Path(journal_dir), symbol),
            pattern_tag=pattern_tag,
        )
        logger.info(line)
        path = resolve_readiness_log_path(Path(journal_dir))
        if not _pytest_blocks_repo_write(path):
            append_readiness_jsonl(path, record)
        return record
    except Exception as exc:
        logger.debug("entry readiness log skipped: %s", exc)
        return None


def log_specialist_readiness(agent: Any, decision_result: Dict[str, Any]) -> None:
    """Hook for BaseSpecialistAgent.step(). Never raises, never mutates the decision."""
    try:
        status = str((decision_result or {}).get("status") or "")
        reason = str((decision_result or {}).get("reason") or status)
        df, meta = _fetch_bars_readonly(agent)
        snapshot = snapshot_from_df(df) if df is not None else None
        data_stale = bool(meta.get("data_stale")) or _looks_market_closed(status, reason)
        early = None
        if data_stale:
            early = _market_closed_reason(reason or meta.get("stale_reason") or status)
        elif snapshot is None or status in EARLY_EXIT_STATUSES:
            early = reason or status or None
        emit_entry_readiness(
            journal_dir=Path(agent.journal_dir),
            symbol=_display_symbol(agent),
            timeframe=str(getattr(agent, "timeframe", "")),
            strategy=str(getattr(agent, "strategy_name", "")),
            snapshot=snapshot,
            decision_result=decision_result,
            early_exit_reason=early if (snapshot is None or data_stale) else None,
            df=df,
            agent=agent,
            data_stale=data_stale,
            last_bar_ts=meta.get("last_bar_ts"),
        )
    except Exception as exc:
        logger.debug("entry readiness hook skipped: %s", exc)
