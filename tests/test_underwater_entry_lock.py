"""GB-179 unit tests for fail-closed same-symbol + cross-symbol underwater entry lock
and SquadManager fail-closed missing guard state."""
from __future__ import annotations

import math
from datetime import datetime, timezone
from pathlib import Path
from unittest.mock import MagicMock, patch

import pytest

from agents.tapered_risk_queue import position_floating_pnl, underwater_entry_lock_block


class TestUnderwaterEntryLockUnit:
    def test_zero_open_positions_allows(self):
        assert underwater_entry_lock_block([], enabled=True, threshold_profit=0.0) is None

    def test_xau_underwater_blocks_same_and_cross_symbol(self):
        book = [{"ticket": 101, "symbol": "XAUUSDc", "type": "SELL", "profit": -12.50}]
        reason = underwater_entry_lock_block(book, enabled=True, threshold_profit=0.0)
        assert reason is not None
        assert reason.startswith("UNDERWATER_LOCK_BLOCK")
        assert "XAUUSDc" in reason
        assert "-12.50" in reason

    def test_btc_underwater_blocks_same_and_cross_symbol(self):
        book = [{"ticket": 202, "symbol": "BTCUSDc", "type": "BUY", "profit": -0.01}]
        reason = underwater_entry_lock_block(book, enabled=True, threshold_profit=0.0)
        assert reason is not None
        assert reason.startswith("UNDERWATER_LOCK_BLOCK")
        assert "BTCUSDc" in reason

    def test_breakeven_and_profit_positions_allow(self):
        book = [
            {"ticket": 301, "symbol": "XAUUSDc", "type": "BUY", "profit": 0.0},
            {"ticket": 302, "symbol": "BTCUSDc", "type": "SELL", "profit": 25.40},
        ]
        assert underwater_entry_lock_block(book, enabled=True, threshold_profit=0.0) is None

    def test_swap_and_commission_included_in_floating_pnl(self):
        book = [{"ticket": 401, "symbol": "XAUUSDc", "type": "SELL", "profit": 0.50, "swap": -0.80, "commission": -0.10}]
        assert position_floating_pnl(book[0]) == pytest.approx(-0.40)
        reason = underwater_entry_lock_block(book, enabled=True, threshold_profit=0.0)
        assert reason is not None and "UNDERWATER_LOCK_BLOCK" in reason

    def test_mixed_winner_and_loser_blocks(self):
        book = [
            {"ticket": 501, "symbol": "XAUUSDc", "type": "BUY", "profit": 80.0},
            {"ticket": 502, "symbol": "BTCUSDc", "type": "SELL", "profit": -5.0},
        ]
        reason = underwater_entry_lock_block(book, enabled=True, threshold_profit=0.0)
        assert reason is not None and "#502" in reason

    def test_missing_or_invalid_open_positions_fails_closed(self):
        for bad in (None, "invalid", 123, [None], ["not-a-dict"]):
            reason = underwater_entry_lock_block(bad, enabled=True, threshold_profit=0.0)  # type: ignore[arg-type]
            assert reason is not None
            assert reason.startswith("UNDERWATER_LOCK_BLOCK")
            assert "fail-closed" in reason

    def test_missing_or_nan_profit_fails_closed(self):
        for bad_pos in (
            {"ticket": 601, "symbol": "XAUUSDc", "type": "SELL"},
            {"ticket": 602, "symbol": "XAUUSDc", "type": "SELL", "profit": None},
            {"ticket": 603, "symbol": "XAUUSDc", "type": "SELL", "profit": float("nan")},
            {"ticket": 604, "symbol": "XAUUSDc", "type": "SELL", "profit": "bad"},
        ):
            reason = underwater_entry_lock_block([bad_pos], enabled=True, threshold_profit=0.0)
            assert reason is not None
            assert reason.startswith("UNDERWATER_LOCK_BLOCK")
            assert "fail-closed" in reason

    def test_disabled_flag_allows(self):
        book = [{"ticket": 701, "symbol": "XAUUSDc", "type": "SELL", "profit": -99.0}]
        assert underwater_entry_lock_block(book, enabled=False, threshold_profit=0.0) is None


class TestSquadManagerFailClosedAndLock:
    def _make_manager(self, positions=None, positions_exc=None, guard_state=None, live_mt5=True):
        from agents.squad_manager import SquadManager
        from mt5.bridge_server import MT5BridgeBroker

        mgr = object.__new__(SquadManager)
        mgr.iteration_count = 0
        mgr.session_date = datetime.now(timezone.utc).date()
        mgr.broker_mode = "mt5" if live_mt5 else "paper"
        mgr.starting_portfolio_balance = 4000.0
        mgr.target_pct = 0.03
        mgr.hard_target_pct = 0.10
        mgr.profit_lock_enabled = False
        mgr.loss_cutoff_enabled = True
        mgr.max_loss_pct = 0.15
        mgr.recovery_loss_pct = 0.05
        mgr.target_profit_usd = 120.0
        mgr.hard_target_profit_usd = 400.0
        mgr._runtime_status_dir = None
        mgr.timeframe = "M15"

        broker = MagicMock(spec=MT5BridgeBroker if live_mt5 else object)
        if live_mt5:
            broker.in_process = False
        broker.get_account_info.return_value = {"balance": 4000.0, "equity": 3990.0, "connected": True, "last_sync": datetime.now(timezone.utc).isoformat()}
        if positions_exc is not None:
            broker.get_open_positions.side_effect = positions_exc
        else:
            broker.get_open_positions.return_value = positions if positions is not None else []
        mgr.broker = broker

        xau_agent = MagicMock()
        xau_agent.symbol = "XAUUSDc"
        xau_agent.asset_name = "Gold"
        xau_agent.strategy_name = "AllStrategies"
        xau_agent.timeframe = "M15"
        xau_agent.last_signal = None
        xau_agent.last_ml_confidence = None
        xau_agent.session_tracker = MagicMock(closed_pnl_today=0.0, trades_count_today=0, wins_count_today=0)
        xau_agent.step.return_value = {"status": "SKIPPED"}

        btc_agent = MagicMock()
        btc_agent.symbol = "BTCUSDc"
        btc_agent.asset_name = "Bitcoin"
        btc_agent.strategy_name = "AllStrategies"
        btc_agent.timeframe = "M15"
        btc_agent.last_signal = None
        btc_agent.last_ml_confidence = None
        btc_agent.session_tracker = MagicMock(closed_pnl_today=0.0, trades_count_today=0, wins_count_today=0)
        btc_agent.step.return_value = {"status": "SKIPPED"}

        mgr.specialists = {"gold": xau_agent, "btc": btc_agent}
        return mgr, xau_agent, btc_agent

    def test_missing_guard_state_fails_closed_not_tier1(self, tmp_path):
        mgr, xau, btc = self._make_manager(positions=[], live_mt5=True)
        with patch("agents.squad_manager.read_guard_risk_state", return_value=None), \
             patch("agents.squad_manager.is_daily_loss_locked", return_value=False), \
             patch("agents.squad_manager.config") as mock_cfg:
            mock_cfg.journal_dir = tmp_path
            mock_cfg.underwater_entry_lock_enabled = True
            mock_cfg.underwater_entry_lock_threshold_profit = 0.0
            status = mgr.get_portfolio_daily_pnl()
            assert status["guard_entries_blocked"] is True
            assert status["guard_tier"] == 0

    def test_step_blocks_both_xau_and_btc_when_xau_underwater(self, tmp_path):
        pos = [{"ticket": 111, "symbol": "XAUUSDc", "type": "SELL", "open_price": 3600.0, "sl": 3610.0, "lots": 0.01, "profit": -15.0}]
        mgr, xau, btc = self._make_manager(positions=pos, live_mt5=True)
        ok_guard = {"tier": 1, "daily_hard_locked": False, "session_latched": False, "data_stale": False}
        with patch("agents.squad_manager.read_guard_risk_state", return_value=ok_guard), \
             patch("agents.squad_manager.is_daily_loss_locked", return_value=False), \
             patch("agents.squad_manager.config") as mock_cfg:
            mock_cfg.journal_dir = tmp_path
            mock_cfg.underwater_entry_lock_enabled = True
            mock_cfg.underwater_entry_lock_threshold_profit = 0.0
            mgr.step()
            assert xau.step.call_args.kwargs["allow_new_entry"] is False
            assert btc.step.call_args.kwargs["allow_new_entry"] is False

    def test_step_blocks_both_when_positions_query_raises(self, tmp_path):
        mgr, xau, btc = self._make_manager(positions_exc=RuntimeError("bridge timeout"), live_mt5=True)
        ok_guard = {"tier": 1, "daily_hard_locked": False, "session_latched": False, "data_stale": False}
        with patch("agents.squad_manager.read_guard_risk_state", return_value=ok_guard), \
             patch("agents.squad_manager.is_daily_loss_locked", return_value=False), \
             patch("agents.squad_manager.config") as mock_cfg:
            mock_cfg.journal_dir = tmp_path
            mock_cfg.underwater_entry_lock_enabled = True
            mock_cfg.underwater_entry_lock_threshold_profit = 0.0
            mgr.step()
            assert xau.step.call_args.kwargs["allow_new_entry"] is False
            assert btc.step.call_args.kwargs["allow_new_entry"] is False

    def test_step_allows_when_all_positions_at_or_above_breakeven(self, tmp_path):
        pos = [{"ticket": 112, "symbol": "BTCUSDc", "type": "BUY", "open_price": 48000.0, "sl": 47800.0, "lots": 0.01, "profit": 0.0}]
        mgr, xau, btc = self._make_manager(positions=pos, live_mt5=True)
        ok_guard = {"tier": 1, "daily_hard_locked": False, "session_latched": False, "data_stale": False}
        with patch("agents.squad_manager.read_guard_risk_state", return_value=ok_guard), \
             patch("agents.squad_manager.is_daily_loss_locked", return_value=False), \
             patch("agents.squad_manager.config") as mock_cfg:
            mock_cfg.journal_dir = tmp_path
            mock_cfg.underwater_entry_lock_enabled = True
            mock_cfg.underwater_entry_lock_threshold_profit = 0.0
            mgr.step()
            assert xau.step.call_args.kwargs["allow_new_entry"] is True
            assert btc.step.call_args.kwargs["allow_new_entry"] is True


def test_standard_cent_profile_has_underwater_lock_env():
    from config import TradingConfig
    root = Path(__file__).resolve().parent.parent
    cfg = TradingConfig(_env_file=str(root / "profiles" / "standard-cent.env"))
    assert cfg.underwater_entry_lock_enabled is True
    assert cfg.underwater_entry_lock_threshold_profit == pytest.approx(0.0)
