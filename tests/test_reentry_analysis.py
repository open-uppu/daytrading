import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))

from reentry_analysis import split_by_prior_loss, summarize  # noqa: E402


def _row(t, close, pnl):
    return {"t": t, "close": close, "pnl": pnl, "side": "SELL"}


def test_split_by_prior_loss_groups_by_previous_result_and_gap():
    rows = [
        _row(0, 60, -5.0),        # first -> "other"
        _row(120, 300, 10.0),     # 1 min after a LOSS (prev close 60) -> fast
        _row(1800, 2000, -5.0),   # prev was a win -> other
        _row(3600, 3700, -5.0),   # prev loss closed 2000, 26.7 min later -> slow
    ]
    groups = split_by_prior_loss(rows, gap_min=15)
    assert [r["t"] for r in groups["reentry_fast_after_loss"]] == [120]
    assert [r["t"] for r in groups["entry_later_after_loss"]] == [3600]
    assert [r["t"] for r in groups["after_win_or_first"]] == [0, 1800]


def test_summarize_win_rate_and_expectancy():
    s = summarize([{"pnl": 10.0}, {"pnl": -5.0}, {"pnl": -5.0}])
    assert s == {"n": 3, "wins": 1, "win_rate": 0.333, "net": 0.0, "avg": 0.0}
    assert summarize([])["n"] == 0
