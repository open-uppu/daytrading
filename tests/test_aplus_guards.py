
import os
import numpy as np
import pandas as pd

from agents.patterns55_strategy import evaluate_patterns55_multitf
from agents.all_strategies_orchestrator import select_executable_signals


def _make_trend_df(direction: str, n: int = 80, base: float = 100.0, step: float = 0.5) -> pd.DataFrame:
    ts = np.arange(n, dtype=np.int64) * 86400 + 1700000000
    if direction == "BULL":
        closes = base + np.arange(n) * step
    elif direction == "BEAR":
        closes = base + (n - np.arange(n)) * step
    else:
        closes = np.full(n, base)
    return pd.DataFrame({
        "timestamp": ts,
        "open": closes - 0.1,
        "high": closes + 0.5,
        "low": closes - 0.5,
        "close": closes,
        "volume": np.full(n, 100.0),
    })


def _make_m15_engulfing(side: str = "BUY", n: int = 70) -> pd.DataFrame:
    ts = np.arange(n, dtype=np.int64) * 900 + 1700000000
    # Gentle oscillation + mild slope so RSI stays ~50 (well inside 26..74) and EMA20/EMA50 align
    idx = np.arange(n, dtype=float)
    slope = 0.05 if side == "BUY" else -0.05
    closes = 100.0 + idx * slope + np.sin(idx * 0.9) * 0.40
    opens = closes - (0.05 if side == "BUY" else -0.05)
    highs = np.maximum(opens, closes) + 0.25
    lows = np.minimum(opens, closes) - 0.25
    if side == "BUY":
        # bar -3 bearish, bar -2 bullish engulfing (drop_forming=True drops bar -1)
        opens[-3] = closes[-3] + 0.30
        highs[-3] = opens[-3] + 0.10
        lows[-3] = closes[-3] - 0.10
        opens[-2] = closes[-3] - 0.05
        closes[-2] = opens[-3] + 0.20
        highs[-2] = closes[-2] + 0.10
        lows[-2] = opens[-2] - 0.10
    else:
        # bar -3 bullish, bar -2 bearish engulfing
        opens[-3] = closes[-3] - 0.30
        highs[-3] = closes[-3] + 0.10
        lows[-3] = opens[-3] - 0.10
        opens[-2] = closes[-3] + 0.05
        closes[-2] = opens[-3] - 0.20
        highs[-2] = opens[-2] + 0.10
        lows[-2] = closes[-2] - 0.10
    return pd.DataFrame({
        "timestamp": ts,
        "open": opens,
        "high": highs,
        "low": lows,
        "close": closes,
        "volume": np.full(n, 100.0),
    })


def test_patterns55_d1_filter_blocks_buy_when_d1_bear():
    m15 = _make_m15_engulfing("BUY")
    d1_bear = _make_trend_df("BEAR")
    d1_bull = _make_trend_df("BULL")

    sig_off = evaluate_patterns55_multitf({"M15": m15, "D1": d1_bear}, d1_trend_filter=False)
    assert sig_off["action"] == "BUY"

    sig_blk = evaluate_patterns55_multitf({"M15": m15, "D1": d1_bear}, d1_trend_filter=True)
    assert sig_blk["action"] == "HOLD"
    assert "PAT55_D1_COUNTERTREND_BLOCK" in sig_blk["reason"]

    sig_ok = evaluate_patterns55_multitf({"M15": m15, "D1": d1_bull}, d1_trend_filter=True)
    assert sig_ok["action"] == "BUY"


def test_patterns55_d1_filter_blocks_sell_when_d1_bull():
    m15 = _make_m15_engulfing("SELL")
    d1_bull = _make_trend_df("BULL")
    d1_bear = _make_trend_df("BEAR")

    sig_off = evaluate_patterns55_multitf({"M15": m15, "D1": d1_bull}, d1_trend_filter=False)
    assert sig_off["action"] == "SELL"

    sig_blk = evaluate_patterns55_multitf({"M15": m15, "D1": d1_bull}, d1_trend_filter=True)
    assert sig_blk["action"] == "HOLD"
    assert "PAT55_D1_COUNTERTREND_BLOCK" in sig_blk["reason"]

    sig_ok = evaluate_patterns55_multitf({"M15": m15, "D1": d1_bear}, d1_trend_filter=True)
    assert sig_ok["action"] == "SELL"


def test_select_executable_signals_same_dir_cap():
    sigs = {
        "D1_H4_H1_SystemB": {"action": "SELL", "strategy_tag": "SYSB_H1", "bar_ts": 100},
        "F2_M30_Donchian": {"action": "SELL", "strategy_tag": "F2_M30", "bar_ts": 100},
        "Patterns55_MultiTF": {"action": "SELL", "strategy_tag": "PAT55_M15", "bar_ts": 100},
        "NewsEvent_Directional": {"action": "HOLD", "strategy_tag": "NEWS_DIR", "bar_ts": 0},
    }
    open_pos = [{"type": "SELL", "comment": "XAUUSDc_SYSB_H1"}]
    approved, skipped = select_executable_signals(
        engine_signals=sigs,
        open_positions=open_pos,
        last_bar_ts_by_tag={},
        max_open_positions=5,
        max_same_dir_positions=1,
    )
    assert approved == []
    assert any("SAME_DIR_CAP" in r for _, r in skipped)

    approved2, skipped2 = select_executable_signals(
        engine_signals=sigs,
        open_positions=[],
        last_bar_ts_by_tag={},
        max_open_positions=5,
        max_same_dir_positions=1,
    )
    assert len(approved2) == 1
    assert any("SAME_DIR_CAP" in r for _, r in skipped2)

    approved3, _ = select_executable_signals(
        engine_signals=sigs,
        open_positions=[],
        last_bar_ts_by_tag={},
        max_open_positions=5,
        max_same_dir_positions=None,
    )
    assert len(approved3) == 3


def test_standard_cent_env_aplus_and_risk_caps():
    env_path = os.path.join(os.path.dirname(os.path.dirname(__file__)), "profiles", "standard-cent.env")
    kv = {}
    with open(env_path, "r", encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if not line or line.startswith("#") or "=" not in line:
                continue
            k, v = line.split("=", 1)
            kv[k.strip()] = v.strip()
    assert kv["PATTERNS55_D1_TREND_FILTER_ENABLED"] == "true"
    assert kv["XAU_MAX_SAME_DIR_POSITIONS"] == "1"
    assert kv["UNDERWATER_ENTRY_LOCK_ENABLED"] == "true"
    assert float(kv["MAX_RISK_PER_TRADE_PCT"]) <= 0.045
    assert float(kv["HARD_MAX_DD_PCT"]) == 0.30
