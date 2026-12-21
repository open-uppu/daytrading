"""Entry-readiness observability: math, checklist, log line, JSONL, no side effects."""
from __future__ import annotations

import json
import math
from copy import deepcopy
from pathlib import Path

import pandas as pd
import pytest

from agents.entry_readiness import (
    append_readiness_jsonl,
    compute_strategy_readiness,
    emit_entry_readiness,
    format_readiness_log_line,
    log_specialist_readiness,
    readiness_pct,
)
from mt5.bridge_server import MarketDataStale


def _buy_snapshot(**overrides):
    snap = {
        "close": 2650.0,
        "ema20": 2648.0,
        "ema50": 2640.0,
        "ema200": 2600.0,
        "prev_ema20": 2639.0,
        "prev_ema50": 2640.0,
        "rsi": 55.0,
        "atr": 8.0,
    }
    snap.update(overrides)
    return snap


def _sell_snapshot(**overrides):
    snap = {
        "close": 2550.0,
        "ema20": 2552.0,
        "ema50": 2560.0,
        "ema200": 2600.0,
        "prev_ema20": 2561.0,
        "prev_ema50": 2560.0,
        "rsi": 45.0,
        "atr": 8.0,
    }
    snap.update(overrides)
    return snap


def test_readiness_pct_math_zero_partial_full():
    assert readiness_pct(0, 6) == 0
    assert readiness_pct(4, 6) == 67
    assert readiness_pct(6, 6) == 100
    assert readiness_pct(0, 0) is None


def test_buy_bias_passed_and_missing_conditions():
    # Cross missing, macro + RSI pass -> BUY bias with 2/3 strategy conditions.
    result = compute_strategy_readiness(
        _buy_snapshot(prev_ema20=2645.0, prev_ema50=2640.0, ema20=2648.0, ema50=2640.0)
    )
    assert result["bias"] == "BUY"
    assert result["passed_conditions"] == ["macro_trend", "rsi_confirm"]
    assert result["missing_conditions"] == ["mtf_cross"]
    assert result["passed_count"] == 2
    assert result["total_count"] == 3
    assert result["readiness_pct"] == 67


def test_sell_bias_passed_and_missing_conditions():
    result = compute_strategy_readiness(
        _sell_snapshot(prev_ema20=2555.0, prev_ema50=2560.0, ema20=2552.0, ema50=2560.0)
    )
    assert result["bias"] == "SELL"
    assert result["passed_conditions"] == ["macro_trend", "rsi_confirm"]
    assert result["missing_conditions"] == ["mtf_cross"]
    assert result["passed_count"] == 2
    assert result["total_count"] == 3
    assert result["readiness_pct"] == 67


def test_full_buy_setup_is_100_percent():
    result = compute_strategy_readiness(_buy_snapshot())
    assert result["bias"] == "BUY"
    assert result["missing_conditions"] == []
    assert result["passed_conditions"] == ["mtf_cross", "macro_trend", "rsi_confirm"]
    assert result["readiness_pct"] == 100


def test_zero_percent_when_no_buy_or_sell_condition_passes():
    result = compute_strategy_readiness(
        {
            "close": 2500.0,
            "ema20": 2500.0,
            "ema50": 2500.0,
            "ema200": 2500.0,
            "prev_ema20": 2500.0,
            "prev_ema50": 2500.0,
            "rsi": 20.0,
            "atr": 5.0,
        }
    )
    assert result["passed_count"] == 0
    assert result["readiness_pct"] == 0
    assert set(result["missing_conditions"]) == {"mtf_cross", "macro_trend", "rsi_confirm"}


def test_readable_log_line_format():
    from datetime import datetime, timedelta, timezone

    bangkok = timezone(timedelta(hours=7))
    line = format_readiness_log_line(
        symbol="BTCUSDc",
        bias="SELL",
        readiness_pct_value=33,
        passed_count=2,
        total_count=6,
        passed_conditions=["macro_trend", "news"],
        missing_conditions=["mtf_cross", "rsi_confirm", "sr_obstacle", "chase"],
        decision="HOLD",
        now=datetime(2026, 12, 21, 5, 53, tzinfo=bangkok),
    )
    assert line == (
        "[ENTRY-READINESS] 05:53 BTC SELL 33% (2/6) | "
        "✓เทรนด์ ✓ข่าว ✗โมเมนตัม ✗RSI ✗แนวรับ/ต้าน ✗ไล่ราคา | "
        "HOLD | ขาด โมเมนตัม, RSI, แนวรับ/ต้าน, ไล่ราคา"
    )
    assert "\n" not in line
    assert "{" not in line and "}" not in line


def test_readable_log_line_short_symbol_percent_and_badges():
    line = format_readiness_log_line(
        symbol="XAUUSDc",
        bias="BUY",
        readiness_pct_value=57,
        passed_count=4,
        total_count=7,
        passed_conditions=["macro_trend", "rsi_confirm", "news", "chase"],
        missing_conditions=["mtf_cross", "sr_obstacle", "market_closed"],
        decision="HOLD",
    )
    assert "\n" not in line
    assert "XAU" in line
    assert "XAUUSDc" not in line
    assert "57%" in line
    assert "✓" in line and "✗" in line
    assert "{" not in line and "}" not in line
    assert line.startswith("[ENTRY-READINESS]")


def test_readable_log_line_thai_summaries():
    ready = format_readiness_log_line(
        symbol="BTCUSD",
        bias="BUY",
        readiness_pct_value=100,
        passed_count=3,
        total_count=3,
        passed_conditions=["mtf_cross", "macro_trend", "rsi_confirm"],
        missing_conditions=[],
        decision="BUY",
    )
    one = format_readiness_log_line(
        symbol="ETHUSDc",
        bias="SELL",
        readiness_pct_value=67,
        passed_count=2,
        total_count=3,
        passed_conditions=["macro_trend", "rsi_confirm"],
        missing_conditions=["mtf_cross"],
        decision="HOLD",
    )
    many = format_readiness_log_line(
        symbol="BTCUSDc",
        bias="SELL",
        readiness_pct_value=33,
        passed_count=2,
        total_count=6,
        passed_conditions=["macro_trend", "news"],
        missing_conditions=["mtf_cross", "rsi_confirm"],
        decision="HOLD",
    )
    unscored = format_readiness_log_line(
        symbol="XAUUSDc",
        bias="NEUTRAL",
        readiness_pct_value=None,
        passed_count=0,
        total_count=0,
        passed_conditions=[],
        missing_conditions=["market_closed"],
        decision="HOLD",
    )
    assert "พร้อมเข้า" in ready
    assert "ขาดแค่" in one
    assert "ขาด " in many
    assert "ยังประเมินไม่ได้" in unscored
    assert "n/a" in unscored
    for line in (ready, one, many, unscored):
        assert "\n" not in line
        assert "{" not in line and "}" not in line


def test_emit_jsonl_keeps_english_schema(tmp_path):
    record = emit_entry_readiness(
        journal_dir=tmp_path,
        symbol="BTCUSD",
        timeframe="M15",
        strategy="MTF_Momentum_Cross_D",
        snapshot=_buy_snapshot(),
        decision_result={"status": "WAITING_FOR_SETUP", "action": "HOLD", "reason": "Waiting for setup confirmation"},
    )
    assert record is not None
    log_path = tmp_path / "entry_readiness.jsonl"
    stored = json.loads(log_path.read_text(encoding="utf-8").splitlines()[-1])
    for key in (
        "ts",
        "symbol",
        "timeframe",
        "strategy",
        "bias",
        "readiness_pct",
        "passed_count",
        "total_count",
        "passed_conditions",
        "missing_conditions",
        "decision",
        "reason",
    ):
        assert key in stored
    assert stored["passed_conditions"] == ["mtf_cross", "macro_trend", "rsi_confirm"]
    assert stored["missing_conditions"] == []
    assert stored["symbol"] == "BTCUSD"


def test_jsonl_append_writes_one_object_and_accumulates(tmp_path):
    path = tmp_path / "entry_readiness.jsonl"
    first = {
        "ts": "2026-12-20T22:40:00+07:00",
        "symbol": "XAUUSD",
        "decision": "HOLD",
        "readiness_pct": 67,
    }
    second = {
        "ts": "2026-12-20T22:40:15+07:00",
        "symbol": "BTCUSD",
        "decision": "HOLD",
        "readiness_pct": 33,
    }
    append_readiness_jsonl(path, first)
    append_readiness_jsonl(path, second)
    lines = path.read_text(encoding="utf-8").splitlines()
    assert len(lines) == 2
    assert json.loads(lines[0])["symbol"] == "XAUUSD"
    assert json.loads(lines[1])["symbol"] == "BTCUSD"


def test_emit_swallows_unwritable_path_and_malformed_inputs(tmp_path):
    decision = {"status": "WAITING_FOR_SETUP", "action": "HOLD", "reason": "Waiting for setup confirmation"}
    before = deepcopy(decision)
    blocked = tmp_path / "not_a_dir"
    blocked.write_text("nope", encoding="utf-8")
    emit_entry_readiness(
        journal_dir=blocked,
        symbol="XAUUSD",
        timeframe="M15",
        strategy="MTF_Momentum_Cross_D",
        snapshot={"close": math.nan, "rsi": "bad"},
        decision_result=decision,
    )
    assert decision == before

    emit_entry_readiness(
        journal_dir=tmp_path,
        symbol="BTCUSD",
        timeframe="M15",
        strategy="MTF_Momentum_Cross_D",
        snapshot=None,
        decision_result=decision,
        early_exit_reason="MARKET_CLOSED",
    )
    assert decision == before
    log_path = tmp_path / "entry_readiness.jsonl"
    assert log_path.exists()
    record = json.loads(log_path.read_text(encoding="utf-8").splitlines()[-1])
    assert record["decision"] == "HOLD"
    assert record["reason"] == "MARKET_CLOSED"
    assert record["readiness_pct"] is None
    assert record["missing_conditions"] == ["market_closed"]


def test_readiness_computation_does_not_mutate_signal_or_df():
    df = pd.DataFrame(
        {
            "open": [100.0] * 60,
            "high": [101.0] * 60,
            "low": [99.0] * 60,
            "close": [100.0 + (i * 0.1) for i in range(60)],
            "volume": [10] * 60,
        }
    )
    signal = {"action": "HOLD", "reason": "Waiting for setup confirmation"}
    df_before = df.copy(deep=True)
    signal_before = deepcopy(signal)
    compute_strategy_readiness(df=df, signal=signal)
    pd.testing.assert_frame_equal(df, df_before)
    assert signal == signal_before


def _ohlc_bars(n=60, start=2600.0):
    bars = []
    for i in range(n):
        close = start + (i * 0.4)
        bars.append(
            {
                "timestamp": 1_700_000_000 + (i * 900),
                "open": close - 0.2,
                "high": close + 0.8,
                "low": close - 0.8,
                "close": close,
                "volume": 100,
            }
        )
    return bars


class _StaleBroker:
    def __init__(self, bars=None, fail_http=False):
        self.base_url = "http://bridge:8000"
        self._broker_symbol_cache = {"XAUUSD": "XAUUSDc"}
        self.bars = bars
        self.fail_http = fail_http
        self.http_calls = []

    def get_market_data(self, symbol="XAUUSD", timeframe="M15", bars=250):
        raise MarketDataStale(
            "Live market data stale for XAUUSD:M15 (no new tick for 1946.5s, limit 90s)."
        )


class _StaleAgent:
    def __init__(self, journal_dir, broker):
        self.symbol = "XAUUSD"
        self.timeframe = "M15"
        self.strategy_name = "MTF_Momentum_Cross_D"
        self.journal_dir = journal_dir
        self.broker = broker

    def _entry_quality_block_reason(self, *args, **kwargs):
        return None

    def _sr_obstacle_block_reason(self, *args, **kwargs):
        return None

    def _chase_block_reason(self, *args, **kwargs):
        return None


def _market_closed_result():
    return {
        "status": "MARKET_CLOSED",
        "action": "HOLD",
        "reason": "Live market data stale for XAUUSD:M15 (no new tick for 1946.5s, limit 90s).",
    }


def test_stale_feed_uses_cached_bars_for_numeric_readiness(tmp_path, monkeypatch):
    broker = _StaleBroker(bars=_ohlc_bars())
    agent = _StaleAgent(tmp_path / "xauusd", broker)
    decision = _market_closed_result()
    before = deepcopy(decision)

    class _Resp:
        status_code = 200

        def json(self):
            return {"bars": broker.bars, "received_at": 1.0, "changed_at": 1.0}

    def fake_get(url, params=None, timeout=None):
        broker.http_calls.append({"url": url, "params": params, "timeout": timeout})
        return _Resp()

    monkeypatch.setattr("httpx.get", fake_get)
    log_specialist_readiness(agent, decision)
    assert decision == before

    log_path = tmp_path / "entry_readiness.jsonl"
    record = json.loads(log_path.read_text(encoding="utf-8").splitlines()[-1])
    assert isinstance(record["readiness_pct"], int)
    assert record["decision"] == "HOLD"
    assert str(record["reason"]).startswith("MARKET_CLOSED")
    assert "market_closed" in record["missing_conditions"]
    assert record["data_stale"] is True
    strategy_names = {"mtf_cross", "macro_trend", "rsi_confirm"}
    seen = set(record["passed_conditions"]) | set(record["missing_conditions"])
    assert strategy_names & seen
    assert all("stale for" not in item for item in record["missing_conditions"])
    assert broker.http_calls
    assert broker.http_calls[0]["url"].endswith("/api/mt5/bars")
    assert broker.http_calls[0]["timeout"] == 3.0


def test_stale_feed_without_cached_bars_keeps_na(tmp_path, monkeypatch):
    broker = _StaleBroker(bars=[])
    agent = _StaleAgent(tmp_path / "xauusd", broker)
    decision = _market_closed_result()

    class _Resp:
        status_code = 200

        def json(self):
            return {"bars": [], "received_at": None}

    monkeypatch.setattr("httpx.get", lambda *args, **kwargs: _Resp())
    log_specialist_readiness(agent, decision)

    record = json.loads((tmp_path / "entry_readiness.jsonl").read_text(encoding="utf-8").splitlines()[-1])
    assert record["readiness_pct"] is None
    assert record["decision"] == "HOLD"
    assert str(record["reason"]).startswith("MARKET_CLOSED")
    assert record["missing_conditions"] == ["market_closed"]


def test_stale_feed_fallback_http_failure_never_raises(tmp_path, monkeypatch):
    broker = _StaleBroker(fail_http=True)
    agent = _StaleAgent(tmp_path / "xauusd", broker)
    decision = _market_closed_result()
    before = deepcopy(decision)

    def boom(*args, **kwargs):
        raise RuntimeError("bridge unreachable")

    monkeypatch.setattr("httpx.get", boom)
    log_specialist_readiness(agent, decision)
    assert decision == before
    record = json.loads((tmp_path / "entry_readiness.jsonl").read_text(encoding="utf-8").splitlines()[-1])
    assert record["readiness_pct"] is None
    assert record["missing_conditions"] == ["market_closed"]
