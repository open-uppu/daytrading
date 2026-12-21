"""GB-120 Go arena fail-open bridge: 5/6 mtf_cross override rules."""

from __future__ import annotations

import json
from datetime import datetime, timedelta, timezone
from pathlib import Path

import pandas as pd
import pytest

from agents.gold_agent import GoldSpecialistAgent
from config import config


BANGKOK = timezone(timedelta(hours=7))


def _gold(tmp_path: Path) -> GoldSpecialistAgent:
    return GoldSpecialistAgent(
        broker_mode="paper",
        initial_balance=1000.0,
        timeframe="M15",
        journal_dir=tmp_path / "xauusd",
    )


def _hold_signal() -> dict:
    return {"action": "HOLD", "reason": "Waiting for MTF momentum cross"}


def _ready_5_of_6(bias: str = "BUY") -> dict:
    return {
        "bias": bias,
        "passed_count": 5,
        "total_count": 6,
        "passed_conditions": ["macro_trend", "rsi_confirm", "news", "sr_obstacle", "chase"],
        "missing_conditions": ["mtf_cross"],
    }


def _write_signal(path: Path, **overrides) -> None:
    now = datetime.now(BANGKOK).isoformat()
    row = {
        "regime": "BREAKOUT_SQUEEZE",
        "consensus_direction": "BUY",
        "confidence": 0.72,
        "veto_reason": "",
        "active_count": 4,
        "gated_count": 12,
        "risk_cap_pct": 0.012,
    }
    row.update(overrides.pop("row", {}))
    payload = {
        "ts": overrides.pop("ts", now),
        "symbols": {"XAUUSDc": row, "XAUUSD": row},
    }
    payload.update(overrides)
    path.write_text(json.dumps(payload), encoding="utf-8")


def _enable_bridge(monkeypatch, path: Path) -> None:
    monkeypatch.setattr(config, "go_arena_bridge_enabled", True)
    monkeypatch.setattr(config, "go_arena_signal_path", str(path))
    monkeypatch.setattr(config, "go_arena_ttl_sec", 60)
    monkeypatch.setattr(config, "go_arena_min_conf", 0.60)
    monkeypatch.setattr(config, "go_arena_breakout_risk_scale", 0.75)


def _promote(agent, monkeypatch, readiness=None):
    snapshot = readiness if readiness is not None else _ready_5_of_6()
    monkeypatch.setattr(agent, "_go_arena_six_gate_readiness", lambda df: snapshot)
    dummy = pd.DataFrame({"close": [1.0] * 60})
    return agent._maybe_apply_go_arena_bridge(_hold_signal(), dummy)


def test_config_defaults_keep_bridge_off_and_safe():
    assert config.go_arena_bridge_enabled is False
    assert config.go_arena_signal_path == "/app/journal/go_arena_signal.json"
    assert config.go_arena_ttl_sec == 60
    assert config.go_arena_min_conf == 0.60
    assert config.go_arena_breakout_risk_scale == 0.75


def test_standard_cent_env_enables_go_arena_bridge():
    text = Path("profiles/standard-cent.env").read_text(encoding="utf-8")
    assert "GO_ARENA_BRIDGE_ENABLED=true" in text
    assert "GO_ARENA_SIGNAL_PATH=/app/journal/go_arena_signal.json" in text
    assert "GO_ARENA_TTL_SEC=60" in text
    assert "GO_ARENA_MIN_CONF=0.60" in text
    assert "GO_ARENA_BREAKOUT_RISK_SCALE=0.75" in text


def test_case1_fresh_breakout_squeeze_promotes_with_risk_scale(monkeypatch, tmp_path):
    path = tmp_path / "go_arena_signal.json"
    _write_signal(path, row={"regime": "BREAKOUT_SQUEEZE", "consensus_direction": "BUY", "confidence": 0.72})
    _enable_bridge(monkeypatch, path)
    gold = _gold(tmp_path)
    out = _promote(gold, monkeypatch)
    assert out["action"] == "BUY"
    assert "[GO-ARENA-BREAKOUT]" in str(out.get("reason", ""))
    assert out.get("risk_scale") == pytest.approx(0.75)
    assert gold._go_arena_risk_multiplier(out) == pytest.approx(0.75)


def test_case2_trending_matching_5_of_6_promotes(monkeypatch, tmp_path):
    path = tmp_path / "go_arena_signal.json"
    _write_signal(path, row={"regime": "TRENDING", "consensus_direction": "SELL", "confidence": 0.81})
    _enable_bridge(monkeypatch, path)
    gold = _gold(tmp_path)
    out = _promote(gold, monkeypatch, _ready_5_of_6("SELL"))
    assert out["action"] == "SELL"
    assert "[GO-ARENA-BREAKOUT]" in str(out.get("reason", ""))
    assert out.get("risk_scale") == pytest.approx(0.75)


def test_case3_sideways_ranging_stays_hold(monkeypatch, tmp_path):
    path = tmp_path / "go_arena_signal.json"
    _write_signal(path, row={"regime": "SIDEWAYS_RANGING", "consensus_direction": "BUY", "confidence": 0.90})
    _enable_bridge(monkeypatch, path)
    gold = _gold(tmp_path)
    out = _promote(gold, monkeypatch)
    assert out["action"] == "HOLD"


def test_case4_news_pause_or_veto_stays_hold(monkeypatch, tmp_path):
    path = tmp_path / "go_arena_signal.json"
    _enable_bridge(monkeypatch, path)
    gold = _gold(tmp_path)

    _write_signal(path, row={"regime": "NEWS_OR_WIDE_SPREAD_PAUSE", "consensus_direction": "BUY", "confidence": 0.90})
    assert _promote(gold, monkeypatch)["action"] == "HOLD"

    _write_signal(
        path,
        row={
            "regime": "BREAKOUT_SQUEEZE",
            "consensus_direction": "BUY",
            "confidence": 0.90,
            "veto_reason": "conflict veto: opposing high-confidence active signal",
        },
    )
    assert _promote(gold, monkeypatch)["action"] == "HOLD"


def test_case5_stale_json_stays_hold(monkeypatch, tmp_path):
    path = tmp_path / "go_arena_signal.json"
    stale = (datetime.now(BANGKOK) - timedelta(seconds=120)).isoformat()
    _write_signal(path, ts=stale, row={"regime": "BREAKOUT_SQUEEZE", "consensus_direction": "BUY", "confidence": 0.90})
    _enable_bridge(monkeypatch, path)
    gold = _gold(tmp_path)
    assert _promote(gold, monkeypatch)["action"] == "HOLD"


def test_case6_missing_or_corrupt_json_fail_open_hold(monkeypatch, tmp_path):
    missing = tmp_path / "missing_go_arena_signal.json"
    _enable_bridge(monkeypatch, missing)
    gold = _gold(tmp_path)
    assert _promote(gold, monkeypatch)["action"] == "HOLD"

    corrupt = tmp_path / "go_arena_signal.json"
    corrupt.write_text("{not-json", encoding="utf-8")
    monkeypatch.setattr(config, "go_arena_signal_path", str(corrupt))
    assert _promote(gold, monkeypatch)["action"] == "HOLD"


def test_case7_opposite_direction_or_low_confidence_stays_hold(monkeypatch, tmp_path):
    path = tmp_path / "go_arena_signal.json"
    _enable_bridge(monkeypatch, path)
    gold = _gold(tmp_path)

    _write_signal(path, row={"regime": "TRENDING", "consensus_direction": "SELL", "confidence": 0.90})
    assert _promote(gold, monkeypatch, _ready_5_of_6("BUY"))["action"] == "HOLD"

    _write_signal(path, row={"regime": "TRENDING", "consensus_direction": "BUY", "confidence": 0.59})
    assert _promote(gold, monkeypatch, _ready_5_of_6("BUY"))["action"] == "HOLD"


def test_case8_missing_other_than_mtf_cross_stays_hold(monkeypatch, tmp_path):
    path = tmp_path / "go_arena_signal.json"
    _write_signal(path, row={"regime": "BREAKOUT_SQUEEZE", "consensus_direction": "BUY", "confidence": 0.90})
    _enable_bridge(monkeypatch, path)
    gold = _gold(tmp_path)

    rsi_missing = {
        "bias": "BUY",
        "passed_count": 5,
        "total_count": 6,
        "passed_conditions": ["mtf_cross", "macro_trend", "news", "sr_obstacle", "chase"],
        "missing_conditions": ["rsi_confirm"],
    }
    assert _promote(gold, monkeypatch, rsi_missing)["action"] == "HOLD"

    four_of_six = {
        "bias": "BUY",
        "passed_count": 4,
        "total_count": 6,
        "passed_conditions": ["macro_trend", "rsi_confirm", "news", "sr_obstacle"],
        "missing_conditions": ["mtf_cross", "chase"],
    }
    assert _promote(gold, monkeypatch, four_of_six)["action"] == "HOLD"


def test_disabled_bridge_never_promotes(monkeypatch, tmp_path):
    path = tmp_path / "go_arena_signal.json"
    _write_signal(path)
    monkeypatch.setattr(config, "go_arena_bridge_enabled", False)
    monkeypatch.setattr(config, "go_arena_signal_path", str(path))
    gold = _gold(tmp_path)
    assert _promote(gold, monkeypatch)["action"] == "HOLD"
