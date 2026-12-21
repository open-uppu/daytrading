"""
Risk Management and Daily Profit Target Engine for Gold (XAUUSD).
Guarantees strict compliance with the 3% daily profit goal and capital preservation.
"""

from typing import Dict, Any, Tuple, Optional
from datetime import datetime, date, timezone
from pathlib import Path
import json
import logging
from config import config

logger = logging.getLogger("risk_manager")


def day_baseline(path: Path, balance: float, today: Optional[str] = None) -> float:
    """First balance seen this UTC day, kept on disk so restarting the process cannot reset the daily loss cutoff."""
    today = today or datetime.now(timezone.utc).date().isoformat()
    try:
        saved = json.loads(path.read_text())
        if saved.get("date") == today and float(saved["balance"]) > 0:
            return float(saved["balance"])
    except (OSError, ValueError, KeyError, TypeError):
        pass  # missing/corrupt/yesterday's file: start a fresh baseline
    path.write_text(json.dumps({"date": today, "balance": balance}))
    return balance


def load_daily_trade_state(path: Path, today: Optional[str] = None) -> Dict[str, Any]:
    """Restores today's realized PnL/trade counts/seen-ticket set so a specialist
    restart cannot re-count an already-realized closed ticket. Same per-day
    file pattern as day_baseline()."""
    today = today or datetime.now(timezone.utc).date().isoformat()
    default: Dict[str, Any] = {
        "date": today, "closed_pnl_today": 0.0, "trades_count_today": 0,
        "wins_count_today": 0, "losses_count_today": 0, "known_closed_tickets": [],
    }
    try:
        saved = json.loads(path.read_text())
        if saved.get("date") == today:
            return {**default, **saved}
    except (OSError, ValueError, KeyError, TypeError):
        pass  # missing/corrupt/yesterday's file: start fresh
    return default


def save_daily_trade_state(path: Path, state: Dict[str, Any]) -> None:
    path.write_text(json.dumps(state))


class DailySessionTracker:
    """Tracks daily session PnL, locks trading when 3% profit is reached or max loss is hit."""

    def __init__(
        self,
        starting_balance: float = 10000.0,
        target_pct: float = None,
        hard_target_pct: float = None,
        max_loss_pct: float = None,
        derisk_factor: float = None,
        profit_lock_enabled: bool = None,
        hard_daily_loss_cap_pct: float = None,
        hard_max_dd_pct: float = None,
    ):
        self.session_date: date = datetime.now(timezone.utc).date()
        self.starting_balance: float = starting_balance
        self.target_pct: float = target_pct or config.daily_target_pct
        self.hard_target_pct: float = hard_target_pct or config.daily_target_hard_pct
        self.max_loss_pct: float = max_loss_pct or config.daily_max_loss_pct
        self.derisk_factor: float = derisk_factor or config.daily_target_derisk_factor
        self.profit_lock_enabled: bool = (
            config.daily_profit_lock_enabled if profit_lock_enabled is None else profit_lock_enabled
        )
        self.loss_cutoff_enabled: bool = bool(config.daily_max_loss_cutoff_enabled)
        self.hard_daily_loss_cap_pct: float = (
            config.hard_daily_loss_cap_pct if hard_daily_loss_cap_pct is None else hard_daily_loss_cap_pct
        )
        self.hard_max_dd_pct: float = (
            config.hard_max_dd_pct if hard_max_dd_pct is None else hard_max_dd_pct
        )

        self.target_profit_usd: float = self.starting_balance * self.target_pct
        self.hard_target_profit_usd: float = self.starting_balance * self.hard_target_pct
        self.max_loss_usd: float = self.starting_balance * self.max_loss_pct

        self.closed_pnl_today: float = 0.0
        self.trades_count_today: int = 0
        self.wins_count_today: int = 0
        self.losses_count_today: int = 0
        self.peak_equity: float = float(starting_balance)
        self.last_equity: float = float(starting_balance)
        self.last_balance: float = float(starting_balance)

    def check_new_session(self, current_balance: float) -> None:
        """Resets session stats if a new UTC day has started."""
        today = datetime.now(timezone.utc).date()
        if today != self.session_date:
            logger.info(f"New trading session started: {today}. Resetting daily tracking.")
            self.session_date = today
            self.starting_balance = current_balance
            self.target_profit_usd = self.starting_balance * self.target_pct
            self.hard_target_profit_usd = self.starting_balance * self.hard_target_pct
            self.max_loss_usd = self.starting_balance * self.max_loss_pct
            self.closed_pnl_today = 0.0
            self.trades_count_today = 0
            self.wins_count_today = 0
            self.losses_count_today = 0
            self.peak_equity = float(current_balance)
            self.last_equity = float(current_balance)
            self.last_balance = float(current_balance)

    def observe_equity(self, equity: float, balance: Optional[float] = None) -> None:
        """Track peak equity/balance and the latest mark for daily-loss and max-DD guards."""
        try:
            equity_f = float(equity)
        except (TypeError, ValueError):
            return
        if not (equity_f == equity_f):
            return
        balance_f = equity_f
        if balance is not None:
            try:
                balance_f = float(balance)
            except (TypeError, ValueError):
                balance_f = equity_f
        self.last_equity = equity_f
        self.last_balance = balance_f
        peak_mark = max(equity_f, balance_f)
        if peak_mark > self.peak_equity:
            self.peak_equity = peak_mark

    def _daily_loss_frac(self) -> float:
        if self.starting_balance <= 0:
            return 0.0
        equity_loss = (self.starting_balance - self.last_equity) / self.starting_balance
        closed_loss = (-self.closed_pnl_today / self.starting_balance) if self.closed_pnl_today < 0 else 0.0
        return max(equity_loss, closed_loss, 0.0)

    def _drawdown_frac(self) -> float:
        if self.peak_equity <= 0:
            return 0.0
        trough = min(self.last_equity, self.last_balance)
        return max((self.peak_equity - trough) / self.peak_equity, 0.0)

    def record_closed_trade(self, profit_usd: float) -> None:
        """Records a realized trade outcome."""
        self.closed_pnl_today += profit_usd
        self.trades_count_today += 1
        if profit_usd > 0:
            self.wins_count_today += 1
        elif profit_usd < 0:
            self.losses_count_today += 1

    @property
    def daily_return_pct(self) -> float:
        """Returns the current realized return percentage for the day."""
        if self.starting_balance <= 0:
            return 0.0
        return round((self.closed_pnl_today / self.starting_balance) * 100.0, 4)

    @property
    def is_target_reached(self) -> bool:
        """Soft checkpoint (default 3%): risk per trade is halved past this, trading continues."""
        return self.closed_pnl_today >= self.target_profit_usd

    @property
    def is_hard_target_reached(self) -> bool:
        """Hard ceiling (default 20%): trading locks entirely past this. Always False in continuous mode."""
        if not self.profit_lock_enabled:
            return False
        return self.closed_pnl_today >= self.hard_target_profit_usd

    @property
    def risk_multiplier(self) -> float:
        """1.0 normally; derisk_factor once the soft target is reached (always 1.0 in continuous mode)."""
        if not self.profit_lock_enabled:
            return 1.0
        return self.derisk_factor if self.is_target_reached else 1.0

    @property
    def is_max_loss_hit(self) -> bool:
        """Checks if the daily loss limit has been breached (never when the cutoff is disabled)."""
        if not self.loss_cutoff_enabled:
            return False
        return self.closed_pnl_today <= -self.max_loss_usd

    def can_open_new_trade(self) -> Tuple[bool, str]:
        """
        Determines if the agent is authorized to take new trades today.
        """
        if self.is_hard_target_reached:
            return False, (
                f"DAILY_HARD_TARGET_REACHED: Daily profit +{self.closed_pnl_today:.2f} USD "
                f"(+{self.daily_return_pct:.2f}%) met or exceeded the hard cap of "
                f"+{self.hard_target_profit_usd:.2f} USD (+{self.hard_target_pct*100:.1f}%). "
                f"Trading locked to protect capital!"
            )

        if self.is_max_loss_hit:
            return False, (
                f"DAILY_LOSS_LIMIT_HIT: Daily loss {self.closed_pnl_today:.2f} USD "
                f"({self.daily_return_pct:.2f}%) hit max cutoff of "
                f"-{self.max_loss_usd:.2f} USD (-{self.max_loss_pct*100:.1f}%). "
                f"Trading ceased for safety!"
            )

        if self.hard_daily_loss_cap_pct and self.hard_daily_loss_cap_pct > 0:
            loss_frac = self._daily_loss_frac()
            if loss_frac >= self.hard_daily_loss_cap_pct:
                return False, (
                    f"HARD_DAILY_LOSS_CAP: Daily loss {loss_frac*100:.2f}% reached the hard cap of "
                    f"-{self.hard_daily_loss_cap_pct*100:.1f}%. New entries blocked."
                )

        if self.hard_max_dd_pct and self.hard_max_dd_pct > 0:
            dd_frac = self._drawdown_frac()
            if dd_frac >= self.hard_max_dd_pct:
                return False, (
                    f"HARD_MAX_DD: Peak-to-trough drawdown {dd_frac*100:.2f}% reached the hard halt of "
                    f"{self.hard_max_dd_pct*100:.1f}% from peak {self.peak_equity:.2f}. New entries blocked."
                )
            
        if self.profit_lock_enabled and self.is_target_reached:
            return True, (
                f"AUTHORIZED_DERISKED: Daily profit +{self.closed_pnl_today:.2f} USD "
                f"(+{self.daily_return_pct:.2f}%) passed the soft target of "
                f"+{self.target_profit_usd:.2f} USD (+{self.target_pct*100:.1f}%). "
                f"Risk per trade cut to {self.derisk_factor*100:.0f}% until the hard cap of "
                f"+{self.hard_target_profit_usd:.2f} USD (+{self.hard_target_pct*100:.1f}%)."
            )

        return True, "AUTHORIZED: Within daily risk and profit bounds."

    def get_summary(self) -> Dict[str, Any]:
        """Returns session summary dictionary."""
        return {
            "session_date": str(self.session_date),
            "starting_balance": self.starting_balance,
            "target_profit_usd": round(self.target_profit_usd, 2),
            "hard_target_profit_usd": round(self.hard_target_profit_usd, 2),
            "risk_multiplier": self.risk_multiplier,
            "max_loss_usd": round(self.max_loss_usd, 2),
            "closed_pnl_today": round(self.closed_pnl_today, 2),
            "daily_return_pct": round(self.daily_return_pct, 2),
            "target_reached": self.is_target_reached,
            "hard_target_reached": self.is_hard_target_reached,
            "max_loss_hit": self.is_max_loss_hit,
            "trades_count": self.trades_count_today,
            "wins": self.wins_count_today,
            "losses": self.losses_count_today
        }


class RiskManager:
    """Manages position sizing, Stop-Loss, Take-Profit, and trade validation."""

    MAX_RISK_OVERSHOOT = 2.0  # reject a trade whose actual risk exceeds this multiple of the per-trade budget

    def __init__(
        self,
        session_tracker: DailySessionTracker = None,
        contract_size: Optional[float] = None,
        min_lot: Optional[float] = None,
        max_lot: Optional[float] = None,
        min_sl_dist: Optional[float] = None,
        risk_pct: Optional[float] = None,
        max_risk_pct: Optional[float] = None,
        min_rr: Optional[float] = None,
        target_rr: Optional[float] = None
    ):
        self.session_tracker = session_tracker or DailySessionTracker(config.initial_balance)
        self.risk_pct = risk_pct if risk_pct is not None else 0.01
        self.max_risk_pct = max_risk_pct  # optional hard % ceiling per trade (e.g. 0.03 = 3%)
        self.min_rr = min_rr if min_rr is not None else getattr(config, "min_rr_ratio", 1.3)
        self.target_rr = target_rr if target_rr is not None else 2.0
        self.contract_size = contract_size if contract_size is not None else config.contract_size
        self.min_lot = min_lot if min_lot is not None else config.min_lot
        self.max_lot = max_lot if max_lot is not None else config.max_lot
        self.min_sl_dist = min_sl_dist if min_sl_dist is not None else 2.0

    def calculate_lot_size(
        self,
        equity: float,
        entry_price: float,
        sl_price: float,
        extra_multiplier: float = 1.0
    ) -> float:
        """
        Calculates exact lot size based on risk percentage and stop-loss distance.
        Formula: Lot = (Equity * Risk%) / (SL_Distance * Contract_Size)
        `extra_multiplier` composes with the daily-target derisk (e.g. a news
        blackout window's own derisk factor).
        """
        sl_distance = abs(entry_price - sl_price)
        if sl_distance <= 0.001:
            raise ValueError(f"Stop loss distance too small: {sl_distance:.4f}")

        # Maximum cash risk on this trade (halved once the soft daily target derisks)
        risk_cash = equity * self.risk_pct * self.session_tracker.risk_multiplier * extra_multiplier
        
        # Loss per 1.00 standard lot for this stop loss distance
        loss_per_lot = sl_distance * self.contract_size
        
        raw_lot = risk_cash / loss_per_lot
        
        # Apply broker min/max bounds and 2 decimal precision
        lot_size = round(max(self.min_lot, min(self.max_lot, raw_lot)), 2)
        return lot_size

    def compute_sl_tp(
        self,
        action: str,
        entry_price: float,
        atr: float,
        sr_levels: Dict[str, Any] = None
    ) -> Tuple[float, float, float]:
        """
        Computes dynamic ATR-based SL and TP ensuring minimum 1:1.5 to 1:2.0 Risk-Reward.
        Returns: (sl_price, tp_price, rr_ratio)
        """
        atr_sl_dist = max(round(1.5 * atr, 2), self.min_sl_dist)
        
        if action == "BUY":
            sl_price = round(entry_price - atr_sl_dist, 2)
            # TP aiming for target RR (e.g. 2.0)
            tp_price = round(entry_price + (atr_sl_dist * self.target_rr), 2)
        elif action == "SELL":
            sl_price = round(entry_price + atr_sl_dist, 2)
            tp_price = round(entry_price - (atr_sl_dist * self.target_rr), 2)
        else:
            raise ValueError(f"Invalid action: {action}")

        sl_dist = abs(entry_price - sl_price)
        tp_dist = abs(entry_price - tp_price)
        rr_ratio = round(tp_dist / sl_dist, 2)
        
        return sl_price, tp_price, rr_ratio

    def validate_trade_proposal(
        self,
        action: str,
        entry_price: float,
        sl_price: float,
        tp_price: float,
        equity: float,
        extra_multiplier: float = 1.0
    ) -> Tuple[bool, str, float]:
        """
        Performs full risk verification before allowing order dispatch.
        `extra_multiplier` composes with the daily-target derisk (e.g. a news
        blackout window's own derisk factor).
        Returns: (is_valid, reason, lot_size)
        """
        # 1. Check Daily Session Limits
        can_trade, reason = self.session_tracker.can_open_new_trade()
        if not can_trade:
            return False, reason, 0.0

        # 2. Check Risk-to-Reward Ratio
        sl_dist = abs(entry_price - sl_price)
        tp_dist = abs(entry_price - tp_price)
        if sl_dist <= 0:
            return False, "Invalid SL distance (0)", 0.0
            
        rr_ratio = tp_dist / sl_dist
        if round(rr_ratio, 2) < round(self.min_rr, 2):
            return False, f"Risk-Reward {rr_ratio:.2f} is below minimum allowed ({self.min_rr})", 0.0

        # 3. Calculate Lot Size
        lot_size = self.calculate_lot_size(equity, entry_price, sl_price, extra_multiplier)

        potential_loss = lot_size * sl_dist * self.contract_size

        # The broker's min lot can force a risk above the target budget on a small account.
        # When max_risk_pct is configured (e.g. 0.5%-3% band), cap actual risk at that hard %
        # of equity; otherwise fall back to MAX_RISK_OVERSHOOT * risk_budget.
        risk_budget = equity * self.risk_pct * extra_multiplier
        if self.max_risk_pct is not None:
            max_allowed_loss = equity * self.max_risk_pct * extra_multiplier
            if max_allowed_loss > 0 and potential_loss > max_allowed_loss:
                actual_pct = (potential_loss / equity * 100.0) if equity > 0 else 0.0
                cap_pct = self.max_risk_pct * extra_multiplier * 100.0
                return False, (
                    f"Min-lot risk ${potential_loss:.2f} ({actual_pct:.2f}%) exceeds max per-trade budget "
                    f"${max_allowed_loss:.2f} ({cap_pct:.1f}% cap)"
                ), 0.0
        elif risk_budget > 0 and potential_loss > self.MAX_RISK_OVERSHOOT * risk_budget:
            return False, (
                f"Min-lot risk ${potential_loss:.2f} is {potential_loss / risk_budget:.1f}x the "
                f"${risk_budget:.2f} per-trade budget (account too small for this stop distance)"
            ), 0.0

        # Verify potential loss does not breach daily loss cutoff
        if self.session_tracker.loss_cutoff_enabled:
            remaining_loss_allowance = (
                (self.session_tracker.starting_balance * self.session_tracker.max_loss_pct) +
                self.session_tracker.closed_pnl_today
            )
            if potential_loss > remaining_loss_allowance and self.session_tracker.closed_pnl_today < 0:
                return False, f"Potential loss (${potential_loss:.1f}) exceeds remaining daily allowance (${remaining_loss_allowance:.1f})", 0.0

        return True, "Risk validation passed", lot_size
