"""Chart-pattern detection, fail-open logging, and Cent 5s scan interval."""
from __future__ import annotations

import json
from copy import deepcopy
from pathlib import Path

import pandas as pd
import pytest

from agents.chart_patterns import detect_chart_pattern, format_pattern_tag
from agents.entry_readiness import emit_entry_readiness, format_readiness_log_line

ROOT = Path(__file__).resolve().parents[1]
COMPOSE_PATH = ROOT / "docker-compose.profiles.yml"

REQUIRED_JSONL_KEYS = (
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
)


def _ohlc_from_closes(closes, wick=0.25):
    rows = []
    prev = float(closes[0])
    for close in closes:
        close = float(close)
        open_px = prev
        high = max(open_px, close) + wick
        low = min(open_px, close) - wick
        rows.append({"open": open_px, "high": high, "low": low, "close": close, "volume": 100})
        prev = close
    return pd.DataFrame(rows)


def _interpolate(waypoints, steps=8):
    closes = []
    for start, end in zip(waypoints, waypoints[1:]):
        for i in range(steps):
            t = i / float(steps)
            closes.append(start + (end - start) * t)
    closes.append(float(waypoints[-1]))
    return closes


def _pad(closes, n=12, drift=0.0):
    last = float(closes[-1])
    extra = [last + drift * (i + 1) for i in range(n)]
    return list(closes) + extra


def head_shoulders_df():
    closes = _interpolate([100.0, 112.0, 104.0, 122.0, 104.0, 112.0, 103.0], steps=8)
    return _ohlc_from_closes(_pad(closes, n=10, drift=-0.05))


def inverse_head_shoulders_df():
    closes = _interpolate([120.0, 108.0, 116.0, 98.0, 116.0, 108.0, 117.0], steps=8)
    return _ohlc_from_closes(_pad(closes, n=10, drift=0.05))


def bull_flag_df():
    pole = _interpolate([100.0, 128.0], steps=28)
    flag = _interpolate([128.0, 124.5, 126.0, 123.8, 125.2], steps=5)
    return _ohlc_from_closes(pole + flag[1:] + [124.8, 124.4, 124.9, 124.2])


def bear_flag_df():
    pole = _interpolate([130.0, 102.0], steps=28)
    flag = _interpolate([102.0, 105.5, 104.0, 106.2, 104.8], steps=5)
    return _ohlc_from_closes(pole + flag[1:] + [105.2, 105.6, 105.1, 105.8])


def ascending_triangle_df():
    closes = _interpolate(
        [100.0, 118.0, 106.0, 118.1, 109.0, 117.9, 112.0, 118.0, 114.5],
        steps=7,
    )
    return _ohlc_from_closes(_pad(closes, n=8, drift=0.02))


def descending_triangle_df():
    closes = _interpolate(
        [120.0, 102.0, 114.0, 102.1, 111.0, 101.9, 108.0, 102.0, 105.5],
        steps=7,
    )
    return _ohlc_from_closes(_pad(closes, n=8, drift=-0.02))


def symmetrical_triangle_df():
    closes = _interpolate(
        [100.0, 120.0, 102.0, 116.0, 106.0, 113.0, 108.5, 111.5, 109.5],
        steps=7,
    )
    return _ohlc_from_closes(_pad(closes, n=8, drift=0.0))


def flat_df(n=80):
    return _ohlc_from_closes([100.0 + ((i % 3) - 1) * 0.05 for i in range(n)], wick=0.08)


def _buy_snapshot():
    return {
        "close": 2650.0,
        "ema20": 2648.0,
        "ema50": 2640.0,
        "ema200": 2600.0,
        "prev_ema20": 2639.0,
        "prev_ema50": 2640.0,
        "rsi": 55.0,
        "atr": 8.0,
    }


@pytest.mark.parametrize(
    "builder,name,label_th,bias",
    [
        (head_shoulders_df, "head_shoulders", "หัวไหล่", "BEAR"),
        (inverse_head_shoulders_df, "inverse_head_shoulders", "หัวไหล่กลับหัว", "BULL"),
        (bull_flag_df, "bull_flag", "ธงขาขึ้น", "BULL"),
        (bear_flag_df, "bear_flag", "ธงขาลง", "BEAR"),
        (ascending_triangle_df, "ascending_triangle", "สามเหลี่ยมขาขึ้น", "BULL"),
        (descending_triangle_df, "descending_triangle", "สามเหลี่ยมขาลง", "BEAR"),
        (symmetrical_triangle_df, "symmetrical_triangle", "สามเหลี่ยมสมมาตร", "NEUTRAL"),
    ],
)
def test_detects_named_pattern(builder, name, label_th, bias):
    df = builder()
    before = df.copy(deep=True)
    result = detect_chart_pattern(df)
    pd.testing.assert_frame_equal(df, before)
    assert result is not None
    assert result["name"] == name
    assert result["label_th"] == label_th
    assert result["bias"] == bias
    assert 0.0 < float(result["confidence"]) <= 1.0
    assert format_pattern_tag(result) == f"แพทเทิร์น: {label_th} ({bias})"


def test_flat_series_has_no_pattern():
    assert detect_chart_pattern(flat_df()) is None
    assert format_pattern_tag(None) == ""


@pytest.mark.parametrize(
    "payload",
    [
        None,
        pd.DataFrame(),
        pd.DataFrame({"open": [1.0] * 10, "high": [1.1] * 10, "low": [0.9] * 10, "close": [1.0] * 10}),
        pd.DataFrame({"close": [1.0] * 40}),
        pd.DataFrame(
            {
                "open": [1.0] * 40,
                "high": [float("nan")] * 40,
                "low": [0.9] * 40,
                "close": [1.0] * 40,
            }
        ),
        "not-a-frame",
        [{"open": 1, "high": 2, "low": 0, "close": 1}],
        pd.DataFrame({"open": ["x"] * 40, "high": ["y"] * 40, "low": ["z"] * 40, "close": ["w"] * 40}),
    ],
)
def test_fail_open_on_bad_input(payload):
    assert detect_chart_pattern(payload) is None


def test_format_readiness_log_line_appends_pattern_tag_and_keeps_radar():
    line = format_readiness_log_line(
        symbol="XAUUSDc",
        bias="SELL",
        readiness_pct_value=33,
        passed_count=2,
        total_count=6,
        passed_conditions=["macro_trend"],
        missing_conditions=["mtf_cross"],
        decision="HOLD",
        radar_note="⚠ข่าวด่วน: FOMC",
        pattern_tag="แพทเทิร์น: หัวไหล่ (BEAR)",
    )
    assert "⚠ข่าวด่วน: FOMC" in line
    assert "แพทเทิร์น: หัวไหล่ (BEAR)" in line
    assert "\n" not in line


def test_emit_logs_pattern_and_jsonl_field(tmp_path, caplog):
    df = head_shoulders_df()
    decision = {"status": "WAITING_FOR_SETUP", "action": "HOLD", "reason": "Waiting for setup confirmation"}
    before = deepcopy(decision)
    with caplog.at_level("INFO", logger="specialist_agent"):
        record = emit_entry_readiness(
            journal_dir=tmp_path,
            symbol="XAUUSD",
            timeframe="M15",
            strategy="MTF_Momentum_Cross_D",
            snapshot=_buy_snapshot(),
            decision_result=decision,
            df=df,
        )
    assert decision == before
    assert record is not None
    assert record["decision"] == "HOLD"
    assert record["chart_pattern"]["name"] == "head_shoulders"
    stored = json.loads((tmp_path / "entry_readiness.jsonl").read_text(encoding="utf-8").splitlines()[-1])
    for key in REQUIRED_JSONL_KEYS:
        assert key in stored
    assert stored["chart_pattern"]["label_th"] == "หัวไหล่"
    assert stored["chart_pattern"]["bias"] == "BEAR"
    assert stored["passed_conditions"] == ["mtf_cross", "macro_trend", "rsi_confirm"]
    joined = " ".join(caplog.messages)
    assert "แพทเทิร์น: หัวไหล่ (BEAR)" in joined
    assert "[ENTRY-READINESS]" in joined


def test_emit_without_pattern_keeps_null_chart_pattern(tmp_path):
    record = emit_entry_readiness(
        journal_dir=tmp_path,
        symbol="BTCUSD",
        timeframe="M15",
        strategy="MTF_Momentum_Cross_D",
        snapshot=_buy_snapshot(),
        decision_result={"status": "WAITING_FOR_SETUP", "action": "HOLD", "reason": "Waiting for setup confirmation"},
        df=flat_df(),
    )
    assert record is not None
    assert record["chart_pattern"] is None
    stored = json.loads((tmp_path / "entry_readiness.jsonl").read_text(encoding="utf-8").splitlines()[-1])
    assert stored["chart_pattern"] is None
    for key in REQUIRED_JSONL_KEYS:
        assert key in stored


def _service_command(text: str, service: str) -> str:
    lines = text.splitlines()
    start = None
    for i, line in enumerate(lines):
        if line == f"  {service}:":
            start = i
            break
    assert start is not None, f"missing service {service}"
    for line in lines[start + 1 :]:
        if line.startswith("  ") and not line.startswith("    ") and line.endswith(":"):
            break
        stripped = line.strip()
        if stripped.startswith("command:"):
            return stripped
    raise AssertionError(f"missing command for {service}")


def test_compose_squad_cent_interval_is_5_and_squad_stays_15():
    text = COMPOSE_PATH.read_text(encoding="utf-8")
    cent = _service_command(text, "squad_cent")
    usd = _service_command(text, "squad")
    assert "--interval=5" in cent
    assert "--interval=15" not in cent
    assert "--interval=15" in usd
    assert "--interval=5" not in usd
