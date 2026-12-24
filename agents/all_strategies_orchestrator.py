"""
Independent Multi-Strategy All-Timeframe Portfolio Orchestrator (STRATEGY_MODE=all_strategies).

Runs 4 independent probabilistic engines on every scan cycle for each symbol (XAUUSDc, BTCUSDc):
  1. D1_H4_H1_SystemB      (SYSB_H1)   - H1 20-bar breakout + D1/H4/M30/M15 trend alignment
  2. F2_M30_Donchian       (F2_M30)    - M30 20-bar Donchian breakout + H1/H4 trend alignment
  3. Patterns55_MultiTF    (PAT55_M15) - 55-pattern + M15/M30/H1 probabilistic engine
  4. NewsEvent_Directional (NEWS_DIR)  - Macro-to-direction news + closed M15 confirmation + spread safety

Each engine evaluates independently (NO multi-formula voting / NO waiting for simultaneous agreement).
Portfolio Hygiene:
  - Per-strategy same-bar dedup (same strategy cannot fire twice on the same closed bar)
  - Per-strategy active-position dedup (max 1 open position per strategy tag per symbol)
  - No opposing hedge on the same symbol (never hold BUY and SELL simultaneously on same symbol)
  - Concurrent position cap per symbol (default 3)
  - Spread safety guard & 2% risk sizing per trade
"""

from typing import Any, Dict, List, Optional, Set, Tuple
import pandas as pd

from agents.d1_h4_h1_strategy import evaluate_d1_h4_h1
from agents.f2_m30_strategy import evaluate_f2_m30
from agents.patterns55_strategy import evaluate_patterns55_multitf
from agents.news_directional_strategy import evaluate_news_directional

ENGINE_ORDER = (
    ("D1_H4_H1_SystemB", "SYSB_H1"),
    ("F2_M30_Donchian", "F2_M30"),
    ("Patterns55_MultiTF", "PAT55_M15"),
    ("NewsEvent_Directional", "NEWS_DIR"),
)


def _pos_direction(pos: Dict[str, Any]) -> str:
    raw = str(pos.get("type") or pos.get("order_type") or pos.get("side") or "").strip().upper()
    if raw in ("BUY", "0", "LONG"):
        return "BUY"
    if raw in ("SELL", "1", "SHORT"):
        return "SELL"
    return ""


def _pos_has_strategy_tag(pos: Dict[str, Any], tag: str) -> bool:
    comment = str(pos.get("comment") or "").upper()
    if tag.upper() in comment:
        return True
    if str(pos.get("strategy_tag") or "").upper() == tag.upper():
        return True
    return False


def evaluate_all_4_engines(
    symbol: str,
    frames: Dict[str, pd.DataFrame],
    df_m15: pd.DataFrame,
    radar_pair_state: Optional[Dict[str, Any]] = None,
    spread: Optional[float] = None,
    normal_spread: Optional[float] = None,
    spread_cap_multiplier: float = 2.5,
    live_price: Optional[float] = None,
    min_sl_dist: float = 2.0,
    sl_atr_mult: float = 1.5,
    rr_ratio: float = 2.0,
    d1_breakout_bars: int = 20,
    f2_donchian_bars: int = 20,
    min_pattern_conf: float = 0.65,
    drop_forming: bool = True,
    patterns55_d1_trend_filter: bool = False,
) -> Dict[str, Dict[str, Any]]:
    """
    Evaluate all 4 engines independently and return a dict keyed by engine name.
    Each result carries 'action', 'sl', 'tp', 'reason', 'strategy_tag', 'bar_ts'.
    """
    sig_sysb = evaluate_d1_h4_h1(
        frames=frames,
        live_price=live_price,
        min_sl_dist=min_sl_dist,
        sl_atr_mult=sl_atr_mult,
        rr_ratio=rr_ratio,
        breakout_bars=d1_breakout_bars,
        drop_forming=drop_forming,
    )
    sig_sysb["strategy_tag"] = "SYSB_H1"
    sig_sysb["bar_ts"] = int(sig_sysb.get("h1_bar_ts", 0) or 0)

    sig_f2 = evaluate_f2_m30(
        frames=frames,
        live_price=live_price,
        min_sl_dist=min_sl_dist,
        sl_atr_mult=sl_atr_mult,
        rr_ratio=rr_ratio,
        donchian_bars=f2_donchian_bars,
        drop_forming=drop_forming,
    )

    sig_pat55 = evaluate_patterns55_multitf(
        frames=frames,
        live_price=live_price,
        min_sl_dist=min_sl_dist,
        sl_atr_mult=sl_atr_mult,
        rr_ratio=rr_ratio,
        min_confidence=min_pattern_conf,
        drop_forming=drop_forming,
        d1_trend_filter=patterns55_d1_trend_filter,
    )

    sig_news = evaluate_news_directional(
        symbol=symbol,
        df_m15=df_m15,
        radar_pair_state=radar_pair_state,
        spread=spread,
        normal_spread=normal_spread,
        spread_cap_multiplier=spread_cap_multiplier,
        live_price=live_price,
        min_sl_dist=min_sl_dist,
        sl_atr_mult=sl_atr_mult,
        rr_ratio=rr_ratio,
        drop_forming=drop_forming,
    )

    return {
        "D1_H4_H1_SystemB": sig_sysb,
        "F2_M30_Donchian": sig_f2,
        "Patterns55_MultiTF": sig_pat55,
        "NewsEvent_Directional": sig_news,
    }


def select_executable_signals(
    engine_signals: Dict[str, Dict[str, Any]],
    open_positions: List[Dict[str, Any]],
    last_bar_ts_by_tag: Dict[str, int],
    max_open_positions: int = 3,
    sort_by_confidence_first: bool = False,
    max_same_dir_positions: Optional[int] = None,
) -> Tuple[List[Tuple[str, Dict[str, Any]]], List[Tuple[str, str]]]:
    """
    Filter independent BUY/SELL engine signals through portfolio hygiene guards:
      1. Per-strategy same-bar dedup
      2. Per-strategy active-position dedup (max 1 open per strategy tag)
      3. No opposing hedge on the same symbol
      4. Max concurrent open positions per symbol
    Returns (approved_list, skipped_reasons_list).
    """
    approved: List[Tuple[str, Dict[str, Any]]] = []
    skipped: List[Tuple[str, str]] = []

    active_dirs: Set[str] = set()
    same_dir_counts: Dict[str, int] = {"BUY": 0, "SELL": 0}
    for pos in open_positions:
        d = _pos_direction(pos)
        if d:
            active_dirs.add(d)
            same_dir_counts[d] = same_dir_counts.get(d, 0) + 1

    current_count = len(open_positions)

    engine_order = list(ENGINE_ORDER)
    if sort_by_confidence_first:
        # GB-144: highest-confidence fresh candidate first (stable on ties).
        from agents.tapered_risk_queue import signal_confidence
        idx = {name: i for i, (name, _) in enumerate(ENGINE_ORDER)}
        engine_order.sort(
            key=lambda et: (-signal_confidence(et[0], engine_signals.get(et[0]) or {}), idx[et[0]])
        )

    for engine_name, tag in engine_order:
        sig = engine_signals.get(engine_name)
        if not isinstance(sig, dict):
            continue
        action = str(sig.get("action") or "HOLD").upper()
        if action not in ("BUY", "SELL"):
            continue

        bar_ts = int(sig.get("bar_ts", 0) or 0)
        if bar_ts > 0 and last_bar_ts_by_tag.get(tag) == bar_ts:
            skipped.append((engine_name, f"SAME_BAR_DEDUP ({tag} ts={bar_ts})"))
            continue

        if any(_pos_has_strategy_tag(p, tag) for p in open_positions):
            skipped.append((engine_name, f"STRATEGY_ALREADY_OPEN ({tag})"))
            continue

        opposite = "SELL" if action == "BUY" else "BUY"
        if opposite in active_dirs:
            skipped.append((engine_name, f"NO_OPPOSING_HEDGE ({action} blocked by active {opposite})"))
            continue

        if max_same_dir_positions is not None and max_same_dir_positions > 0 and same_dir_counts.get(action, 0) >= max_same_dir_positions:
            skipped.append((engine_name, f"SAME_DIR_CAP ({action} {same_dir_counts.get(action, 0)}/{max_same_dir_positions})"))
            continue

        if current_count >= max_open_positions:
            skipped.append((engine_name, f"MAX_POSITIONS_REACHED ({current_count}/{max_open_positions})"))
            continue

        approved.append((engine_name, sig))
        active_dirs.add(action)
        same_dir_counts[action] = same_dir_counts.get(action, 0) + 1
        current_count += 1

    return approved, skipped
