"""
Euro (EURUSD) Specialist Trading Agent.
Implements the M15-backtested winning strategy: Strategy D (MTF Momentum Cross).
Dedicated learned rules in journal/eurusd/. M15-only -- M5 has zero validation for this market yet.
"""

from typing import Dict, Any, Optional
from pathlib import Path
import pandas as pd
import logging

from agents.base_agent import BaseSpecialistAgent
from config import config
from backtest.strategies import strategy_mtf_momentum
from backtest.data_loader import ASSET_SPECS
from mt4.broker_interface import BaseBroker

logger = logging.getLogger("eur_agent")


class EurSpecialistAgent(BaseSpecialistAgent):
    """Euro (EURUSD) Specialist Agent. M15 only: Strategy D (MTF Momentum Cross)."""

    def __init__(
        self,
        broker: Optional[BaseBroker] = None,
        broker_mode: str = "paper",
        initial_balance: Optional[float] = None,
        journal_dir: Optional[Path] = None,
        timeframe: str = "M15",
        max_open_positions: Optional[int] = None,
        min_entry_interval_sec: Optional[int] = None,
        magic: Optional[int] = None
    ):
        spec = ASSET_SPECS["EURUSD"]
        super().__init__(
            symbol="EURUSD",
            asset_name="Euro",
            timeframe=timeframe,
            contract_size=spec["contract_size"],
            min_lot=spec["min_lot"],
            max_lot=10.0,
            min_sl_dist=spec["min_sl_dist"],
            broker=broker,
            broker_mode=broker_mode,
            initial_balance=initial_balance,
            journal_dir=journal_dir,
            strategy_type="trend",
            max_open_positions=max_open_positions,
            min_entry_interval_sec=min_entry_interval_sec,
            magic=magic
        )
        # 2026-11-23 URGENT: M15-only agent — disable the M5 cadence pacer.
        # Pacer M5 entries here were unvalidated AND malformed (SL==TP after
        # 2-decimal rounding on a ~1.1 price); keep only the M15 strategy.
        self.pacer_enabled = False
        # 2026-11-26: pause new entries (no validated edge; see config.eur_entries_enabled).
        self.entries_enabled = config.eur_entries_enabled

    @property
    def strategy_name(self) -> str:
        return "MTF_Momentum_Cross_D"

    def evaluate_strategy_signal(self, df: pd.DataFrame, risk_band: str = "NORMAL") -> Dict[str, Any]:
        if self.timeframe != "M15":
            raise NotImplementedError("EURUSD only has a validated M15 strategy; M5 is a separate future spec.")
        return strategy_mtf_momentum(df, current_idx=len(df) - 1)
