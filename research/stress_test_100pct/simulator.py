
"""Adversarial Monte Carlo stress-test of 5 '100%/day' trading theories.

Research only. Offline simulation: no broker, no network, no bot access.
Account: Exness Standard Cent, equity in USC. Start 5,800 USC (~2,000 THB).
Target 50x = 290,000 USC (~100,000 THB). Leverage 1:2000, stop-out at 0% margin
level (equity <= 0). Min lot 0.01.

Symbols (Exness specs):
  XAUUSDc: contract 1 oz per lot   -> 100 USC per $1 move per 1.00 lot
  BTCUSDc: contract 0.01 BTC/lot   -> 1 USC per $1 move per 1.00 lot
  => pnl_usc = lots * contract * price_move_usd * 100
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
TARGET_USC = 50.0 * START_USC
LEVERAGE = 2000.0
MIN_LOT = 0.01
MAX_LOT = 200.0
HORIZON_DAYS = 30
N_PATHS = 500
BASE_SEED = 20261221

SYMBOLS = {
    "XAUUSDc": {"price": 3668.08, "spread": 0.25},
    "BTCUSDc": {"price": 46262.18, "spread": 12.0},
}
SPIKE_RANGE = {"XAUUSDc": (0.015, 0.03), "BTCUSDc": (0.04, 0.08)}

SCENARIOS = ["baseline", "wide_spread", "flash_spike", "whipsaw", "combined_worst"]
SCENARIO_TH = {
    "baseline": "normal market",
    "wide_spread": "wide spread 3-10x",
    "flash_spike": "flash news spike + slippage",
    "whipsaw": "fakeout / whipsaw chop",
    "combined_worst": "combined realistic worst-case day",
}

# p = baseline win prob per trade. rr = TP/SL. sl = stop distance fraction of price.
# risk = equity fraction lost at initial SL (None = size by max leverage).
STRATS = {
    "martingale_grid": dict(
        th="Martingale / Recovery Grid", trades=20, p=0.52, rr=1.0, sl=0.0015, risk=0.02,
        martingale=True, max_doublings=10, trend_follow=False),
    "news_straddle": dict(
        th="High-Leverage News Straddle", trades=2, p=0.40, rr=2.0, sl=0.0010, risk=None,
        martingale=False, trend_follow=True, news=True),
    "hyper_scalp_m1": dict(
        th="Hyper-Scalping M1 All-In", trades=60, p=0.55, rr=1.0, sl=0.0006, risk=None,
        martingale=False, trend_follow=True),
    "trend_pyramiding": dict(
        th="Aggressive Trend Pyramiding", trades=6, p=0.36, rr=2.2, sl=0.0025, risk=0.10,
        martingale=False, trend_follow=True, pyramid_units=1),
    "rsi_extreme_fade": dict(
        th="RSI Extreme Fade (High Lev)", trades=10, p=0.60, rr=0.8, sl=0.0020, risk=0.15,
        martingale=False, trend_follow=False),
}
STRAT_ORDER = list(STRATS)


def pnl_usc(lots, price_move, symbol):
    contract = 1.0 if symbol == "XAUUSDc" else 0.01
    return lots * contract * price_move * 100.0


def margin_usc(lots, price, symbol, leverage=LEVERAGE):
    contract = 1.0 if symbol == "XAUUSDc" else 0.01
    return lots * contract * price / leverage * 100.0


def max_lots_by_margin(equity, price, symbol, leverage=LEVERAGE):
    if equity <= 0:
        return 0.0
    per_lot = margin_usc(1.0, price, symbol, leverage)
    return max(0.0, min(equity / per_lot, MAX_LOT))


def round_lot(lots):
    return math.floor(lots / MIN_LOT + 1e-9) * MIN_LOT


def is_stop_out(equity, used_margin=0.0):
    """Stop-out at 0% margin level: equity <= 0 (or equity/margin <= 0%)."""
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


def simulate(strategy, symbol, scenario, n_paths=N_PATHS, days=HORIZON_DAYS, seed=BASE_SEED):
    S = STRATS[strategy]
    sym = SYMBOLS[symbol]
    price, spread0 = sym["price"], sym["spread"]
    flags = scenario_flags(scenario)
    sid = STRAT_ORDER.index(strategy) * 100 + list(SYMBOLS).index(symbol) * 10 + SCENARIOS.index(scenario)
    rng = np.random.default_rng([seed, sid])
    n = n_paths
    T = S["trades"]

    eq = np.full(n, START_USC)
    ruined = np.zeros(n, bool)
    reached = np.zeros(n, bool)
    ruin_day = np.full(n, np.inf)
    reach_day = np.full(n, np.inf)
    streak = np.zeros(n, int)
    usc_per_lot_price = pnl_usc(1.0, 1.0, symbol)          # USC per $1 move per 1.00 lot
    min_margin = margin_usc(MIN_LOT, price, symbol)

    for d in range(1, days + 1):
        sp_mult = rng.uniform(3.0, 10.0, n) if flags["wide"] else np.ones(n)
        spread = spread0 * sp_mult
        whip_idx = np.zeros((n, T), bool)
        if flags["whip"]:
            for i in range(n):
                k = min(int(rng.integers(6, 11)), T)
                whip_idx[i, rng.choice(T, k, replace=False)] = True
        spike_trade = rng.integers(0, T, n) if flags["spike"] else np.full(n, -1)
        lo, hi = SPIKE_RANGE[symbol]
        spike_mag = rng.uniform(lo, hi, n)
        slip_mult = rng.uniform(5.0, 20.0, n)
        p_trend = 0.35 if (flags["spike"] or flags["whip"]) else 0.25
        trend_day = rng.random(n) < p_trend

        for t in range(T):
            live = ~ruined & ~reached
            if not live.any():
                break
            max_lots = np.minimum(np.maximum(eq, 0) / margin_usc(1.0, price, symbol), MAX_LOT)
            sl_dist = S["sl"] * price
            tp_dist = S["rr"] * sl_dist
            if S.get("news"):
                lots = max_lots * 0.5          # both legs, each half of max margin
            elif strategy == "hyper_scalp_m1":
                lots = max_lots                # all-in
            else:
                lots = (eq * S["risk"]) / (sl_dist * usc_per_lot_price)
            if S["martingale"]:
                lots = lots * np.minimum(2.0 ** streak, 2.0 ** S["max_doublings"])
            lots = np.minimum(lots, max_lots)
            lots = np.floor(np.maximum(lots, 0) / MIN_LOT + 1e-9) * MIN_LOT

            stuck = live & (lots < MIN_LOT - 1e-12) & (eq < max(min_margin, 1.0) + 1e-9)
            ruined |= stuck
            ruin_day[stuck] = np.minimum(ruin_day[stuck], d)
            # below min lot but margin ok: trade min lot if affordable by risk? use min lot
            small = live & (lots < MIN_LOT - 1e-12) & ~stuck
            lots = np.where(small, MIN_LOT, lots)
            act = live & ~stuck

            p_win = np.full(n, S["p"])
            if S["trend_follow"]:
                p_win = np.where(trend_day, np.minimum(p_win + 0.08, 0.95), p_win - 0.05)
            else:
                p_win = np.where(trend_day, p_win - 0.18, p_win)
            win = rng.random(n) < p_win
            win = win & ~whip_idx[:, t]

            cost = spread
            gain = lots * (tp_dist - cost) * usc_per_lot_price
            loss = -lots * (sl_dist + cost) * usc_per_lot_price
            units = S.get("pyramid_units", 1)
            if strategy == "trend_pyramiding":
                # pyramid_units=1 means one add-on: winners carry 2 units to TP
                gain = gain * (1 + units)
            if S.get("news"):
                both = rng.random(n) < 0.25
                extra_spread = lots * cost * usc_per_lot_price
                other_sl = lots * (sl_dist + cost) * usc_per_lot_price
                loss = np.where(both, 2 * loss, loss - extra_spread)
                # both legs filled: even a TP on one side still pays the other stop
                gain = np.where(both, gain - other_sl, gain - extra_spread)
            delta = np.where(win, gain, loss)

            if flags["spike"]:
                hit = spike_trade == t
                adverse = (spike_mag * price + slip_mult * spread0)
                if S.get("news"):
                    s_loss = -lots * (adverse + spread) * usc_per_lot_price
                    s_gain = lots * spike_mag * price * 0.5 * usc_per_lot_price
                    delta = np.where(hit, np.where(win, s_gain, s_loss), delta)
                else:
                    against = rng.random(n) < 0.5
                    s_loss = -lots * (np.maximum(adverse, sl_dist) + spread) * usc_per_lot_price
                    if strategy == "trend_pyramiding":
                        # add-on is exposed to the gap: same (1+units) as winners
                        s_loss = s_loss * (1 + units)
                    delta = np.where(hit & against, np.minimum(delta, s_loss), delta)

            delta = np.where(act, delta, 0.0)
            eq = np.maximum(eq + delta, 0.0)

            if S["martingale"]:
                lost = act & (delta < 0)
                won = act & (delta > 0)
                streak = np.where(lost, streak + 1, np.where(won, 0, streak))
                streak = np.where(streak > S["max_doublings"], 0, streak)

            new_ruin = live & ~ruined & (eq <= 0.0)
            ruined |= new_ruin
            ruin_day[new_ruin] = d
            new_reach = ~ruined & ~reached & (eq >= TARGET_USC)
            reached |= new_reach
            reach_day[new_reach] = d

    return {"equity": eq, "ruined": ruined, "reached": reached, "ruin_day": ruin_day, "reach_day": reach_day}


def summarize(res):
    rd = res["ruin_day"]
    fin = rd[np.isfinite(rd)]
    return {
        "ruin_1d_pct": round(100.0 * float(np.mean(rd <= 1)), 2),
        "ruin_5d_pct": round(100.0 * float(np.mean(rd <= 5)), 2),
        "ruin_30d_pct": round(100.0 * float(np.mean(rd <= 30)), 2),
        "reach_50x_before_ruin_pct": round(100.0 * float(np.mean(res["reached"])), 2),
        "median_days_to_ruin": (float(np.median(fin)) if fin.size else None),
        "median_final_equity_usc": round(float(np.median(res["equity"])), 1),
    }


def kelly_stats():
    out = {}
    for p in (0.50, 0.55, 0.60):
        out["p_survive_30d_if_double_or_nothing_daily_p" + str(p)] = round(p ** 30, 6)
    out["days_to_50x_at_100pct_per_day"] = round(math.log(50) / math.log(2), 2)
    out["days_to_50x_at_5pct_per_day"] = round(math.log(50) / math.log(1.05), 1)
    out["multiple_30d_at_50pct_per_day"] = round(1.5 ** 30, 1)
    out["multiple_30d_at_10pct_per_day"] = round(1.1 ** 30, 2)
    out["multiple_30d_at_5pct_per_day"] = round(1.05 ** 30, 2)
    return out


KEYS = ("ruin_1d_pct", "ruin_5d_pct", "ruin_30d_pct", "reach_50x_before_ruin_pct")


def run_all(n_paths=N_PATHS, seed=BASE_SEED):
    t0 = time.time()
    results = {st: {s: {c: summarize(simulate(st, s, c, n_paths, seed=seed)) for c in SCENARIOS}
                    for s in SYMBOLS} for st in STRAT_ORDER}
    agg = {}
    for st in STRAT_ORDER:
        agg[st] = {}
        for scn in SCENARIOS:
            rows = [results[st][s][scn] for s in SYMBOLS]
            agg[st][scn] = {k: round(float(np.mean([r[k] for r in rows])), 2) for k in KEYS}
        hostile = SCENARIOS[1:]
        agg[st]["primary_killer"] = max(hostile, key=lambda s: (agg[st][s]["ruin_1d_pct"], agg[st][s]["ruin_30d_pct"]))
        meds = [results[st][s]["combined_worst"]["median_days_to_ruin"] for s in SYMBOLS
                if results[st][s]["combined_worst"]["median_days_to_ruin"] is not None]
        agg[st]["median_days_to_ruin_combined"] = float(np.mean(meds)) if meds else None
    ranking = sorted(STRAT_ORDER, key=lambda st: (
        -agg[st]["combined_worst"]["ruin_1d_pct"],
        agg[st]["median_days_to_ruin_combined"] if agg[st]["median_days_to_ruin_combined"] is not None else 99,
        -agg[st]["combined_worst"]["ruin_30d_pct"]))
    return {"meta": {"start_usc": START_USC, "target_usc": TARGET_USC, "leverage": LEVERAGE,
                     "n_paths": n_paths, "seed": seed, "horizon_days": HORIZON_DAYS, "symbols": SYMBOLS,
                     "runtime_sec": round(time.time() - t0, 2)},
            "per_symbol": results, "aggregate": agg,
            "ranking_fastest_to_slowest_blowup": ranking, "kelly": kelly_stats()}


def write_reports(rep):
    with open(os.path.join(HERE, "report.json"), "w", encoding="utf-8") as f:
        json.dump(rep, f, ensure_ascii=False, indent=2)
    agg = rep["aggregate"]
    L = ["# Stress-test: 100%/day theories from 2,000 THB (5,800 USC)", "",
         "Monte Carlo " + str(rep["meta"]["n_paths"]) + " paths per strategy/symbol/scenario, seed "
         + str(rep["meta"]["seed"]) + ", 30 days, runtime " + str(rep["meta"]["runtime_sec"])
         + "s. Aggregate = mean of XAUUSDc and BTCUSDc.", "",
         "| # | Theory | ruin 1d % (combined) | ruin 30d % (combined) | ruin 30d % (baseline) | reach 50x % (baseline) | reach 50x % (combined) | primary killer |",
         "|---|---|---|---|---|---|---|---|"]
    for i, st in enumerate(rep["ranking_fastest_to_slowest_blowup"], 1):
        a = agg[st]
        L.append("| " + str(i) + " | " + STRATS[st]["th"] + " | " + str(a["combined_worst"]["ruin_1d_pct"]) + " | "
                 + str(a["combined_worst"]["ruin_30d_pct"]) + " | " + str(a["baseline"]["ruin_30d_pct"]) + " | "
                 + str(a["baseline"]["reach_50x_before_ruin_pct"]) + " | " + str(a["combined_worst"]["reach_50x_before_ruin_pct"])
                 + " | " + SCENARIO_TH[a["primary_killer"]] + " |")
    L += ["", "## Per symbol", ""]
    for st in STRAT_ORDER:
        L += ["### " + STRATS[st]["th"], "| symbol | scenario | ruin1d% | ruin5d% | ruin30d% | 50x% | median days to ruin |",
              "|---|---|---|---|---|---|---|"]
        for sym in SYMBOLS:
            for scn in SCENARIOS:
                r = rep["per_symbol"][st][sym][scn]
                L.append("| " + sym + " | " + scn + " | " + str(r["ruin_1d_pct"]) + " | " + str(r["ruin_5d_pct"]) + " | "
                         + str(r["ruin_30d_pct"]) + " | " + str(r["reach_50x_before_ruin_pct"]) + " | " + str(r["median_days_to_ruin"]) + " |")
        L.append("")
    L += ["## Kelly / compounding", "", "~~~", json.dumps(rep["kelly"], indent=2), "~~~", ""]
    with open(os.path.join(HERE, "REPORT.md"), "w", encoding="utf-8") as f:
        f.write("\n".join(L))


if __name__ == "__main__":
    n = int(sys.argv[1]) if len(sys.argv) > 1 else N_PATHS
    rep = run_all(n)
    write_reports(rep)
    print(open(os.path.join(HERE, "REPORT.md"), encoding="utf-8").read())
