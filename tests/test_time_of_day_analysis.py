import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))

from time_of_day_analysis import block_of, bucket_stats, group  # noqa: E402


def test_block_of_maps_ict_hours_to_sessions():
    assert block_of(0) == "00-03 US late"
    assert block_of(5) == "04-06 thin (blocked)"
    assert block_of(9) == "07-12 Asia"
    assert block_of(15) == "13-17 London"
    assert block_of(19) == "18-20 pre-US"
    assert block_of(23) == "21-23 US open"


def test_bucket_stats_and_group():
    trades = [{"pnl": 10.0, "side": "SELL"}, {"pnl": -5.0, "side": "SELL"}, {"pnl": -5.0, "side": "BUY"}]
    g = group(trades, lambda t: t["side"])
    assert bucket_stats(g["SELL"]) == {"n": 2, "wins": 1, "win_rate": 0.5, "net": 5.0, "avg": 2.5}
    assert bucket_stats(g["BUY"])["wins"] == 0
    assert bucket_stats([])["n"] == 0
