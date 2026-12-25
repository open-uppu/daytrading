"""
GB-144 5-Slot Tapered Dynamic Risk Queue (live, re-evaluated every cycle).

Ladder (percent of sizing equity): slot1 5.0, slot2 2.0, slot3 1.5, slot4 1.0, slot5 0.5
=> full ladder = 10.0%, matching the Go Guard 7+3 session budget.

Rules
-----
* Hard ceiling: at most 5 concurrent OPEN positions in total (BE-locked ones included).
* A position whose SL is NOT yet at/beyond break-even consumes one risk slot and its
  open risk counts toward the 10% active-risk budget.
* A position with SL locked at/beyond BE (BUY: sl >= open, SELL: sl <= open, sl > 0)
  has 0% open risk and frees its risk slot for a new signal, but still counts toward
  the 5-position ceiling.
* Candidates are the signals produced by THIS cycle only, sorted by highest confidence
  first; the strongest fresh signal gets the largest free risk slot. Nothing is cached
  or replayed between cycles: the only persisted state is the slot tier assigned to
  tickets that are still open (so a BE release frees the right tier).
* Anti-cluster: at most one new entry per symbol per cycle, a short per-symbol cooldown,
  and a minimum price distance from existing same-symbol entries.
"""
from __future__ import annotations

import json
import os
from pathlib import Path
from typing import Any, Dict, Iterable, List, Optional, Tuple

DEFAULT_LADDER: Tuple[float, ...] = (7.5, 3.0, 2.0, 1.5, 1.0)
LEDGER_NAME = "tapered_slot_ledger.json"


def parse_ladder(raw: Any) -> Tuple[float, ...]:
    if isinstance(raw, (list, tuple)):
        vals = [float(x) for x in raw]
    else:
        vals = [float(x) for x in str(raw or "").replace(";", ",").split(",") if x.strip()]
    vals = [v for v in vals if v > 0]
    return tuple(vals) if vals else DEFAULT_LADDER


def _f(v: Any, default: float = 0.0) -> float:
    try:
        x = float(v)
        return x if x == x else default
    except (TypeError, ValueError):
        return default


def pos_direction(pos: Dict[str, Any]) -> str:
    raw = str(pos.get("type") or pos.get("order_type") or pos.get("side") or "").strip().upper()
    if raw in ("BUY", "0", "LONG"):
        return "BUY"
    if raw in ("SELL", "1", "SHORT"):
        return "SELL"
    return ""


def is_be_locked(pos: Dict[str, Any]) -> bool:
    sl = _f(pos.get("sl"))
    op = _f(pos.get("open_price", pos.get("price_open")))
    if sl <= 0 or op <= 0:
        return False
    d = pos_direction(pos)
    if d == "BUY":
        return sl >= op
    if d == "SELL":
        return sl <= op
    return False


def contract_size_for(symbol: str, default: float = 1.0) -> float:
    s = str(symbol or "").upper()
    if s.startswith("XAU") or s.startswith("XPT") or s.startswith("UKOIL"):
        return 100.0
    if s.startswith("XAG"):
        return 5000.0
    if s.startswith("BTC") or s.startswith("ETH"):
        return 1.0
    return default


def position_risk_pct(pos: Dict[str, Any], equity: float, contract_size: Optional[float] = None,
                      unknown_pct: float = 5.0) -> float:
    """Open risk of a position as % of equity. BE-locked => 0. Unknown SL => unknown_pct."""
    if is_be_locked(pos):
        return 0.0
    sl = _f(pos.get("sl"))
    op = _f(pos.get("open_price", pos.get("price_open")))
    lots = _f(pos.get("lots", pos.get("volume")))
    if sl <= 0 or op <= 0 or lots <= 0 or equity <= 0:
        return float(unknown_pct)
    cs = contract_size if contract_size is not None else contract_size_for(pos.get("symbol", ""))
    return abs(op - sl) * lots * cs / equity * 100.0


def signal_confidence(engine_name: str, sig: Dict[str, Any]) -> float:
    """Confidence in [0, 1] used to rank fresh candidates (highest first)."""
    if not isinstance(sig, dict):
        return 0.0
    c = sig.get("confidence")
    if c is not None and _f(c) > 0:
        return max(0.0, min(1.0, _f(c)))
    name = str(engine_name or "")
    if name.startswith("D1_H4_H1"):
        scores = [abs(_f(sig.get(k))) for k in ("d1_score", "h4_score", "h1_score") if sig.get(k) is not None]
        if scores:
            return max(0.0, min(1.0, sum(scores) / len(scores)))
        return 0.70
    if name.startswith("F2"):
        close = _f(sig.get("m30_close"))
        atr = _f(sig.get("m30_atr"))
        act = str(sig.get("action", "")).upper()
        level = _f(sig.get("donch_hi")) if act == "BUY" else _f(sig.get("donch_lo"))
        if atr > 0 and close > 0 and level > 0:
            ext = max(0.0, (close - level) if act == "BUY" else (level - close)) / atr
            return max(0.0, min(1.0, 0.60 + 0.20 * min(1.0, ext)))
        return 0.65
    if name.startswith("News"):
        sev = str(sig.get("severity") or "").lower()
        return {"critical": 0.90, "high": 0.85, "medium": 0.75, "low": 0.65}.get(sev, 0.70)
    return 0.60


def sort_by_confidence(candidates: List[Tuple[str, Dict[str, Any]]]) -> List[Tuple[str, Dict[str, Any]]]:
    indexed = list(enumerate(candidates))
    indexed.sort(key=lambda it: (-signal_confidence(it[1][0], it[1][1]), it[0]))
    return [c for _, c in indexed]


class SlotLedger:
    """ticket -> slot tier pct, for OPEN positions only. Holds no signals."""

    def __init__(self, path: Optional[Path]):
        self.path = Path(path) if path else None
        self.data: Dict[str, float] = {}
        if self.path and self.path.exists():
            try:
                raw = json.loads(self.path.read_text(encoding="utf-8"))
                if isinstance(raw, dict):
                    self.data = {str(k): float(v) for k, v in raw.items()}
            except (OSError, ValueError, TypeError):
                self.data = {}

    def save(self) -> None:
        if not self.path:
            return
        try:
            self.path.parent.mkdir(parents=True, exist_ok=True)
            tmp = self.path.with_suffix(".tmp")
            tmp.write_text(json.dumps(self.data, separators=(",", ":")), encoding="utf-8")
            os.replace(tmp, self.path)
        except OSError:
            pass

    def assign(self, ticket: Any, pct: float) -> None:
        if ticket is not None:
            self.data[str(ticket)] = float(pct)
            self.save()


def occupied_tiers(
    open_positions: Iterable[Dict[str, Any]],
    ladder: Tuple[float, ...],
    ledger: Optional[SlotLedger] = None,
) -> List[float]:
    """Risk tiers currently consumed by at-risk (non-BE) open positions.

    Known tickets use their recorded tier; unknown (pre-existing) at-risk positions
    take the largest tiers still free (conservative). Ledger entries for closed
    tickets are pruned.
    """
    positions = [p for p in (open_positions or []) if isinstance(p, dict)]
    live_tickets = {str(p.get("ticket")) for p in positions if p.get("ticket") is not None}
    if ledger is not None:
        stale = [k for k in ledger.data if k not in live_tickets]
        for k in stale:
            ledger.data.pop(k, None)
        if stale:
            ledger.save()
    free = list(ladder)
    occupied: List[float] = []
    unknown = 0
    for p in positions:
        if is_be_locked(p):
            continue
        tier = ledger.data.get(str(p.get("ticket"))) if ledger is not None else None
        if tier is not None and tier in free:
            free.remove(tier)
            occupied.append(tier)
        else:
            unknown += 1
    for _ in range(unknown):
        if free:
            tier = max(free)
            free.remove(tier)
            occupied.append(tier)
        else:
            occupied.append(0.0)  # more at-risk positions than tiers: no tier free
    return occupied


def free_tiers(open_positions, ladder, ledger=None) -> List[float]:
    free = list(ladder)
    for t in occupied_tiers(open_positions, ladder, ledger):
        if t in free:
            free.remove(t)
    return sorted(free, reverse=True)


def active_open_risk_pct(open_positions, equity: float, unknown_pct: float = 5.0) -> float:
    return sum(position_risk_pct(p, equity, unknown_pct=unknown_pct)
               for p in (open_positions or []) if isinstance(p, dict))


def canon_symbol(symbol: Any) -> str:
    """Normalize broker-suffixed symbols (e.g., XAUUSDc -> XAUUSD, BTCUSDm -> BTCUSD)."""
    s = str(symbol or "").strip().upper()
    for suf in ("C", "M"):
        if s.endswith(suf) and len(s) > 1 and s[:-1].endswith("USD"):
            return s[:-1]
    return s


def spacing_block(
    symbol: str,
    price: float,
    open_positions: List[Dict[str, Any]],
    atr: float,
    last_entry_epoch: Optional[float],
    now_epoch: float,
    cooldown_sec: float,
    min_dist_atr: float,
) -> Optional[str]:
    """Anti-cluster guard: per-symbol cooldown + min price distance from same-symbol entries."""
    sym = canon_symbol(symbol)
    if last_entry_epoch is not None and cooldown_sec > 0:
        elapsed = now_epoch - float(last_entry_epoch)
        if elapsed < cooldown_sec:
            return f"TAPERED_SPACING_COOLDOWN ({int(cooldown_sec - elapsed)}s left of {int(cooldown_sec)}s)"
    if min_dist_atr > 0 and atr > 0 and price > 0:
        min_dist = min_dist_atr * atr
        for p in open_positions or []:
            if canon_symbol(p.get("symbol", "")) != sym:
                continue
            op = _f(p.get("open_price", p.get("price_open")))
            if op > 0 and abs(price - op) < min_dist:
                return (f"TAPERED_SPACING_PRICE (#{p.get('ticket')} opened @ {op:.2f}, "
                        f"distance {abs(price - op):.2f} < {min_dist:.2f} = {min_dist_atr}xATR)")
    return None


def plan_slot_entry(
    open_positions: List[Dict[str, Any]],
    ladder: Tuple[float, ...],
    equity: float,
    max_total_positions: int = 5,
    active_risk_cap_pct: float = 10.0,
    ledger: Optional[SlotLedger] = None,
) -> Dict[str, Any]:
    """Decide the risk tier for the next fresh signal given the live book."""
    positions = [p for p in (open_positions or []) if isinstance(p, dict)]
    out: Dict[str, Any] = {"ok": False, "slot_pct": 0.0, "reason": "", "total_open": len(positions),
                           "active_risk_pct": 0.0, "free_tiers": []}
    if len(positions) >= max_total_positions:
        out["reason"] = f"TAPERED_MAX_POSITIONS ({len(positions)}/{max_total_positions} open)"
        return out
    free = free_tiers(positions, ladder, ledger)
    out["free_tiers"] = free
    active = active_open_risk_pct(positions, equity)
    out["active_risk_pct"] = active
    if not free:
        out["reason"] = f"TAPERED_NO_FREE_RISK_SLOT (at-risk positions occupy all {len(ladder)} tiers)"
        return out
    remaining = active_risk_cap_pct - active
    if remaining <= 0.05:
        out["reason"] = f"TAPERED_ACTIVE_RISK_CAP (active={active:.2f}% cap={active_risk_cap_pct:.1f}%)"
        return out
    slot = free[0]
    out.update(ok=True, slot_pct=slot, remaining_pct=remaining,
               reason=f"slot {slot:.1f}% (free={free}, active={active:.2f}%)")
    return out


def position_floating_pnl(pos: Dict[str, Any]) -> Optional[float]:
    """Return net floating PnL (profit + optional swap + optional commission) or None if missing/non-finite."""
    if not isinstance(pos, dict):
        return None
    raw_profit = None
    for key in ("profit", "pnl_usd", "floating_pnl"):
        if key in pos and pos.get(key) is not None:
            raw_profit = pos.get(key)
            break
    if raw_profit is None:
        return None
    try:
        profit = float(raw_profit)
    except (TypeError, ValueError):
        return None
    if profit != profit or profit in (float("inf"), float("-inf")):
        return None
    swap = _f(pos.get("swap"), 0.0)
    commission = _f(pos.get("commission"), 0.0)
    return profit + swap + commission


def normalize_underwater_lock_scope(scope: Any) -> str:
    """Return 'per_symbol' or 'portfolio'. Unknown/empty values stay portfolio (stricter)."""
    raw = str(scope if scope is not None else "portfolio").strip().lower().replace("-", "_")
    if raw in ("per_symbol", "per_asset"):
        return "per_symbol"
    return "portfolio"


def _canonical_lock_symbol(symbol: Any) -> str:
    """Canonical symbol for lock matching (XAUUSDc == XAUUSD, case-insensitive)."""
    raw = str(symbol or "").strip()
    if not raw or raw == "?":
        return ""
    try:
        from mt5.bridge_server import normalize_symbol
        return str(normalize_symbol(raw) or "").strip().upper()
    except Exception:
        s = raw.upper()
        for base in ("XAUUSD", "BTCUSD", "ETHUSD", "XAGUSD", "GBPUSD", "EURUSD", "XPTUSD", "UKOIL", "XNGUSD"):
            if s == base or (s.startswith(base) and s[len(base):] in ("", "M", "C", ".M", ".C", "_I", ".PRO", "PRO", ".RAW", "RAW")):
                return base
        return s


def underwater_entry_lock_block(
    open_positions: Optional[Iterable[Dict[str, Any]]],
    enabled: bool = True,
    threshold_profit: float = 0.0,
    candidate_symbol: Optional[str] = None,
    scope: Optional[str] = None,
    squad_gate: bool = False,
) -> Optional[str]:
    """Fail-closed underwater entry lock (S3a_CrossUW_0R).

    scope=portfolio (default): any underwater open position blocks every symbol.
    scope=per_symbol / per_asset: an underwater position blocks only new entries
    on the same canonical symbol. Missing/malformed books, missing symbols, and
    missing or non-numeric profit still block every candidate (fail-closed).
    squad_gate=True with per_symbol: only those fail-closed data problems block
    the whole squad; a known symbol floating loss is enforced by that symbol.
    """
    if not enabled:
        return None
    if open_positions is None or not isinstance(open_positions, (list, tuple)):
        return "UNDERWATER_LOCK_BLOCK (open_positions unavailable; fail-closed)"
    mode = normalize_underwater_lock_scope(scope)
    cand = _canonical_lock_symbol(candidate_symbol) if candidate_symbol is not None else ""
    if mode == "per_symbol" and not squad_gate and not cand:
        return "UNDERWATER_LOCK_BLOCK (candidate symbol missing; fail-closed)"
    for p in open_positions:
        if not isinstance(p, dict):
            return "UNDERWATER_LOCK_BLOCK (invalid open_position record; fail-closed)"
        ticket = p.get("ticket", "?")
        raw_sym = p.get("symbol")
        sym = str(raw_sym).strip() if raw_sym is not None else ""
        if mode == "per_symbol" and not sym:
            return f"UNDERWATER_LOCK_BLOCK (#{ticket} symbol missing; fail-closed)"
        display_sym = sym or "?"
        net_pnl = position_floating_pnl(p)
        if net_pnl is None:
            return f"UNDERWATER_LOCK_BLOCK (#{ticket} {display_sym} floating profit missing/invalid; fail-closed)"
        if net_pnl < float(threshold_profit):
            if mode == "per_symbol":
                pos_canon = _canonical_lock_symbol(sym)
                if not pos_canon:
                    return f"UNDERWATER_LOCK_BLOCK (#{ticket} symbol missing; fail-closed)"
                if squad_gate or pos_canon != cand:
                    continue
            return (
                f"UNDERWATER_LOCK_BLOCK (#{ticket} {display_sym} floating={net_pnl:+.2f} "
                f"< threshold={float(threshold_profit):.2f})"
            )
    return None


def check_min_lot_against_budget(
    est_risk_pct: float,
    slot_pct: float,
    active_risk_pct: float,
    active_risk_cap_pct: float = 10.0,
    hard_trade_cap_pct: float = 5.0,
) -> Tuple[bool, str]:
    """Min-lot floor check: the realised risk of the sized order must fit the remaining
    active-risk budget and the per-trade hard cap. Overshooting its own (small) slot tier
    is allowed only while the total stays within the 10% budget."""
    if est_risk_pct > hard_trade_cap_pct + 1e-9:
        return False, f"TAPERED_TRADE_CAP (est {est_risk_pct:.2f}% > {hard_trade_cap_pct:.1f}%)"
    if active_risk_pct + est_risk_pct > active_risk_cap_pct + 1e-9:
        return False, (f"TAPERED_BUDGET_EXCEEDED (active {active_risk_pct:.2f}% + new {est_risk_pct:.2f}% "
                       f"> {active_risk_cap_pct:.1f}%)")
    if est_risk_pct > slot_pct + 1e-9:
        return True, f"MIN_LOT_FLOOR_OVERSHOOT (est {est_risk_pct:.2f}% > slot {slot_pct:.1f}%, within budget)"
    return True, "OK"
