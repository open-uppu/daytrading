"""Read-only evidence for 'does re-entering soon after a stop-out lose more?' (backlog #18).

Joins journal/mt5_live/xauusd/entry_log.jsonl (entry time/side/price) with the autopsy files in
trades/*.md (net PnL) and compares win rate / expectancy of:
  - entries within --gap minutes after a LOSS,
  - entries later than that after a loss,
  - entries after a win (or the first entry).
It never talks to the bridge and never changes any setting. It only reports; a cooldown rule must
be justified by a large enough sample before anyone changes the live loop.

Caveat: an autopsy file's mtime is when the loop reconciled the close, not the exact broker close
time, so gaps are approximate (small negative/zero gaps are reconcile lag).

Usage: python scripts/reentry_analysis.py [--gap 15] [--since 2026-11-16]
"""
from __future__ import annotations

import argparse
import glob
import json
import os
import re
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Dict, List

ROOT = Path(__file__).resolve().parents[1]
JOURNAL = ROOT / "journal" / "mt5_live" / "xauusd"


def load_trades(journal: Path = JOURNAL) -> List[Dict[str, Any]]:
    entries: List[Dict[str, Any]] = []
    path = journal / "entry_log.jsonl"
    for line in path.read_text(encoding="utf-8").splitlines():
        if line.strip():
            rec = json.loads(line)
            rec["t"] = datetime.fromisoformat(rec["time_utc"]).timestamp()
            entries.append(rec)
    autopsies: List[Dict[str, Any]] = []
    for f in glob.glob(str(journal / "trades" / "*.md")):
        text = Path(f).read_text(encoding="utf-8")
        entry = re.search(r"Entry Price\*\*: ([\d.]+)", text)
        side = re.search(r"Symbol\*\*: \S+ \((\w+)\)", text)
        pnl = re.search(r"Net PnL\*\*: \$([+\-][\d.]+)", text)
        if entry and side and pnl:
            autopsies.append({"entry": float(entry.group(1)), "side": side.group(1),
                              "pnl": float(pnl.group(1)), "close": os.path.getmtime(f), "used": False})
    rows: List[Dict[str, Any]] = []
    for e in sorted(entries, key=lambda x: x["t"]):
        cands = [a for a in autopsies if not a["used"] and a["side"] == e["side"]
                 and abs(a["entry"] - e["entry"]) <= 2.5 and a["close"] >= e["t"] - 5]
        if not cands:
            continue
        a = min(cands, key=lambda a: a["close"])
        a["used"] = True
        rows.append({"t": e["t"], "side": e["side"], "pnl": a["pnl"], "close": a["close"]})
    return rows


def split_by_prior_loss(rows: List[Dict[str, Any]], gap_min: float) -> Dict[str, List[Dict[str, Any]]]:
    fast: List[Dict[str, Any]] = []
    slow: List[Dict[str, Any]] = []
    other: List[Dict[str, Any]] = []
    for i, r in enumerate(rows):
        if i == 0:
            other.append(r)
            continue
        prev = rows[i - 1]
        gap = (r["t"] - prev["close"]) / 60
        if prev["pnl"] < 0 and gap <= gap_min:
            fast.append(r)
        elif prev["pnl"] < 0:
            slow.append(r)
        else:
            other.append(r)
    return {"reentry_fast_after_loss": fast, "entry_later_after_loss": slow, "after_win_or_first": other}


def summarize(trades: List[Dict[str, Any]]) -> Dict[str, Any]:
    n = len(trades)
    wins = sum(1 for t in trades if t["pnl"] > 0)
    net = sum(t["pnl"] for t in trades)
    return {"n": n, "wins": wins, "win_rate": round(wins / n, 3) if n else 0.0,
            "net": round(net, 2), "avg": round(net / n, 2) if n else 0.0}


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--gap", type=float, default=15.0, help="minutes after a loss counted as a fast re-entry")
    parser.add_argument("--since", default="2026-11-16", help="UTC date (autopsy reconcile fixed 2026-11-16)")
    args = parser.parse_args()
    since = datetime.fromisoformat(args.since).replace(tzinfo=timezone.utc).timestamp()
    rows = [r for r in load_trades() if r["t"] >= since]
    print(f"matched trades since {args.since}: {len(rows)} (fast re-entry = <= {args.gap:g} min after a loss)")
    for name, group in split_by_prior_loss(rows, args.gap).items():
        print(f"{name:26s} {summarize(group)}")
    print("Sample is small: do not change live rules unless the gap persists over many more trades.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
