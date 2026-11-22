import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))

from trade_stats import summarize  # noqa: E402


def test_summarize_counts_wins_losses_and_expectancy():
    s = summarize([{"pnl_usd": 20.0}, {"pnl_usd": -5.0}, {"pnl_usd": -5.0}, {"pnl_usd": 10.0}])
    assert s["trades"] == 4
    assert s["wins"] == 2 and s["losses"] == 2
    assert s["win_rate"] == 0.5
    assert s["net_pnl"] == 20.0
    assert s["expectancy"] == 5.0
    assert s["reached_20_trade_gate"] is False


def test_summarize_empty_and_gate():
    assert summarize([])["trades"] == 0
    assert summarize([{"pnl_usd": 1.0}] * 20)["reached_20_trade_gate"] is True
