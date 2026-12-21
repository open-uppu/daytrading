"""DAILY_TARGET_PCT env override, safe fallback, and dynamic goal labels."""
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[1]
DEFAULT_TARGET = 0.03


def _parse_env_file(path: Path) -> dict:
    values = {}
    for raw in path.read_text(encoding="utf-8").splitlines():
        line = raw.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        key, value = line.split("=", 1)
        values[key.strip()] = value.strip()
    return values


@pytest.fixture
def isolated_trading_config(monkeypatch, tmp_path):
    """Build TradingConfig without the process env or the repo .env file."""
    monkeypatch.chdir(tmp_path)
    monkeypatch.delenv("DAILY_TARGET_PCT", raising=False)

    from config import TradingConfig

    def _make(daily_target_pct=None):
        if daily_target_pct is None:
            monkeypatch.delenv("DAILY_TARGET_PCT", raising=False)
        else:
            monkeypatch.setenv("DAILY_TARGET_PCT", str(daily_target_pct))
        return TradingConfig(_env_file=None)

    return _make


def test_daily_target_pct_defaults_to_three_percent_when_env_unset(isolated_trading_config):
    cfg = isolated_trading_config()
    assert cfg.daily_target_pct == DEFAULT_TARGET
    assert cfg.daily_target_hard_pct == 0.20


def test_daily_target_pct_reads_env_override(isolated_trading_config):
    cfg = isolated_trading_config("0.05")
    assert cfg.daily_target_pct == 0.05
    assert cfg.daily_target_hard_pct == 0.20


@pytest.mark.parametrize(
    "raw",
    ["abc", "nope", "-0.01", "-1", "0", "0.0", "", "   "],
)
def test_invalid_daily_target_pct_falls_back_without_crashing(isolated_trading_config, raw):
    cfg = isolated_trading_config(raw)
    assert cfg.daily_target_pct == DEFAULT_TARGET


def test_goal_label_formats_configured_percent():
    from agents.squad_manager import format_daily_goal_label

    assert format_daily_goal_label(0.05) == "Goal 5%"
    assert format_daily_goal_label(0.05, lang="th") == "เป้าหมาย 5%"
    assert format_daily_goal_label(0.03) == "Goal 3%"
    assert format_daily_goal_label(0.03, lang="th") == "เป้าหมาย 3%"
    assert format_daily_goal_label(0.075) == "Goal 7.5%"
    assert format_daily_goal_label(0.075, lang="th") == "เป้าหมาย 7.5%"


def test_standard_cent_profile_sets_five_percent(isolated_trading_config):
    parsed = _parse_env_file(ROOT / "profiles" / "standard-cent.env")
    assert parsed.get("DAILY_TARGET_PCT") == "0.05"
    cfg = isolated_trading_config(parsed["DAILY_TARGET_PCT"])
    assert cfg.daily_target_pct == 0.05


def test_standard_usd_profile_keeps_three_percent(isolated_trading_config):
    parsed = _parse_env_file(ROOT / "profiles" / "standard-usd.env")
    assert parsed.get("DAILY_TARGET_PCT") == "0.03"
    cfg = isolated_trading_config(parsed["DAILY_TARGET_PCT"])
    assert cfg.daily_target_pct == 0.03
