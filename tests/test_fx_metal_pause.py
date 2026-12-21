"""2026-11-26 demo fix: pause EUR/GBP/XAG/XPT new entries (no validated edge,
min-lot risk above per-trade budget on a ~$400 account). Mirrors
test_ukoil_xng_pause.py; the entries_enabled gate blocks strategy AND pacer."""

import pandas as pd
import pytest

from agents.eur_agent import *  # noqa: F401,F403
from config import config

import agents.eur_agent as eur_mod
import agents.gbp_agent as gbp_mod
import agents.xag_agent as xag_mod
import agents.xpt_agent as xpt_mod


def _agent_cls(mod):
    from agents.base_agent import BaseSpecialistAgent
    for v in vars(mod).values():
        if isinstance(v, type) and issubclass(v, BaseSpecialistAgent) and v is not BaseSpecialistAgent:
            return v
    raise AssertionError(f"no agent class in {mod.__name__}")


CASES = [
    ("eur", eur_mod, 1.10),
    ("gbp", gbp_mod, 1.30),
    ("xag", xag_mod, 30.0),
    ("xpt", xpt_mod, 1000.0),
]


def _df(base, n=60):
    prices = [base * (1 + 0.001 * (i % 3)) for i in range(n)]
    return pd.DataFrame({
        "timestamp": pd.date_range("2026-08-01 10:00", periods=n, freq="15min"),
        "open": prices,
        "high": [p * 1.001 for p in prices],
        "low": [p * 0.999 for p in prices],
        "close": prices,
        "volume": [100] * n,
    })


@pytest.mark.parametrize("name,mod,base", CASES)
def test_entries_paused_by_default(name, mod, base):
    agent = _agent_cls(mod)(broker_mode="paper", initial_balance=10000.0)
    assert agent.entries_enabled is False


@pytest.mark.parametrize("name,mod,base", CASES)
def test_pause_blocks_entry(name, mod, base, tmp_path):
    agent = _agent_cls(mod)(
        broker_mode="paper", initial_balance=10000.0,
        journal_dir=tmp_path, timeframe="M15", min_entry_interval_sec=600,
    )
    agent.broker.get_market_data = lambda symbol, timeframe="M15", bars=60: _df(base).copy()
    res = agent.step()
    assert res["action"] == "HOLD"
    assert agent.broker.get_open_positions() == []
    assert "ENTRIES_PAUSED" in agent.last_signal.get("reason", "")


@pytest.mark.parametrize("name,mod,base", CASES)
def test_pause_lifts_via_config(name, mod, base, monkeypatch):
    monkeypatch.setattr(config, f"{name}_entries_enabled", True)
    agent = _agent_cls(mod)(broker_mode="paper", initial_balance=10000.0)
    assert agent.entries_enabled is True
