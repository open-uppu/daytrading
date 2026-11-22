"""Read-only time-of-day / side / day breakdown of live gold trades (backlog #19).

Uses reentry_analysis.load_trades() (entry_log.jsonl joined with autopsy files).
If autopsy files are not present, falls back to closed_trades_snapshot matched against entry_log.jsonl.
It never talks to the bridge and never places or closes trades.

Hours are ICT (UTC+7). READ THE CAVEAT: with small samples, per-hour buckets hold few trades and
the result follows the day's trend (strong trend days win, chop days lose). Compare across periods
before believing a pattern.

Usage: python scripts/time_of_day_analysis.py [--since 2026-11-10]
"""
from __future__ import annotations

import argparse
import glob
import json
import sys
from collections import defaultdict
from datetime import datetime, timedelta, timezone
from pathlib import Path
from typing import Any, Dict, Iterable, List

sys.path.insert(0, str(Path(__file__).resolve().parent))
try:
    from reentry_analysis import ROOT, JOURNAL, load_trades
except ImportError:
    from scripts.reentry_analysis import ROOT, JOURNAL, load_trades

ICT = timezone(timedelta(hours=7))
BLOCKS = [("00-03 US late", 0, 3), ("04-06 thin (blocked)", 4, 6), ("07-12 Asia", 7, 12),
          ("13-17 London", 13, 17), ("18-20 pre-US", 18, 20), ("21-23 US open", 21, 23)]


def annotate(rows: Iterable[Dict[str, Any]]) -> List[Dict[str, Any]]:
    out = []
    for r in rows:
        d = datetime.fromtimestamp(r["t"], ICT)
        out.append({**r, "hour": d.hour, "day": d.strftime("%m-%d")})
    return out


def bucket_stats(trades: List[Dict[str, Any]]) -> Dict[str, Any]:
    n = len(trades)
    wins = sum(1 for t in trades if t["pnl"] > 0)
    net = sum(t["pnl"] for t in trades)
    return {"n": n, "wins": wins, "win_rate": round(wins / n, 3) if n else 0.0,
            "net": round(net, 2), "avg": round(net / n, 2) if n else 0.0}


def group(trades: List[Dict[str, Any]], key) -> Dict[Any, List[Dict[str, Any]]]:
    buckets: Dict[Any, List[Dict[str, Any]]] = defaultdict(list)
    for t in trades:
        buckets[key(t)].append(t)
    return buckets


def block_of(hour: int) -> str:
    for name, lo, hi in BLOCKS:
        if lo <= hour <= hi:
            return name
    return "?"


def load_all_available_trades() -> List[Dict[str, Any]]:
    trades = load_trades()
    if trades:
        return trades

    # Fallback to snapshot matching if no autopsy md files
    snap_files = sorted(glob.glob(str(ROOT / "artifacts" / "closed_trades_snapshot*.json")))
    entry_log = JOURNAL / "entry_log.jsonl"
    if not snap_files or not entry_log.exists():
        return []

    entries = []
    for line in entry_log.read_text(encoding="utf-8").splitlines():
        if line.strip():
            rec = json.loads(line)
            rec["t"] = datetime.fromisoformat(rec["time_utc"]).timestamp()
            entries.append(rec)

    out = []
    used_entries = set()
    for sf in snap_files:
        data = json.loads(Path(sf).read_text(encoding="utf-8"))
        for s in data.get("recently_closed", []):
            side = s.get("type")
            open_p = s.get("open_price")
            pnl = s.get("pnl_usd", 0.0)
            cands = [
                (i, e) for i, e in enumerate(entries)
                if i not in used_entries and e.get("side") == side and abs(e.get("entry", 0.0) - open_p) <= 2.5
            ]
            if not cands:
                continue
            best_i, best_e = min(cands, key=lambda ie: abs(ie[1].get("entry", 0.0) - open_p))
            used_entries.add(best_i)
            out.append({
                "t": best_e["t"],
                "pnl": pnl,
                "side": side,
                "strategy": best_e.get("signal_type", "UNKNOWN"),
                "entry": best_e.get("entry", open_p),
            })
    return out


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--since", default="2026-11-10")
    args = parser.parse_args()
    since = datetime.fromisoformat(args.since).replace(tzinfo=ICT).timestamp()
    trades = annotate(r for r in load_all_available_trades() if r["t"] >= since)
    print(f"trades analysed since {args.since}: {len(trades)}")
    for title, key in (("by session block (ICT)", lambda t: block_of(t["hour"])),
                       ("by day", lambda t: t["day"]), ("by side", lambda t: t["side"]),
                       ("by entry hour (ICT)", lambda t: f"{t['hour']:02d}:00")):
        print(f"--- {title}")
        for k, v in sorted(group(trades, key).items(), key=lambda kv: str(kv[0])):
            print(f"{str(k):22s} {bucket_stats(v)}")
    print("Caveat: small samples and trend-day effects; unstable across periods -> do not tune rules from this.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
