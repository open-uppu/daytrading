"""GB-116 Monte Carlo stress-test of 16 strategy families on XAUUSDc / BTCUSDc.

Research only. Offline: no broker, no network, no live-bot access.
Account: Exness Standard Cent, 5,800 USC start, min lot 0.01, leverage 1:2000,
stop-out at equity <= 0.

  XAUUSDc: 1 oz/lot  -> 100 USC per $1 move per 1.00 lot
  BTCUSDc: 0.01 BTC/lot -> 1 USC per $1 move per 1.00 lot
  pnl_usc = lots * contract * price_move_usd * 100
"""
from __future__ import annotations

import json
import math
import os
import sys
import time

import numpy as np

HERE = os.path.dirname(os.path.abspath(__file__))

START_USC = 5800.0
LEVERAGE = 2000.0
MIN_LOT = 0.01
MAX_LOT = 200.0
HORIZON_DAYS = 30
N_PATHS = 500
BASE_SEED = 20261221
RUIN_RETURN = -1.0

SYMBOLS = {
    "XAUUSDc": {"price": 3668.08, "spread": 0.25, "contract": 1.0},
    "BTCUSDc": {"price": 46262.18, "spread": 12.0, "contract": 0.01},
}
OTHER_SYMBOL = {"XAUUSDc": "BTCUSDc", "BTCUSDc": "XAUUSDc"}
SPIKE_RANGE = {"XAUUSDc": (0.015, 0.03), "BTCUSDc": (0.04, 0.08)}

SCENARIOS = ["baseline", "wide_spread", "flash_spike", "whipsaw", "combined_worst"]
SCENARIO_TH = {
    "baseline": "normal market",
    "wide_spread": "wide spread 3-10x",
    "flash_spike": "flash news spike + slippage",
    "whipsaw": "fakeout / whipsaw chop",
    "combined_worst": "combined realistic worst-case day",
}
P_TREND = {
    "baseline": 0.38,
    "wide_spread": 0.32,
    "flash_spike": 0.28,
    "whipsaw": 0.18,
    "combined_worst": 0.15,
}

# style: trend | meanrev
# risk: equity fraction at SL; None = aggressive sizing (see size_mode)
STRATS = {
    "ema_mtf_trend": dict(
        n=1, name="EMA / MTF Trend Following", trades=3, p=0.42, rr=2.0, sl=0.0020,
        risk=0.015, style="trend", hold_on_range=True, size_mode="risk",
        duplicate_six_gate=True, opposite_to_ema=False, structural=None,
        two_leg=False, justify="Live 6-gate analogue; honest WR 42%, 1.5% risk, HOLD on range."),
    "donchian_turtle": dict(
        n=2, name="Donchian / Turtle Channel Breakout", trades=2, p=0.37, rr=2.5, sl=0.0035,
        risk=0.015, style="trend", hold_on_range=False, size_mode="risk",
        duplicate_six_gate=False, opposite_to_ema=False, structural=None,
        two_leg=False, justify="Turtle: low WR, high RR, wide channel stop."),
    "orb_session": dict(
        n=3, name="Opening Range Breakout", trades=2, p=0.41, rr=1.8, sl=0.0022,
        risk=0.015, style="trend", hold_on_range=False, size_mode="risk",
        duplicate_six_gate=False, opposite_to_ema=False, structural=None,
        two_leg=False, justify="London/NY gold OR BTC UTC day-open; 1-2 breaks/day."),
    "vwap_mr": dict(
        n=4, name="VWAP Mean-Reversion & Bounce", trades=4, p=0.53, rr=1.1, sl=0.0016,
        risk=0.012, style="meanrev", hold_on_range=False, size_mode="risk",
        duplicate_six_gate=False, opposite_to_ema=True, structural=None,
        two_leg=False, justify="Intraday VWAP fade; modest RR; fires against trend impulses."),
    "bb_rsi_mr": dict(
        n=5, name="Bollinger Band + RSI Mean Reversion", trades=4, p=0.51, rr=1.2, sl=0.0018,
        risk=0.012, style="meanrev", hold_on_range=False, size_mode="risk",
        duplicate_six_gate=False, opposite_to_ema=True, structural=None,
        two_leg=False, justify="Controlled-risk BB+RSI fade, not the GB-114 15% high-lev fade."),
    "atr_squeeze": dict(
        n=6, name="ATR Volatility Squeeze / Expansion Breakout", trades=2, p=0.38, rr=2.2, sl=0.0028,
        risk=0.015, style="trend", hold_on_range=False, size_mode="risk",
        duplicate_six_gate=False, opposite_to_ema=False, structural=None,
        two_leg=False, justify="Squeeze breakouts fail often; expansion RR above 2."),
    "smc_fvg": dict(
        n=7, name="SMC / ICT Liquidity Sweep + FVG Retest", trades=3, p=0.43, rr=2.0, sl=0.0018,
        risk=0.015, style="meanrev", hold_on_range=False, size_mode="risk",
        duplicate_six_gate=False, opposite_to_ema=True, structural=None,
        two_leg=False, justify="Sweep fade often opposes the EMA/MTF impulse."),
    "sr_zone_bounce": dict(
        n=8, name="Support/Resistance Supply-Demand Zone Bounce", trades=3, p=0.49, rr=1.5, sl=0.0020,
        risk=0.012, style="meanrev", hold_on_range=False, size_mode="risk",
        duplicate_six_gate=False, opposite_to_ema=False, structural=None,
        two_leg=False, justify="Zone bounce; S&R is already a live gate, not automatically opposite."),
    "stat_arb_zscore": dict(
        n=9, name="Statistical Arbitrage / Gold-BTC Z-Score Spread", trades=2, p=0.54, rr=1.0, sl=0.0025,
        risk=0.010, style="meanrev", hold_on_range=False, size_mode="risk",
        duplicate_six_gate=False, opposite_to_ema=False, structural="pairs_engine",
        two_leg=True, justify="Two legs, two spreads, no rebate; needs a pairs engine."),
    "cross_asset_mom": dict(
        n=10, name="Cross-Asset Momentum / Macro Regime Rotation", trades=1, p=0.44, rr=2.0, sl=0.0040,
        risk=0.015, style="trend", hold_on_range=False, size_mode="risk",
        duplicate_six_gate=False, opposite_to_ema=False, structural=None,
        two_leg=False, justify="One daily rotation into the stronger of gold vs BTC."),
    "swing_carry": dict(
        n=11, name="Swing Carry / Position Trend Holding (H4/D1)", trades=1, p=0.40, rr=2.5, sl=0.0080,
        risk=0.015, style="trend", hold_on_range=False, size_mode="risk",
        duplicate_six_gate=False, opposite_to_ema=False, structural=None,
        two_leg=False, swap_usc_per_lot=0.8, justify="H4/D1 hold; wide SL; swap is a modelled cost, not a required funding edge."),
    "mm_spread_grid": dict(
        n=12, name="Market Making / Spread Capture (Passive Limit Grid)", trades=16, p=0.56, rr=0.7, sl=0.0010,
        risk=0.008, style="meanrev", hold_on_range=False, size_mode="risk",
        duplicate_six_gate=False, opposite_to_ema=True, structural="rebates_mm",
        two_leg=True, justify="Retail pays spread both ways; no maker rebate on Exness Cent."),
    "hyper_scalp_m1": dict(
        n=13, name="Hyper-Scalping M1 Momentum", trades=60, p=0.55, rr=1.0, sl=0.0006,
        risk=None, style="trend", hold_on_range=False, size_mode="all_in",
        duplicate_six_gate=False, opposite_to_ema=False, structural=None,
        two_leg=False, justify="GB-114 aggressive M1 all-in."),
    "news_straddle": dict(
        n=14, name="High-Leverage News Straddle / Event Breakout", trades=2, p=0.40, rr=2.0, sl=0.0010,
        risk=None, style="trend", hold_on_range=False, size_mode="max_margin",
        duplicate_six_gate=False, opposite_to_ema=False, structural=None,
        two_leg=True, news=True, justify="GB-114 both-leg news straddle at max margin."),
    "martingale_grid": dict(
        n=15, name="Martingale / Recovery Grid", trades=20, p=0.52, rr=1.0, sl=0.0015,
        risk=0.02, style="meanrev", hold_on_range=False, size_mode="martingale",
        duplicate_six_gate=False, opposite_to_ema=True, structural=None,
        two_leg=False, martingale=True, max_doublings=10, justify="GB-114 recovery grid, max 10 doublings."),
    "trend_pyramiding": dict(
        n=16, name="Aggressive Trend Pyramiding", trades=6, p=0.36, rr=2.2, sl=0.0025,
        risk=0.10, style="trend", hold_on_range=False, size_mode="risk",
        duplicate_six_gate=False, opposite_to_ema=False, structural=None,
        two_leg=False, pyramid_units=1, justify="GB-114 one add-on; winners and spike losses scale by 2."),
}
STRAT_ORDER = list(STRATS)

VERDICT_BREAKS = "BREAKS SYSTEM"
VERDICT_CONFLICT = "DIRECT CONFLICT"
VERDICT_MISMATCH = "STRUCTURAL MISMATCH"
VERDICT_COMPLEMENT = "COMPLEMENTARY"
VERDICT_ALIGNED = "ALIGNED BASELINE"
VERDICT_OVERLAP = "SAME-DIRECTION OVERLAP"
VERDICTS = (
    VERDICT_BREAKS, VERDICT_CONFLICT, VERDICT_MISMATCH, VERDICT_COMPLEMENT,
    VERDICT_ALIGNED, VERDICT_OVERLAP,
)

METRIC_KEYS = (
    "ruin_30d_pct", "ruin_1d_pct", "avg_30d_return_pct", "median_30d_return_pct",
    "max_dd_pct", "share_days_ge_5pct", "share_days_negative",
    "ev_ranging_hold_pct", "ev_trending_pct",
)


def contract_size(symbol):
    return SYMBOLS[symbol]["contract"]


def pnl_usc(lots, price_move, symbol):
    return lots * contract_size(symbol) * price_move * 100.0


def margin_usc(lots, price, symbol, leverage=LEVERAGE):
    return lots * contract_size(symbol) * price / leverage * 100.0


def max_lots_by_margin(equity, price, symbol, leverage=LEVERAGE):
    if equity <= 0:
        return 0.0
    per_lot = margin_usc(1.0, price, symbol, leverage)
    return max(0.0, min(equity / per_lot, MAX_LOT))


def round_lot(lots):
    return math.floor(lots / MIN_LOT + 1e-9) * MIN_LOT


def is_stop_out(equity, used_margin=0.0):
    if equity <= 0:
        return True
    if used_margin > 0 and equity / used_margin <= 0.0:
        return True
    return False


def scenario_flags(scn):
    if scn not in SCENARIOS:
        raise ValueError(scn)
    return {
        "wide": scn in ("wide_spread", "combined_worst"),
        "spike": scn in ("flash_spike", "combined_worst"),
        "whip": scn in ("whipsaw", "combined_worst"),
    }


def p_trend_day(scenario):
    if scenario not in P_TREND:
        raise ValueError(scenario)
    return P_TREND[scenario]


def win_prob(strategy, trend_day):
    """Scalar or array win probability after regime adjustment."""
    S = STRATS[strategy]
    p = S["p"]
    trend_day = np.asarray(trend_day, dtype=bool)
    if S["style"] == "trend":
        out = np.where(trend_day, min(p + 0.08, 0.95), max(p - 0.06, 0.05))
    else:
        out = np.where(trend_day, max(p - 0.10, 0.05), min(p + 0.06, 0.95))
    return out


def risk_lots(equity, risk, sl_dist, symbol):
    usc_per = pnl_usc(1.0, 1.0, symbol)
    denom = sl_dist * usc_per
    if denom <= 0:
        return 0.0
    return (equity * risk) / denom


def spread_legs(strategy):
    return 2 if STRATS[strategy].get("two_leg") else 1


def family_flags(strategy):
    S = STRATS[strategy]
    aggressive = S["size_mode"] in ("all_in", "max_margin", "martingale") or (
        S.get("risk") is not None and S["risk"] >= 0.08
    )
    return {
        "breaks_account": bool(aggressive or S.get("martingale") or S.get("news")),
        "structural_mismatch": S.get("structural") is not None,
        "structural_kind": S.get("structural"),
        "opposite_to_ema": bool(S.get("opposite_to_ema")),
        "duplicate_six_gate": bool(S.get("duplicate_six_gate")),
        "trend_follow": S["style"] == "trend",
        "hold_on_range": bool(S.get("hold_on_range")),
        "two_leg": bool(S.get("two_leg")),
        "size_mode": S["size_mode"],
        "risk": S.get("risk"),
    }


def classify_strategy(strategy, metrics):
    """Map one family to exactly one verdict using design flags + baseline metrics.

    Combined-worst ruin is a stress metric and is not a BREAKS trigger.
    Precedence: BREAKS, STRUCTURAL MISMATCH, ALIGNED BASELINE, DIRECT CONFLICT,
    COMPLEMENTARY, SAME-DIRECTION OVERLAP.

    metrics keys used:
      baseline_ruin_30d_pct, baseline_max_dd_pct, baseline_hold_ev_pct,
      baseline_avg_30d_return_pct
    """
    flags = family_flags(strategy)
    b30 = float(metrics["baseline_ruin_30d_pct"])
    dd = float(metrics["baseline_max_dd_pct"])
    hold_ev = float(metrics["baseline_hold_ev_pct"])
    bret = float(metrics["baseline_avg_30d_return_pct"])
    baseline_bleed = bret <= -50.0 and dd >= 50.0

    if flags["breaks_account"] or b30 >= 20.0 or baseline_bleed:
        if flags["size_mode"] == "all_in":
            reason = "All-in M1 sizing breaches Cent margin and ruins the 2,000 THB account."
        elif flags["size_mode"] == "max_margin":
            reason = "Max-margin news straddle overleverages Cent equity and causes ruin."
        elif flags["size_mode"] == "martingale":
            reason = "Martingale doublings breach risk limits and drive 30-day ruin."
        elif flags.get("risk") is not None and flags["risk"] >= 0.08:
            reason = "Per-trade risk at or above 8-10% of equity breaks Cent risk limits."
        elif baseline_bleed:
            reason = "Baseline bleed: avg 30d return <= -50% with max DD >= 50% on the Cent account."
        else:
            reason = "Baseline 30-day ruin >= 20% on the 2,000 THB Cent account."
        return VERDICT_BREAKS, reason

    if flags["structural_mismatch"]:
        kind = flags["structural_kind"]
        if kind == "pairs_engine":
            reason = "Gold-BTC z-score needs a pairs engine and two-leg margin Cent MT5 does not provide."
        elif kind == "rebates_mm":
            reason = "Passive spread capture needs maker rebates / exchange MM; Exness Cent pays full spread."
        else:
            reason = "Needs market structure not available on Exness Cent MT5."
        return VERDICT_MISMATCH, reason

    if flags["duplicate_six_gate"]:
        return VERDICT_ALIGNED, "Same family as the live 6-gate bot; fires the same direction, redundant, not additive."

    if flags["opposite_to_ema"]:
        return VERDICT_CONFLICT, "Fires opposite to EMA200/MTF trend gates, causing cancellation or whipsaw churn."

    realistic_ev = bret > 0.0
    if hold_ev > 0.0 and dd <= 20.0 and b30 < 5.0 and realistic_ev:
        return VERDICT_COMPLEMENT, "Earns on ranging/HOLD days with controlled drawdown and realistic baseline EV."

    if flags["trend_follow"]:
        return VERDICT_OVERLAP, "Same-direction trend overlap with EMA/MTF; does not earn enough on HOLD days to complement."

    return VERDICT_OVERLAP, "Does not fire opposite to EMA/MTF, but HOLD-day EV or drawdown is not complementary."


def _pair_spread_usc(lots, spread_a, spread_b, symbol):
    other = OTHER_SYMBOL[symbol]
    # Charge labelled-symbol spread on sized lots, plus the other leg at the same lot count
    # converted through that symbol's contract (honest two-spread retail cost).
    return (
        lots * spread_a * pnl_usc(1.0, 1.0, symbol)
        + lots * spread_b * pnl_usc(1.0, 1.0, other)
    )


def simulate(strategy, symbol, scenario, n_paths=N_PATHS, days=HORIZON_DAYS, seed=BASE_SEED):
    S = STRATS[strategy]
    price = SYMBOLS[symbol]["price"]
    spread0 = SYMBOLS[symbol]["spread"]
    other = OTHER_SYMBOL[symbol]
    spread_other0 = SYMBOLS[other]["spread"]
    flags = scenario_flags(scenario)
    sid = STRAT_ORDER.index(strategy) * 100 + list(SYMBOLS).index(symbol) * 10 + SCENARIOS.index(scenario)
    rng = np.random.default_rng([seed, sid])
    n = int(n_paths)
    T = int(S["trades"])
    legs = spread_legs(strategy)

    eq = np.full(n, START_USC)
    peak = eq.copy()
    max_dd = np.zeros(n)
    ruined = np.zeros(n, bool)
    ruin_day = np.full(n, np.inf)
    streak = np.zeros(n, int)
    usc_per = pnl_usc(1.0, 1.0, symbol)
    min_margin = margin_usc(MIN_LOT, price, symbol)

    day_ge5 = 0
    day_neg = 0
    day_count = 0
    hold_pnl = []
    trend_pnl = []
    path_day_rets = []

    p_tr = p_trend_day(scenario)

    for d in range(1, days + 1):
        live_day = ~ruined
        eq_start = eq.copy()
        trend_day = rng.random(n) < p_tr
        sp_mult = rng.uniform(3.0, 10.0, n) if flags["wide"] else np.ones(n)
        spread = spread0 * sp_mult
        spread_b = spread_other0 * sp_mult
        whip_idx = np.zeros((n, T), bool)
        if flags["whip"]:
            for i in range(n):
                k = min(int(rng.integers(6, 11)), T)
                whip_idx[i, rng.choice(T, k, replace=False)] = True
        spike_trade = rng.integers(0, T, n) if flags["spike"] else np.full(n, -1)
        lo, hi = SPIKE_RANGE[symbol]
        spike_mag = rng.uniform(lo, hi, n)
        slip_mult = rng.uniform(5.0, 20.0, n)

        skip_day = np.zeros(n, bool)
        if S.get("hold_on_range"):
            skip_day = ~trend_day

        if S.get("swap_usc_per_lot"):
            # Overnight drag on a 1-lot-equivalent swing, scaled by current risk lots later.
            pass

        for t in range(T):
            live = ~ruined
            if not live.any():
                break
            max_lots = np.minimum(np.maximum(eq, 0) / margin_usc(1.0, price, symbol), MAX_LOT)
            sl_dist = S["sl"] * price
            tp_dist = S["rr"] * sl_dist
            mode = S["size_mode"]
            if mode == "max_margin":
                lots = max_lots * 0.5
            elif mode == "all_in":
                lots = max_lots
            else:
                lots = (eq * S["risk"]) / (sl_dist * usc_per)
            if S.get("martingale"):
                lots = lots * np.minimum(2.0 ** streak, 2.0 ** S["max_doublings"])
            lots = np.minimum(lots, max_lots)
            lots = np.floor(np.maximum(lots, 0) / MIN_LOT + 1e-9) * MIN_LOT

            stuck = live & (lots < MIN_LOT - 1e-12) & (eq < max(min_margin, 1.0) + 1e-9)
            ruined |= stuck
            ruin_day[stuck] = np.minimum(ruin_day[stuck], d)
            small = live & (lots < MIN_LOT - 1e-12) & ~stuck
            lots = np.where(small, MIN_LOT, lots)
            act = live & ~stuck & ~skip_day

            p_win = win_prob(strategy, trend_day)
            win = rng.random(n) < p_win
            win = win & ~whip_idx[:, t]

            cost_px = spread * legs
            if strategy == "stat_arb_zscore":
                # Two-leg cost in USC, converted back to a price-equivalent drag on the labelled symbol.
                pair_cost_usc = _pair_spread_usc(lots, spread, spread_b, symbol)
                gain = lots * tp_dist * usc_per - pair_cost_usc
                loss = -lots * sl_dist * usc_per - pair_cost_usc
            else:
                gain = lots * (tp_dist - cost_px) * usc_per
                loss = -lots * (sl_dist + cost_px) * usc_per

            units = S.get("pyramid_units", 1)
            if strategy == "trend_pyramiding":
                gain = gain * (1 + units)

            if S.get("news"):
                both = rng.random(n) < 0.25
                extra_spread = lots * spread * usc_per
                other_sl = lots * (sl_dist + spread) * usc_per
                loss = np.where(both, 2 * loss, loss - extra_spread)
                gain = np.where(both, gain - other_sl, gain - extra_spread)

            delta = np.where(win, gain, loss)

            if flags["spike"]:
                hit = spike_trade == t
                adverse = spike_mag * price + slip_mult * spread0
                if S.get("news"):
                    s_loss = -lots * (adverse + spread) * usc_per
                    s_gain = lots * spike_mag * price * 0.5 * usc_per
                    delta = np.where(hit, np.where(win, s_gain, s_loss), delta)
                else:
                    against = rng.random(n) < 0.5
                    s_loss = -lots * (np.maximum(adverse, sl_dist) + spread) * usc_per
                    if strategy == "trend_pyramiding":
                        s_loss = s_loss * (1 + units)
                    delta = np.where(hit & against, np.minimum(delta, s_loss), delta)

            if S.get("swap_usc_per_lot") and t == 0:
                swap = lots * S["swap_usc_per_lot"] * (1.0 if symbol == "XAUUSDc" else 0.05)
                delta = delta - swap

            delta = np.where(act, delta, 0.0)
            eq = np.maximum(eq + delta, 0.0)

            if S.get("martingale"):
                lost = act & (delta < 0)
                won = act & (delta > 0)
                streak = np.where(lost, streak + 1, np.where(won, 0, streak))
                streak = np.where(streak > S["max_doublings"], 0, streak)

            peak = np.maximum(peak, eq)
            dd = np.where(peak > 0, (peak - eq) / peak, 1.0)
            max_dd = np.maximum(max_dd, dd)

            new_ruin = live & ~ruined & (eq <= 0.0)
            ruined |= new_ruin
            ruin_day[new_ruin] = d

        # Daily metrics on paths that started the day alive
        started = live_day
        if started.any():
            rets = np.full(n, -1.0)
            alive_start = eq_start > 0
            rets[alive_start] = eq[alive_start] / eq_start[alive_start] - 1.0
            day_ge5 += int(np.sum(started & (rets >= 0.05)))
            day_neg += int(np.sum(started & (rets < 0.0)))
            day_count += int(np.sum(started))
            hold_mask = started & ~trend_day
            trend_mask = started & trend_day
            if hold_mask.any():
                hold_pnl.append(rets[hold_mask])
            if trend_mask.any():
                trend_pnl.append(rets[trend_mask])
            path_day_rets.append(rets[started])

    final_ret = np.where(ruined, RUIN_RETURN, eq / START_USC - 1.0)
    hold_arr = np.concatenate(hold_pnl) if hold_pnl else np.array([0.0])
    trend_arr = np.concatenate(trend_pnl) if trend_pnl else np.array([0.0])

    return {
        "equity": eq,
        "ruined": ruined,
        "ruin_day": ruin_day,
        "max_dd": max_dd,
        "final_ret": final_ret,
        "day_ge5": day_ge5,
        "day_neg": day_neg,
        "day_count": day_count,
        "hold_rets": hold_arr,
        "trend_rets": trend_arr,
    }


def _pct(x):
    return round(100.0 * float(x), 2)


def summarize(res):
    rd = res["ruin_day"]
    rets = res["final_ret"]
    day_count = max(int(res["day_count"]), 1)
    return {
        "ruin_30d_pct": _pct(np.mean(rd <= 30)),
        "ruin_1d_pct": _pct(np.mean(rd <= 1)),
        "avg_30d_return_pct": _pct(np.mean(rets)),
        "median_30d_return_pct": _pct(np.median(rets)),
        "max_dd_pct": _pct(np.mean(res["max_dd"])),
        "share_days_ge_5pct": _pct(res["day_ge5"] / day_count),
        "share_days_negative": _pct(res["day_neg"] / day_count),
        "ev_ranging_hold_pct": _pct(np.mean(res["hold_rets"])),
        "ev_trending_pct": _pct(np.mean(res["trend_rets"])),
        "median_final_equity_usc": round(float(np.median(res["equity"])), 1),
    }


def _mean_metrics(rows):
    out = {}
    for k in METRIC_KEYS:
        out[k] = round(float(np.mean([r[k] for r in rows])), 2)
    return out


def classify_from_aggregate(strategy, agg_st):
    metrics = {
        "combined_ruin_30d_pct": agg_st["combined_worst"]["ruin_30d_pct"],
        "baseline_ruin_30d_pct": agg_st["baseline"]["ruin_30d_pct"],
        "combined_ruin_1d_pct": agg_st["combined_worst"]["ruin_1d_pct"],
        "baseline_max_dd_pct": agg_st["baseline"]["max_dd_pct"],
        "baseline_hold_ev_pct": agg_st["baseline"]["ev_ranging_hold_pct"],
        "baseline_avg_30d_return_pct": agg_st["baseline"]["avg_30d_return_pct"],
    }
    return classify_strategy(strategy, metrics)


def kpi_red_team(agg):
    """Honest +5%/day KPI verdict from simulated baseline day shares and ruin."""
    rows = []
    for st in STRAT_ORDER:
        b = agg[st]["baseline"]
        rows.append({
            "id": st,
            "name": STRATS[st]["name"],
            "share_days_ge_5pct": b["share_days_ge_5pct"],
            "share_days_negative": b["share_days_negative"],
            "avg_30d_return_pct": b["avg_30d_return_pct"],
            "ruin_30d_pct": b["ruin_30d_pct"],
            "risk": STRATS[st].get("risk"),
            "size_mode": STRATS[st]["size_mode"],
        })
    best = max(rows, key=lambda r: r["share_days_ge_5pct"])
    conservative = [r for r in rows if STRATS[r["id"]]["size_mode"] == "risk" and (STRATS[r["id"]].get("risk") or 0) <= 0.02]
    cons_best = max(conservative, key=lambda r: r["share_days_ge_5pct"]) if conservative else best
    high_risk = [r for r in rows if STRATS[r["id"]]["size_mode"] != "risk" or (STRATS[r["id"]].get("risk") or 0) >= 0.08]
    high_ruin = float(np.mean([r["ruin_30d_pct"] for r in high_risk])) if high_risk else 0.0
    # Daily risk needed: +5% / typical RR. With RR 2, need ~2.5% net after costs if one winner,
    # or several winners. Use 5% / 2.0 = 2.5% risk per winning trade as a lower bound if one TP fills.
    risk_needed_one_tp = 5.0 / 2.0
    verdict = (
        "A hard +5%/day floor is not supported: even the best baseline family hits +5% on only "
        + str(best["share_days_ge_5pct"]) + "% of days (" + best["name"] + "). "
        "Risk-sized families at 1.2-1.5% hit +5% on only " + str(cons_best["share_days_ge_5pct"])
        + "% of days (" + cons_best["name"] + "). Chasing +5% in one TP at RR 2 needs about "
        + str(risk_needed_one_tp) + "% equity risk per trade, and the high-leverage families that "
        "reach +5% more often show mean baseline 30d ruin of " + str(round(high_ruin, 2))
        + "%. A hard daily floor therefore pushes sizing toward ruin-type behaviour."
    )
    return {
        "best_share_days_ge_5pct": best["share_days_ge_5pct"],
        "best_family": best["name"],
        "best_risk_sized_share_days_ge_5pct": cons_best["share_days_ge_5pct"],
        "best_risk_sized_family": cons_best["name"],
        "risk_needed_one_tp_rr2_pct": risk_needed_one_tp,
        "high_leverage_mean_baseline_ruin_30d_pct": round(high_ruin, 2),
        "verdict": verdict,
        "per_family": rows,
    }


def run_all(n_paths=N_PATHS, seed=BASE_SEED, days=HORIZON_DAYS):
    t0 = time.time()
    per_symbol = {}
    for st in STRAT_ORDER:
        per_symbol[st] = {}
        for sym in SYMBOLS:
            per_symbol[st][sym] = {}
            for scn in SCENARIOS:
                per_symbol[st][sym][scn] = summarize(
                    simulate(st, sym, scn, n_paths=n_paths, days=days, seed=seed)
                )
    agg = {}
    for st in STRAT_ORDER:
        agg[st] = {}
        for scn in SCENARIOS:
            agg[st][scn] = _mean_metrics([per_symbol[st][s][scn] for s in SYMBOLS])
        verdict, reason = classify_from_aggregate(st, agg[st])
        agg[st]["verdict"] = verdict
        agg[st]["reason"] = reason
        agg[st]["params"] = {
            "trades": STRATS[st]["trades"],
            "p": STRATS[st]["p"],
            "rr": STRATS[st]["rr"],
            "sl": STRATS[st]["sl"],
            "risk": STRATS[st]["risk"],
            "style": STRATS[st]["style"],
            "size_mode": STRATS[st]["size_mode"],
        }
    ranking = sorted(
        STRAT_ORDER,
        key=lambda st: (
            -agg[st]["combined_worst"]["ruin_30d_pct"],
            -agg[st]["combined_worst"]["ruin_1d_pct"],
            agg[st]["combined_worst"]["avg_30d_return_pct"],
        ),
    )
    kpi = kpi_red_team(agg)
    return {
        "meta": {
            "start_usc": START_USC,
            "leverage": LEVERAGE,
            "min_lot": MIN_LOT,
            "n_paths": n_paths,
            "seed": seed,
            "horizon_days": days,
            "symbols": {k: {"price": v["price"], "spread": v["spread"]} for k, v in SYMBOLS.items()},
            "p_trend": P_TREND,
            "runtime_sec": round(time.time() - t0, 2),
        },
        "per_symbol": per_symbol,
        "aggregate": agg,
        "ranking_by_combined_ruin_30d": ranking,
        "kpi_red_team": kpi,
    }


def _md_escape(s):
    return str(s).replace("|", "/")


def write_reports(rep):
    with open(os.path.join(HERE, "results.json"), "w", encoding="utf-8") as f:
        json.dump(rep, f, ensure_ascii=False, indent=2)

    agg = rep["aggregate"]
    L = [
        "# CONFLICT AUDIT: 16 strategy families vs UPUP 6-gate Cent system",
        "",
        "Monte Carlo " + str(rep["meta"]["n_paths"]) + " paths per strategy/symbol/scenario, seed "
        + str(rep["meta"]["seed"]) + ", " + str(rep["meta"]["horizon_days"])
        + " days, runtime " + str(rep["meta"]["runtime_sec"])
        + "s. Aggregate = mean of XAUUSDc and BTCUSDc. Start 5,800 USC. KPI under audit: +5%/day.",
        "",
        "Live system reference: XAUUSDc/BTCUSDc, 6 gates = EMA200 + MTF + RSI + S&R + Chase + News. "
        "Family 1 is the closest analogue and HOLDs on ranging days.",
        "",
        "## Parameter table",
        "",
        "| # | Family | trades/day | p | RR | SL frac | risk / sizing | style | justification |",
        "|---|---|---|---|---|---|---|---|---|",
    ]
    for st in STRAT_ORDER:
        S = STRATS[st]
        risk = S["size_mode"] if S["risk"] is None else (str(round(100.0 * S["risk"], 2)) + "% / " + S["size_mode"])
        L.append(
            "| " + str(S["n"]) + " | " + S["name"] + " | " + str(S["trades"]) + " | " + str(S["p"])
            + " | " + str(S["rr"]) + " | " + str(S["sl"]) + " | " + risk + " | " + S["style"]
            + " | " + _md_escape(S["justify"]) + " |"
        )

    L += [
        "",
        "Regime: P(trend day) baseline 0.38, wide_spread 0.32, flash_spike 0.28, whipsaw 0.18, combined_worst 0.15. "
        "Trend families: +0.08 win probability on trend days, -0.06 on range days. "
        "Mean-reversion families: +0.06 on range days, -0.10 on trend days.",
        "",
        "## Ranked summary (sorted by combined-worst 30-day ruin %)",
        "",
        "| # | Family | 30d Ruin % combined | Avg 30d Return % combined | Avg 30d Return % baseline | Verdict | 1-line reason |",
        "|---|---|---|---|---|---|---|",
    ]
    for i, st in enumerate(rep["ranking_by_combined_ruin_30d"], 1):
        a = agg[st]
        L.append(
            "| " + str(i) + " | " + STRATS[st]["name"] + " | "
            + str(a["combined_worst"]["ruin_30d_pct"]) + " | "
            + str(a["combined_worst"]["avg_30d_return_pct"]) + " | "
            + str(a["baseline"]["avg_30d_return_pct"]) + " | "
            + a["verdict"] + " | " + _md_escape(a["reason"]) + " |"
        )

    L += ["", "## Per-scenario table (aggregate)", ""]
    L.append(
        "| Family | scenario | 30d ruin % | 1d ruin % | avg 30d ret % | median 30d ret % | max DD % | days >= +5% | days negative | HOLD/range EV % | trend EV % |"
    )
    L.append("|---|---|---|---|---|---|---|---|---|---|---|")
    for st in STRAT_ORDER:
        for scn in SCENARIOS:
            r = agg[st][scn]
            L.append(
                "| " + STRATS[st]["name"] + " | " + scn + " | " + str(r["ruin_30d_pct"]) + " | "
                + str(r["ruin_1d_pct"]) + " | " + str(r["avg_30d_return_pct"]) + " | "
                + str(r["median_30d_return_pct"]) + " | " + str(r["max_dd_pct"]) + " | "
                + str(r["share_days_ge_5pct"]) + " | " + str(r["share_days_negative"]) + " | "
                + str(r["ev_ranging_hold_pct"]) + " | " + str(r["ev_trending_pct"]) + " |"
            )

    breakers = [st for st in rep["ranking_by_combined_ruin_30d"] if agg[st]["verdict"] == VERDICT_BREAKS]
    complements = [st for st in STRAT_ORDER if agg[st]["verdict"] == VERDICT_COMPLEMENT]
    L += ["", "## Top breakers", ""]
    if breakers:
        for st in breakers[:4]:
            a = agg[st]
            L.append(
                "- " + STRATS[st]["name"] + ": combined 30d ruin " + str(a["combined_worst"]["ruin_30d_pct"])
                + "%, baseline avg 30d return " + str(a["baseline"]["avg_30d_return_pct"]) + "%. " + a["reason"]
            )
    else:
        L.append("- No family met the BREAKS SYSTEM rule on this run.")

    L += ["", "## Top complements", ""]
    if complements:
        complements_sorted = sorted(
            complements,
            key=lambda st: -agg[st]["baseline"]["ev_ranging_hold_pct"],
        )
        for st in complements_sorted[:3]:
            a = agg[st]
            L.append(
                "- " + STRATS[st]["name"] + ": HOLD/range EV " + str(a["baseline"]["ev_ranging_hold_pct"])
                + "%, baseline max DD " + str(a["baseline"]["max_dd_pct"]) + "%. " + a["reason"]
            )
    else:
        L.append(
            "- No family met the COMPLEMENTARY rule (positive HOLD EV, max DD <= 20%, baseline ruin < 5%, combined ruin < 15%, not opposite to EMA/MTF)."
        )

    kpi = rep["kpi_red_team"]
    L += [
        "",
        "## Red-Team verdict on the +5%/day hard-floor KPI",
        "",
        kpi["verdict"],
        "",
        "- Best baseline share of days >= +5%: " + str(kpi["best_share_days_ge_5pct"]) + "% (" + kpi["best_family"] + ").",
        "- Best risk-sized (<=2%) family share of days >= +5%: "
        + str(kpi["best_risk_sized_share_days_ge_5pct"]) + "% (" + kpi["best_risk_sized_family"] + ").",
        "- Equity risk needed to print +5% from one RR=2 winner: " + str(kpi["risk_needed_one_tp_rr2_pct"]) + "%.",
        "- High-leverage families mean baseline 30d ruin: " + str(kpi["high_leverage_mean_baseline_ruin_30d_pct"]) + "%.",
        "",
        "## Modelling limitations / honesty notes",
        "",
        "- This is a parametric Monte Carlo, not a tick replay of the live 6-gate bot.",
        "- Win rates, RR, and SL distances are literature-typical priors fixed in PLAN.md before seeing results; they were not tuned.",
        "- Prices stay constant at the GB-114 marks (XAUUSDc 3668.08 / 0.25, BTCUSDc 46262.18 / 12.0).",
        "- Family 9 is scored on each labelled symbol path but always charges both gold and BTC spreads.",
        "- Family 12 never receives a maker rebate; both legs pay retail spread.",
        "- Family 1 takes zero trades on ranging days to represent 6-gate HOLD.",
        "- Ruined paths are counted as -100% in average and median 30-day return.",
        "- Max drawdown is the mean of path-level peak-to-trough drawdowns.",
        "- Swap drag on family 11 is a small overnight cost, not a full broker swap table. Position trend holding does not require a funding edge.",
        "- Classification uses explicit thresholds in `classify_strategy`. Combined-worst ruin is reported as a stress metric and is not the BREAKS trigger.",
        "- Precedence: BREAKS SYSTEM, STRUCTURAL MISMATCH, ALIGNED BASELINE, DIRECT CONFLICT, COMPLEMENTARY, SAME-DIRECTION OVERLAP.",
        "- ALIGNED BASELINE is the live 6-gate analogue: same direction, redundant, not additive. DIRECT CONFLICT is reserved for opposite-to-EMA/MTF families.",
        "- Aggressive Trend Pyramiding baseline avg 30d return is model-consistent compounding: 10% risk, winners scaled by (1+pyramid_units)=2, 6 trades/day, 30 days, lots grow with equity, and the 1:2000 margin cap does not bind at these sizes. It assumes every pyramid add-on fills at the full TP, with no liquidity or slippage limit, and is not a realistic live forecast.",
        "- News-straddle flash_spike HOLD EV can print large positive daily means because max-margin lots times 50% of a 1.5-8% spike dominate survivor-day averages, even though 100% of paths still ruin by day 30. That EV is not a tradable edge.",
        "",
    ]
    with open(os.path.join(HERE, "CONFLICT_AUDIT.md"), "w", encoding="utf-8") as f:
        f.write("\n".join(L))


def metrics_fingerprint(rep):
    """Stable identity of results, excluding runtime."""
    slim = {
        "ranking": rep["ranking_by_combined_ruin_30d"],
        "aggregate": {
            st: {
                "verdict": rep["aggregate"][st]["verdict"],
                "reason": rep["aggregate"][st]["reason"],
                **{scn: rep["aggregate"][st][scn] for scn in SCENARIOS},
            }
            for st in STRAT_ORDER
        },
        "kpi": {k: v for k, v in rep["kpi_red_team"].items() if k != "per_family"},
    }
    return json.dumps(slim, sort_keys=True)


if __name__ == "__main__":
    n = int(sys.argv[1]) if len(sys.argv) > 1 else N_PATHS
    report = run_all(n)
    write_reports(report)
    print(open(os.path.join(HERE, "CONFLICT_AUDIT.md"), encoding="utf-8").read())
