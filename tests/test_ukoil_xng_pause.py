"""2026-11-23 URGENT demo fix: pause UKOIL/XNG new entries.

Evidence: live demo closed orders — UKOIL 2 pacer-driven M5 trades lost -$189
(0.17-0.2 lot on a ~$467 account, unverified contract_size). UKOIL/XNG are
M15-only gated agents with unverified contract_size; the cadence pacer was
forcing unvalidated M5 entries. The entries_enabled gate blocks BOTH strategy
and pacer (base_agent.py). Re-enable via env UKOIL_ENTRIES_ENABLED /
XNG_ENTRIES_ENABLED after verifying spec + a validated edge.
"""

import pandas as pd

from agents.ukoil_agent import UkoilSpecialistAgent
from agents.xng_agent import NaturalGasSpecialistAgent
from config import config


def _active_mock_df(n=60, base=90.0):
    prices = [base + (i % 3) for i in range(n)]
    return pd.DataFrame({
        "timestamp": pd.date_range("2026-08-01 10:00", periods=n, freq="5min"),
        "open": prices,
        "high": [p + 0.5 for p in prices],
        "low": [p - 0.5 for p in prices],
        "close": prices,
        "volume": [100] * n,
    })


def test_ukoil_entries_paused_by_default():
    agent = UkoilSpecialistAgent(broker_mode="paper", initial_balance=10000.0)
    assert agent.entries_enabled is False


def test_xng_entries_paused_by_default():
    agent = NaturalGasSpecialistAgent(broker_mode="paper", initial_balance=10000.0)
    assert agent.entries_enabled is False


def test_ukoil_pause_blocks_cadence_pacer(tmp_path):
    agent = UkoilSpecialistAgent(
        broker_mode="paper", initial_balance=10000.0,
        journal_dir=tmp_path, timeframe="M15", min_entry_interval_sec=600,
    )
    agent.broker.get_market_data = lambda symbol, timeframe="M15", bars=60: _active_mock_df().copy()
    res = agent.step()
    assert res["action"] == "HOLD"
    assert agent.broker.get_open_positions() == []
    assert "ENTRIES_PAUSED" in agent.last_signal.get("reason", "")


def test_xng_pause_blocks_cadence_pacer(tmp_path):
    agent = NaturalGasSpecialistAgent(
        broker_mode="paper", initial_balance=10000.0,
        journal_dir=tmp_path, timeframe="M15", min_entry_interval_sec=600,
    )
    agent.broker.get_market_data = lambda symbol, timeframe="M15", bars=60: _active_mock_df(base=3.0).copy()
    res = agent.step()
    assert res["action"] == "HOLD"
    assert agent.broker.get_open_positions() == []
    assert "ENTRIES_PAUSED" in agent.last_signal.get("reason", "")


def test_ukoil_pause_lifts_via_config(monkeypatch):
    monkeypatch.setattr(config, "ukoil_entries_enabled", True)
    agent = UkoilSpecialistAgent(broker_mode="paper", initial_balance=10000.0)
    assert agent.entries_enabled is True


def test_xng_pause_lifts_via_config(monkeypatch):
    monkeypatch.setattr(config, "xng_entries_enabled", True)
    agent = NaturalGasSpecialistAgent(broker_mode="paper", initial_balance=10000.0)
    assert agent.entries_enabled is True


def test_m15_only_agents_pacer_disabled_gold_kept():
    from agents.xag_agent import SilverSpecialistAgent
    from agents.xpt_agent import PlatinumSpecialistAgent
    from agents.gbp_agent import GbpSpecialistAgent
    from agents.eur_agent import EurSpecialistAgent
    from agents.gold_agent import GoldSpecialistAgent
    for cls in (SilverSpecialistAgent, PlatinumSpecialistAgent, GbpSpecialistAgent, EurSpecialistAgent):
        agent = cls(broker_mode="paper", initial_balance=10000.0)
        assert agent.pacer_enabled is False
    gold = GoldSpecialistAgent(broker_mode="paper", initial_balance=10000.0, timeframe="M5")
    assert gold.pacer_enabled is config.gold_pacer_enabled