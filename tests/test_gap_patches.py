"""GB-118 gap patches: risk caps, spread cap, news-spike breaker."""

from __future__ import annotations

import json
from datetime import datetime, timedelta, timezone
from pathlib import Path

from agents.gold_agent import GoldSpecialistAgent
from agents.btc_agent import BtcSpecialistAgent
from config import config
from risk.manager import DailySessionTracker, RiskManager


def _gold(tmp_path: Path) -> GoldSpecialistAgent:
    return GoldSpecialistAgent(
        broker_mode="paper",
        initial_balance=1000.0,
        timeframe="M15",
        journal_dir=tmp_path / "xauusd",
    )


def _btc(tmp_path: Path) -> BtcSpecialistAgent:
    return BtcSpecialistAgent(
        broker_mode="paper",
        initial_balance=1000.0,
        timeframe="M15",
        journal_dir=tmp_path / "btcusd",
    )


def test_standard_cent_env_declares_gap_patch_thresholds():
    text = Path("profiles/standard-cent.env").read_text(encoding="utf-8")
    assert "MAX_RISK_PER_TRADE_PCT=0.012" in text
    assert "HARD_DAILY_LOSS_CAP_PCT=0.03" in text
    assert "HARD_MAX_DD_PCT=0.12" in text
    assert "SPREAD_CAP_MULTIPLIER=2.5" in text
    assert "XAU_NORMAL_SPREAD=0.25" in text
    assert "BTC_NORMAL_SPREAD=12.0" in text


def test_config_defaults_keep_legacy_risk_band_and_expose_new_caps():
    assert config.risk_per_trade_pct == 0.005
    assert config.risk_per_trade_m15_pct == 0.015
    assert config.max_risk_per_trade_pct == 0.03
    assert config.daily_max_loss_pct == 0.05
    assert config.hard_daily_loss_cap_pct == 0.03
    assert config.hard_max_dd_pct == 0.12
    assert config.spread_cap_multiplier == 2.5
    assert config.xau_normal_spread == 0.25
    assert config.btc_normal_spread == 12.0


def test_m15_risk_is_capped_by_max_risk_per_trade(monkeypatch, tmp_path):
    monkeypatch.setattr(config, "max_risk_per_trade_pct", 0.012)
    gold = _gold(tmp_path)
    assert gold.risk_manager.risk_pct == 0.012
    assert gold.risk_manager.max_risk_pct == 0.012


def test_hard_daily_loss_cap_blocks_new_entries():
    tracker = DailySessionTracker(starting_balance=1000.0, target_pct=0.05, max_loss_pct=0.05)
    tracker.observe_equity(equity=969.0, balance=969.0)
    can_trade, reason = tracker.can_open_new_trade()
    assert can_trade is False
    assert "HARD_DAILY_LOSS_CAP" in reason


def test_hard_daily_loss_cap_allows_loss_inside_band():
    tracker = DailySessionTracker(starting_balance=1000.0, target_pct=0.05, max_loss_pct=0.05)
    tracker.observe_equity(equity=980.0, balance=980.0)
    can_trade, reason = tracker.can_open_new_trade()
    assert can_trade is True
    assert "AUTHORIZED" in reason


def test_hard_max_dd_halts_from_peak():
    tracker = DailySessionTracker(starting_balance=1000.0, target_pct=0.05, max_loss_pct=0.05)
    tracker.observe_equity(equity=1200.0, balance=1200.0)
    tracker.observe_equity(equity=1056.0, balance=1056.0)  # 12.0% from peak 1200, still green on the day
    can_trade, reason = tracker.can_open_new_trade()
    assert can_trade is False
    assert "HARD_MAX_DD" in reason


def test_hard_max_dd_allows_drawdown_inside_band():
    tracker = DailySessionTracker(starting_balance=1000.0, target_pct=0.05, max_loss_pct=0.05)
    tracker.observe_equity(equity=1100.0, balance=1100.0)
    tracker.observe_equity(equity=980.0, balance=980.0)  # ~10.9% from peak
    can_trade, _ = tracker.can_open_new_trade()
    assert can_trade is True


def test_legacy_daily_loss_cutoff_reason_still_wins_when_tighter():
    tracker = DailySessionTracker(starting_balance=10000.0, target_pct=0.03, max_loss_pct=0.02)
    tracker.record_closed_trade(-210.0)
    can_trade, reason = tracker.can_open_new_trade()
    assert can_trade is False
    assert "DAILY_LOSS_LIMIT_HIT" in reason


def test_hard_spread_cap_blocks_gold_and_btc(tmp_path, monkeypatch):
    gold = _gold(tmp_path)
    btc = _btc(tmp_path)

    gold.broker.get_quote = lambda symbol: {
        "bid": 2650.0, "ask": 2650.70, "age_sec": 0.0
    }
    blocked = gold._hard_spread_cap_block()
    assert blocked is not None
    assert blocked["status"] == "SPREAD_CAP"
    assert "SPREAD_CAP" in blocked["reason"]

    gold.broker.get_quote = lambda symbol: {
        "bid": 2650.0, "ask": 2650.25, "age_sec": 0.0
    }
    assert gold._hard_spread_cap_block() is None

    btc.broker.get_quote = lambda symbol: {
        "bid": 90000.0, "ask": 90031.0, "age_sec": 0.0
    }
    blocked_btc = btc._hard_spread_cap_block()
    assert blocked_btc is not None
    assert blocked_btc["status"] == "SPREAD_CAP"

    btc.broker.get_quote = lambda symbol: {
        "bid": 90000.0, "ask": 90012.0, "age_sec": 0.0
    }
    assert btc._hard_spread_cap_block() is None


def test_hard_spread_cap_fails_open_when_quote_unavailable(tmp_path):
    gold = _gold(tmp_path)
    gold.broker.get_quote = lambda symbol: None
    assert gold._hard_spread_cap_block() is None

    def boom(symbol):
        raise RuntimeError("quote feed down")

    gold.broker.get_quote = boom
    assert gold._hard_spread_cap_block() is None

    gold.broker.get_quote = None
    assert gold._hard_spread_cap_block() is None


def _write_radar(path: Path, payload: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(payload), encoding="utf-8")


def _fresh_times(ttl_sec: int = 900) -> tuple[str, str]:
    now = datetime.now(timezone.utc).replace(microsecond=0)
    updated = now.isoformat().replace("+00:00", "Z")
    expires = (now + timedelta(seconds=ttl_sec)).isoformat().replace("+00:00", "Z")
    return updated, expires


def test_news_spike_pauses_on_pair_status_and_symbol_alias(tmp_path, monkeypatch):
    gold = _gold(tmp_path)
    signal = tmp_path / "x_radar_signal.json"
    updated, expires = _fresh_times()
    _write_radar(
        signal,
        {
            "updated_at": updated,
            "expires_at": expires,
            "pairs": {
                "XAUUSDc": {
                    "status": "pause",
                    "severity": "high",
                    "headline": "Core PCE",
                    "reason": "high-impact USD event",
                }
            },
        },
    )
    monkeypatch.setattr(config, "x_radar_signal_path", str(signal))
    blocked = gold._news_spike_block()
    assert blocked is not None
    assert blocked["status"] == "NEWS_SPIKE_PAUSE"
    assert "pause" in blocked["reason"].lower() or "หยุด" in blocked["reason"]


def test_news_spike_pauses_on_severity_and_pause_entries(tmp_path, monkeypatch):
    gold = _gold(tmp_path)
    signal = tmp_path / "x_radar_signal.json"
    updated, expires = _fresh_times()
    monkeypatch.setattr(config, "x_radar_signal_path", str(signal))

    _write_radar(
        signal,
        {
            "updated_at": updated,
            "expires_at": expires,
            "pairs": {"XAUUSD": {"status": "caution", "severity": "critical"}},
        },
    )
    assert gold._news_spike_block()["status"] == "NEWS_SPIKE_PAUSE"

    _write_radar(
        signal,
        {
            "updated_at": updated,
            "expires_at": expires,
            "pairs": {"XAUUSDc": {"status": "normal", "pause_entries": True}},
        },
    )
    assert gold._news_spike_block()["status"] == "NEWS_SPIKE_PAUSE"

    _write_radar(
        signal,
        {
            "updated_at": updated,
            "expires_at": expires,
            "severity": "high",
            "pairs": {"XAUUSDc": {"status": "normal", "severity": "none"}},
        },
    )
    assert gold._news_spike_block()["status"] == "NEWS_SPIKE_PAUSE"

    _write_radar(
        signal,
        {
            "updated_at": updated,
            "expires_at": expires,
            "pause_entries": True,
            "pairs": {},
        },
    )
    assert gold._news_spike_block()["status"] == "NEWS_SPIKE_PAUSE"


def test_news_spike_fails_open_when_missing_stale_or_corrupt(tmp_path, monkeypatch):
    gold = _gold(tmp_path)
    signal = tmp_path / "x_radar_signal.json"
    monkeypatch.setattr(config, "x_radar_signal_path", str(signal))
    monkeypatch.setattr(config, "x_radar_ttl_sec", 900)

    assert gold._news_spike_block() is None

    signal.write_text("{not-json", encoding="utf-8")
    assert gold._news_spike_block() is None

    stale = (datetime.now(timezone.utc) - timedelta(seconds=1200)).replace(microsecond=0)
    _write_radar(
        signal,
        {
            "updated_at": stale.isoformat().replace("+00:00", "Z"),
            "expires_at": (stale + timedelta(seconds=60)).isoformat().replace("+00:00", "Z"),
            "pairs": {"XAUUSDc": {"status": "pause", "severity": "high"}},
        },
    )
    assert gold._news_spike_block() is None

    updated, expires = _fresh_times()
    _write_radar(
        signal,
        {
            "updated_at": updated,
            "expires_at": expires,
            "pairs": {"XAUUSDc": {"status": "caution", "severity": "medium"}},
        },
    )
    assert gold._news_spike_block() is None


def test_risk_manager_honors_hard_daily_loss_cap():
    tracker = DailySessionTracker(starting_balance=1000.0, max_loss_pct=0.05)
    tracker.observe_equity(960.0, 960.0)
    rm = RiskManager(session_tracker=tracker, risk_pct=0.012, max_risk_pct=0.012)
    ok, reason, lots = rm.validate_trade_proposal("BUY", 2650.0, 2640.0, 2675.0, equity=960.0)
    assert not ok and lots == 0.0
    assert "HARD_DAILY_LOSS_CAP" in reason
