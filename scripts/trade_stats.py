"""Read-only win/loss counter for improvement-backlog item #6.

Reads a JSON snapshot of closed trades (``{"recently_closed": [...]}`` or a bare
list). It deliberately does NOT call the bridge: ``GET /api/mt5/recently_closed``
is a destructive pop that the trading loop's learning step also consumes, and
``/api/mt5/account`` only exposes a truncated ``closed_orders`` list.

Usage:  python scripts/trade_stats.py <snapshot.json> [--last N]
"""
from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path
from typing import Any, Dict, Iterable, List


def summarize(closed: Iterable[Dict[str, Any]]) -> Dict[str, Any]:
    """Win/loss/expectancy summary of closed trades (``pnl_usd`` per trade)."""
    pnls: List[float] = [float(t.get("pnl_usd", 0.0)) for t in closed]
    wins = [p for p in pnls if p > 0]
    losses = [p for p in pnls if p <= 0]
    n = len(pnls)
    return {
        "trades": n,
        "wins": len(wins),
        "losses": len(losses),
        "win_rate": round(len(wins) / n, 4) if n else 0.0,
        "net_pnl": round(sum(pnls), 2),
        "avg_win": round(sum(wins) / len(wins), 2) if wins else 0.0,
        "avg_loss": round(sum(losses) / len(losses), 2) if losses else 0.0,
        "expectancy": round(sum(pnls) / n, 2) if n else 0.0,
        "reached_20_trade_gate": n >= 20,
    }


def load_closed(path: Path) -> List[Dict[str, Any]]:
    data = json.loads(path.read_text(encoding="utf-8"))
    return data.get("recently_closed", []) if isinstance(data, dict) else list(data)


def main(argv: List[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("snapshot", type=Path)
    parser.add_argument("--last", type=int, default=0, help="only the last N trades")
    args = parser.parse_args(argv)
    closed = load_closed(args.snapshot)
    if args.last > 0:
        closed = closed[-args.last:]
    print(json.dumps(summarize(closed), indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
