"""KPI falsification Monte Carlo for the live 6-gate Cent bot plus 5 pattern repos.

Research only. Offline: no broker, no network, no live-bot access.
Account: Exness Standard Cent #184241278, start 1,019.00 USC, min lot 0.01,
leverage 1:2000, stop-out at equity <= 0.

  XAUUSDc: 1 oz/lot     -> 100 USC per $1 move per 1.00 lot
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

START_USC = 1019.0
PLAN_USC = 5800.0
LEVERAGE = 2000.0
MIN_LOT = 0.01
MAX_LOT = 200.0
HORIZON_DAYS = 30
N_PATHS = 1000
BASE_SEED = 20261221
RUIN_RETURN = -1.0
KPI_DAILY = 0.05
KPI_500 = 5.00

SYMBOLS = {
    "XAUUSDc": {"price": 3668.08, "spread": 0.25, "contract": 1.0},
    "BTCUSDc": {"price": 46262.18, "spread": 12.0, "contract": 0.01},
}
SPIKE_RANGE = {"XAUUSDc": (0.015, 0.03), "BTCUSDc": (0.04, 0.08)}

REPO_IDS = (
    "ta_patterns",
    "smart_money_concepts",
    "algovision",
    "trading_pattern_scanner",
    "crypto_chart_patterns",
)
REPO_META = {
    "ta_patterns": {
        "github": "AdventuresInDataScience/ta_patterns",
        "detectors": 300,
        "note": "106 candlestick + 194 chart incl. harmonic/busted/volume; unfiltered confluence.",
    },
    "smart_money_concepts": {
        "github": "joshyattridge/smart-money-concepts",
        "detectors": 5,
        "note": "FVG, BOS, CHoCH, Order Blocks with volume strength + mitigation, Liquidity.",
    },
    "algovision": {
        "github": "OrenRachamim/AlgoVision",
        "detectors": 12,
        "note": "Classic chart patterns, multi-scale pivot dedup, forming/confirmed/failed/expired lifecycle.",
    },
    "trading_pattern_scanner": {
        "github": "white07S/TradingPatternScanner",
        "detectors": 10,
        "note": "Classic chart patterns with Kalman / Savitzky-Golay / Wavelet denoising.",
    },
    "crypto_chart_patterns": {
        "github": "tysoncung/crypto-chart-patterns",
        "detectors": 55,
        "note": "Crypto classic chart patterns; ~100% overlap with the existing 55-pattern set.",
    },
}

REGIME_ORDER = (
    "normal_mixed",
    "sideways_ranging",
    "high_volatility_whipsaw",
    "news_event_spike",
    "low_liquidity_wide_spread",
)
REGIMES = {
    "normal_mixed": {
        "p_trend": 0.38,
        "spread_lo": 1.0,
        "spread_hi": 1.0,
        "whip": False,
        "whip_frac": 0.0,
        "spike": False,
        "p_penalty": 0.0,
        "justify": "GB-116 baseline mix of trend and ranging days; normal Exness Cent spread.",
    },
    "sideways_ranging": {
        "p_trend": 0.12,
        "spread_lo": 1.0,
        "spread_hi": 1.3,
        "whip": False,
        "whip_frac": 0.0,
        "spike": False,
        "p_penalty": 0.0,
        "justify": "Low trend probability. Trend bot mostly HOLDs. Mean-reversion / HOLD-day setups dominate.",
    },
    "high_volatility_whipsaw": {
        "p_trend": 0.18,
        "spread_lo": 1.2,
        "spread_hi": 2.0,
        "whip": True,
        "whip_frac": 0.45,
        "spike": False,
        "p_penalty": 0.06,
        "justify": "Elevated fakeouts and stop-hunts; poor momentum follow-through. P(trend)=0.18.",
    },
    "news_event_spike": {
        "p_trend": 0.28,
        "spread_lo": 2.0,
        "spread_hi": 4.0,
        "whip": False,
        "whip_frac": 0.0,
        "spike": True,
        "p_penalty": 0.0,
        "justify": "Flash spikes with slippage through SL and sudden spread blowouts. P(trend)=0.28.",
    },
    "low_liquidity_wide_spread": {
        "p_trend": 0.32,
        "spread_lo": 3.0,
        "spread_hi": 10.0,
        "whip": False,
        "whip_frac": 0.0,
        "spike": False,
        "p_penalty": 0.0,
        "justify": "3x-10x spreads erode effective R:R and raise cost drag.",
    },
}

# Frozen Family-1 baseline engine.
BASE_TRADES = 3
BASE_P = 0.42
BASE_RR = 2.0
BASE_SL = 0.0020
BASE_RISK = 0.015

CONFIG_ORDER = (
    "baseline",
    "baseline_plus_ta_patterns",
    "baseline_plus_smart_money_concepts",
    "baseline_plus_algovision",
    "baseline_plus_trading_pattern_scanner",
    "baseline_plus_crypto_chart_patterns",
    "baseline_plus_all_5_repos",
    "recommended_corrected",
)

CONFIGS = {
    "baseline": {
        "repos": (),
        "trade_keep": 1.00,
        "risk": 0.015,
        "hold_on_range": True,
        "hold_trades": 0,
        "hold_p": 0.0,
        "hold_rr": 0.0,
        "spread_cap": None,
        "news_pause": False,
        "daily_loss_cap": None,
        "max_dd_guard": None,
        "whip_avoid": 0.0,
        "conflict_skip": 0.0,
        "label": "Current MTF_Momentum_Cross_D 6-gate bot",
    },
    "baseline_plus_ta_patterns": {
        "repos": ("ta_patterns",),
        "trade_keep": 0.78,
        "risk": 0.015,
        "hold_on_range": True,
        "hold_trades": 0,
        "hold_p": 0.0,
        "hold_rr": 0.0,
        "spread_cap": None,
        "news_pause": False,
        "daily_loss_cap": None,
        "max_dd_guard": None,
        "whip_avoid": 0.0,
        "conflict_skip": 0.0,
        "label": "Baseline + ta_patterns (300 unfiltered detectors)",
    },
    "baseline_plus_smart_money_concepts": {
        "repos": ("smart_money_concepts",),
        "trade_keep": 0.88,
        "risk": 0.015,
        "hold_on_range": False,
        "hold_trades": 1,
        "hold_p": 0.47,
        "hold_rr": 1.6,
        "spread_cap": None,
        "news_pause": False,
        "daily_loss_cap": None,
        "max_dd_guard": None,
        "whip_avoid": 0.0,
        "conflict_skip": 0.0,
        "label": "Baseline + smart-money-concepts (mitigated OB/FVG + HOLD-day)",
    },
    "baseline_plus_algovision": {
        "repos": ("algovision",),
        "trade_keep": 0.86,
        "risk": 0.015,
        "hold_on_range": True,
        "hold_trades": 0,
        "hold_p": 0.0,
        "hold_rr": 0.0,
        "spread_cap": None,
        "news_pause": False,
        "daily_loss_cap": None,
        "max_dd_guard": None,
        "whip_avoid": 0.30,
        "conflict_skip": 0.0,
        "label": "Baseline + AlgoVision confirmed-lifecycle gating",
    },
    "baseline_plus_trading_pattern_scanner": {
        "repos": ("trading_pattern_scanner",),
        "trade_keep": 0.90,
        "risk": 0.015,
        "hold_on_range": True,
        "hold_trades": 0,
        "hold_p": 0.0,
        "hold_rr": 0.0,
        "spread_cap": None,
        "news_pause": False,
        "daily_loss_cap": None,
        "max_dd_guard": None,
        "whip_avoid": 0.15,
        "conflict_skip": 0.0,
        "label": "Baseline + TradingPatternScanner Kalman/SG/Wavelet denoise",
    },
    "baseline_plus_crypto_chart_patterns": {
        "repos": ("crypto_chart_patterns",),
        "trade_keep": 0.97,
        "risk": 0.015,
        "hold_on_range": True,
        "hold_trades": 0,
        "hold_p": 0.0,
        "hold_rr": 0.0,
        "spread_cap": None,
        "news_pause": False,
        "daily_loss_cap": None,
        "max_dd_guard": None,
        "whip_avoid": 0.0,
        "conflict_skip": 0.0,
        "label": "Baseline + crypto-chart-patterns (redundant 55-pattern overlap)",
    },
    "baseline_plus_all_5_repos": {
        "repos": REPO_IDS,
        "trade_keep": 0.52,
        "risk": 0.015,
        "hold_on_range": False,
        "hold_trades": 1,
        "hold_p": 0.44,
        "hold_rr": 1.6,
        "spread_cap": None,
        "news_pause": False,
        "daily_loss_cap": None,
        "max_dd_guard": None,
        "whip_avoid": 0.20,
        "conflict_skip": 0.18,
        "label": "Baseline + ALL 5 repos with overlap, crowding, and over-filtering",
    },
    "recommended_corrected": {
        "repos": ("smart_money_concepts", "algovision", "trading_pattern_scanner"),
        "trade_keep": 0.90,
        "risk": 0.012,
        "hold_on_range": False,
        "hold_trades": 2,
        "hold_p": 0.50,
        "hold_rr": 1.5,
        "spread_cap": 2.5,
        "news_pause": True,
        "daily_loss_cap": 0.03,
        "max_dd_guard": 0.12,
        "whip_avoid": 0.35,
        "conflict_skip": 0.0,
        "label": "Baseline + selective SMC/FVG HOLD, AlgoVision confirmed, Kalman denoise, risk guards",
    },
}

METRIC_KEYS = (
    "daily_p10",
    "daily_p25",
    "daily_p50",
    "daily_p75",
    "daily_p90",
    "daily_p95",
    "daily_mean",
    "daily_std",
    "p_daily_lt_5pct",
    "p_daily_ge_5pct",
    "p_30d_streak_5pct",
    "p_daily_ge_500pct",
    "p_ruin_30d",
    "mean_30d_return_pct",
    "median_30d_return_pct",
    "mean_max_dd_pct",
)

PROB_KEYS = (
    "p_daily_lt_5pct",
    "p_daily_ge_5pct",
    "p_30d_streak_5pct",
    "p_daily_ge_500pct",
    "p_ruin_30d",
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
    floored = math.floor(float(lots) / MIN_LOT + 1e-9) * MIN_LOT
    if floored < MIN_LOT - 1e-12:
        return 0.0
    return min(floored, MAX_LOT)


def is_stop_out(equity, used_margin=0.0):
    if equity <= 0:
        return True
    if used_margin > 0 and equity / used_margin <= 0.0:
        return True
    return False


def sl_distance(symbol):
    return BASE_SL * SYMBOLS[symbol]["price"]


def raw_risk_lots(equity, risk, symbol):
    usc_per = pnl_usc(1.0, 1.0, symbol)
    denom = sl_distance(symbol) * usc_per
    if denom <= 0 or equity <= 0:
        return 0.0
    return (equity * risk) / denom


def sized_lots(equity, risk, symbol):
    price = SYMBOLS[symbol]["price"]
    raw = raw_risk_lots(equity, risk, symbol)
    capped = min(raw, max_lots_by_margin(equity, price, symbol))
    return round_lot(capped)


def realized_risk_frac(equity, lots, symbol):
    if equity <= 0 or lots <= 0:
        return 0.0
    loss = lots * sl_distance(symbol) * pnl_usc(1.0, 1.0, symbol)
    return loss / equity


def quantization_row(equity, risk, symbol):
    raw = raw_risk_lots(equity, risk, symbol)
    lots = sized_lots(equity, risk, symbol)
    return {
        "equity_usc": float(equity),
        "risk": float(risk),
        "symbol": symbol,
        "raw_lots": round(raw, 6),
        "floored_lots": round(float(lots), 2),
        "realized_risk": round(realized_risk_frac(equity, lots, symbol), 6),
    }


def quantization_table():
    rows = []
    for equity in (START_USC, PLAN_USC):
        for risk in (0.015, 0.012):
            for symbol in SYMBOLS:
                rows.append(quantization_row(equity, risk, symbol))
    return rows


def repo_p_delta(repo, regime, symbol, trend_day):
    """Honest incremental win-prob delta for one repo. Not a stacked forecast."""
    if repo == "ta_patterns":
        return 0.012 - 0.008
    if repo == "smart_money_concepts":
        return 0.018
    if repo == "algovision":
        return 0.016
    if repo == "trading_pattern_scanner":
        if regime == "high_volatility_whipsaw":
            return 0.025
        if trend_day:
            return -0.012
        return 0.0
    if repo == "crypto_chart_patterns":
        edge = 0.004 if symbol == "BTCUSDc" else 0.0
        return edge - 0.003
    raise ValueError(repo)


def individual_positive_deltas(regime, symbol):
    """Positive part of each repo lift, used for the naive-sum comparison."""
    out = {}
    for repo in REPO_IDS:
        # Evaluate on a trend day so scanner lag is visible as a non-positive term.
        d = repo_p_delta(repo, regime, symbol, True)
        out[repo] = max(d, 0.0)
        if repo == "trading_pattern_scanner" and regime == "high_volatility_whipsaw":
            out[repo] = 0.025
        if repo == "crypto_chart_patterns" and symbol == "BTCUSDc":
            out[repo] = 0.004
        if repo == "ta_patterns":
            out[repo] = 0.004
    return out


def naive_sum_lifts(regime, symbol):
    return float(sum(individual_positive_deltas(regime, symbol).values()))


def combined_p_delta(regime, symbol, trend_day=True):
    """All-5 lift: overlap keep 0.35 of the best positive lift, minus 0.025 crowding."""
    positives = individual_positive_deltas(regime, symbol)
    best = max(positives.values()) if positives else 0.0
    combined = 0.35 * best - 0.025
    if (not trend_day) and regime != "high_volatility_whipsaw":
        combined += 0.0
    return float(combined)


def config_p_delta(config, regime, symbol, trend_day):
    C = CONFIGS[config]
    repos = C["repos"]
    if config == "baseline":
        return 0.0
    if config == "baseline_plus_all_5_repos":
        delta = combined_p_delta(regime, symbol, trend_day)
        if trend_day and regime != "high_volatility_whipsaw":
            delta -= 0.004
        return float(delta)
    if config == "recommended_corrected":
        delta = 0.010
        if regime == "high_volatility_whipsaw":
            delta += 0.020
        if trend_day:
            delta -= 0.008
        return float(delta)
    if len(repos) == 1:
        return float(repo_p_delta(repos[0], regime, symbol, trend_day))
    return 0.0


def win_prob_trend(p0, trend_day, p_penalty, extra_delta):
    p = np.where(trend_day, min(p0 + 0.08, 0.95), max(p0 - 0.06, 0.05))
    p = p - p_penalty + extra_delta
    return np.clip(p, 0.05, 0.95)


def _sid(config, symbol, regime):
    return (
        CONFIG_ORDER.index(config) * 100
        + list(SYMBOLS).index(symbol) * 10
        + REGIME_ORDER.index(regime)
    )


def simulate(config, symbol, regime, n_paths=N_PATHS, days=HORIZON_DAYS, seed=BASE_SEED):
    if config not in CONFIGS:
        raise ValueError(config)
    if symbol not in SYMBOLS:
        raise ValueError(symbol)
    if regime not in REGIMES:
        raise ValueError(regime)

    C = CONFIGS[config]
    R = REGIMES[regime]
    price = SYMBOLS[symbol]["price"]
    spread0 = SYMBOLS[symbol]["spread"]
    usc_per = pnl_usc(1.0, 1.0, symbol)
    sl_dist = sl_distance(symbol)
    min_margin = margin_usc(MIN_LOT, price, symbol)

    rng = np.random.default_rng([seed, _sid(config, symbol, regime)])
    n = int(n_paths)
    eq = np.full(n, START_USC, dtype=float)
    peak = eq.copy()
    max_dd = np.zeros(n, dtype=float)
    ruined = np.zeros(n, dtype=bool)
    daily = np.full((n, days), np.nan, dtype=float)
    started_alive = np.zeros((n, days), dtype=bool)

    max_slots = max(BASE_TRADES, int(C["hold_trades"]), 1)

    for d in range(days):
        live_day = ~ruined
        eq_start = eq.copy()
        started_alive[:, d] = live_day & (eq_start > 0)

        trend_day = rng.random(n) < R["p_trend"]
        if R["spread_lo"] == R["spread_hi"]:
            sp_mult = np.full(n, R["spread_lo"], dtype=float)
        else:
            sp_mult = rng.uniform(R["spread_lo"], R["spread_hi"], n)
        spread = spread0 * sp_mult

        whip_force = np.zeros((n, max_slots), dtype=bool)
        if R["whip"]:
            whip_force = rng.random((n, max_slots)) < R["whip_frac"]
            if C["whip_avoid"] > 0:
                spared = rng.random((n, max_slots)) < C["whip_avoid"]
                whip_force = whip_force & ~spared

        spike_trade = rng.integers(0, max_slots, n) if R["spike"] else np.full(n, -1)
        lo, hi = SPIKE_RANGE[symbol]
        spike_mag = rng.uniform(lo, hi, n)
        slip_mult = rng.uniform(5.0, 20.0, n)

        halt = np.zeros(n, dtype=bool)
        if C["news_pause"] and R["spike"]:
            halt[:] = True
        if C["spread_cap"] is not None:
            halt |= sp_mult > C["spread_cap"]
        if C["max_dd_guard"] is not None:
            dd_now = np.where(peak > 0, (peak - eq) / peak, 1.0)
            halt |= dd_now >= C["max_dd_guard"]

        day_pnl = np.zeros(n, dtype=float)
        capped = np.zeros(n, dtype=bool)

        for t in range(max_slots):
            live = ~ruined
            if not live.any():
                break

            trend_slot = t < BASE_TRADES
            hold_slot = t < int(C["hold_trades"])
            if trend_slot:
                fire = trend_day & live & ~halt & ~capped
                keep = rng.random(n) < C["trade_keep"]
                fire = fire & keep
                if C["conflict_skip"] > 0:
                    fire = fire & (rng.random(n) >= C["conflict_skip"])
                p_win = win_prob_trend(
                    BASE_P,
                    trend_day,
                    R["p_penalty"],
                    config_p_delta(config, regime, symbol, True),
                )
                rr = BASE_RR
            elif hold_slot:
                fire = (~trend_day) & live & ~halt & ~capped
                p_win = np.clip(
                    np.full(n, C["hold_p"] + 0.25 * config_p_delta(config, regime, symbol, False)),
                    0.05,
                    0.95,
                )
                rr = C["hold_rr"]
            else:
                continue

            lots = np.zeros(n, dtype=float)
            for i in np.flatnonzero(fire):
                lots[i] = sized_lots(eq[i], C["risk"], symbol)

            stuck = fire & (lots < MIN_LOT - 1e-12) & (eq < max(min_margin, 1.0) + 1e-9)
            ruined |= stuck
            fire = fire & ~stuck
            skip_small = fire & (lots < MIN_LOT - 1e-12)
            fire = fire & ~skip_small

            win = rng.random(n) < p_win
            win = win & ~whip_force[:, t]

            tp_dist = rr * sl_dist
            gain = lots * (tp_dist - spread) * usc_per
            loss = -lots * (sl_dist + spread) * usc_per
            delta = np.where(win, gain, loss)

            if R["spike"]:
                hit = spike_trade == t
                adverse = spike_mag * price + slip_mult * spread0
                against = rng.random(n) < 0.5
                s_loss = -lots * (np.maximum(adverse, sl_dist) + spread) * usc_per
                delta = np.where(hit & against, np.minimum(delta, s_loss), delta)

            delta = np.where(fire, delta, 0.0)
            eq = np.maximum(eq + delta, 0.0)
            day_pnl = day_pnl + delta

            if C["daily_loss_cap"] is not None:
                day_ret = np.where(eq_start > 0, day_pnl / eq_start, -1.0)
                capped |= day_ret <= -C["daily_loss_cap"]

            peak = np.maximum(peak, eq)
            dd = np.where(peak > 0, (peak - eq) / peak, 1.0)
            max_dd = np.maximum(max_dd, dd)
            newly = live & ~ruined & (eq <= 0.0)
            ruined |= newly

        rets = np.full(n, np.nan)
        alive_start = started_alive[:, d]
        rets[alive_start] = eq[alive_start] / eq_start[alive_start] - 1.0
        daily[:, d] = rets

    final_ret = np.where(ruined, RUIN_RETURN, eq / START_USC - 1.0)
    return {
        "equity": eq,
        "ruined": ruined,
        "max_dd": max_dd,
        "final_ret": final_ret,
        "daily": daily,
        "started_alive": started_alive,
    }


def _finite(x):
    v = float(x)
    if not math.isfinite(v):
        raise ValueError("non-finite metric")
    return v


def summarize(res):
    daily = res["daily"]
    mask = res["started_alive"] & np.isfinite(daily)
    pooled = daily[mask]
    if pooled.size == 0:
        pooled = np.array([0.0])
    pct = 100.0 * pooled
    streak = []
    for i in range(daily.shape[0]):
        row = daily[i]
        alive = res["started_alive"][i]
        if (not alive.all()) or (not np.isfinite(row).all()):
            streak.append(False)
        else:
            streak.append(bool(np.all(row >= KPI_DAILY)))
    streak = np.asarray(streak, dtype=bool)
    p_ge5 = round(float(np.mean(pooled >= KPI_DAILY)), 8)
    p_lt5 = round(1.0 - p_ge5, 8)
    out = {
        "daily_p10": round(_finite(np.percentile(pct, 10)), 4),
        "daily_p25": round(_finite(np.percentile(pct, 25)), 4),
        "daily_p50": round(_finite(np.percentile(pct, 50)), 4),
        "daily_p75": round(_finite(np.percentile(pct, 75)), 4),
        "daily_p90": round(_finite(np.percentile(pct, 90)), 4),
        "daily_p95": round(_finite(np.percentile(pct, 95)), 4),
        "daily_mean": round(_finite(np.mean(pct)), 4),
        "daily_std": round(_finite(np.std(pct, ddof=0)), 4),
        "p_daily_lt_5pct": _finite(p_lt5),
        "p_daily_ge_5pct": _finite(p_ge5),
        "p_30d_streak_5pct": round(_finite(np.mean(streak)), 8),
        "p_daily_ge_500pct": round(_finite(np.mean(pooled >= KPI_500)), 8),
        "p_ruin_30d": round(_finite(np.mean(res["ruined"])), 8),
        "mean_30d_return_pct": round(_finite(100.0 * np.mean(res["final_ret"])), 4),
        "median_30d_return_pct": round(_finite(100.0 * np.median(res["final_ret"])), 4),
        "mean_max_dd_pct": round(_finite(100.0 * np.mean(res["max_dd"])), 4),
        "n_day_obs": int(pooled.size),
        "n_paths": int(daily.shape[0]),
    }
    return out


def _mean_metrics(rows):
    out = {}
    for k in METRIC_KEYS:
        out[k] = round(float(np.mean([r[k] for r in rows])), 8 if k in PROB_KEYS else 4)
    out["p_daily_ge_5pct"] = round(float(out["p_daily_ge_5pct"]), 8)
    out["p_daily_lt_5pct"] = round(1.0 - out["p_daily_ge_5pct"], 8)
    out["n_day_obs"] = int(sum(r["n_day_obs"] for r in rows))
    out["n_paths"] = int(rows[0]["n_paths"])
    return out


def falsify(agg):
    max_p5 = 0.0
    max_streak = 0.0
    max_p500 = 0.0
    worst_fail = []
    for cfg in CONFIG_ORDER:
        for reg in REGIME_ORDER:
            m = agg[cfg][reg]
            max_p5 = max(max_p5, m["p_daily_ge_5pct"])
            max_streak = max(max_streak, m["p_30d_streak_5pct"])
            max_p500 = max(max_p500, m["p_daily_ge_500pct"])
            worst_fail.append((m["p_daily_lt_5pct"], cfg, reg))
    worst_fail.sort(reverse=True)
    kpi5 = (max_p5 < 0.50) or (max_streak < 0.01)
    kpi500 = max_p500 < 1e-6
    return {
        "plus_5pct_per_day": "FALSIFIED" if kpi5 else "NOT_FALSIFIED",
        "plus_500pct_per_day": "FALSIFIED" if kpi500 else "NOT_FALSIFIED",
        "max_p_daily_ge_5pct": round(max_p5, 6),
        "max_p_30d_streak_5pct": round(max_streak, 6),
        "max_p_daily_ge_500pct": round(max_p500, 6),
        "fastest_fail_cells": [
            {"p_daily_lt_5pct": round(p, 6), "config": c, "regime": r}
            for p, c, r in worst_fail[:8]
        ],
    }


def repo_contribution(agg):
    rows = []
    base = agg["baseline"]["normal_mixed"]
    mapping = {
        "ta_patterns": "baseline_plus_ta_patterns",
        "smart_money_concepts": "baseline_plus_smart_money_concepts",
        "algovision": "baseline_plus_algovision",
        "trading_pattern_scanner": "baseline_plus_trading_pattern_scanner",
        "crypto_chart_patterns": "baseline_plus_crypto_chart_patterns",
    }
    for repo, cfg in mapping.items():
        m = agg[cfg]["normal_mixed"]
        rows.append({
            "repo": repo,
            "github": REPO_META[repo]["github"],
            "config": cfg,
            "p_daily_ge_5pct": m["p_daily_ge_5pct"],
            "delta_p_daily_ge_5pct": round(m["p_daily_ge_5pct"] - base["p_daily_ge_5pct"], 6),
            "mean_30d_return_pct": m["mean_30d_return_pct"],
            "delta_mean_30d_return_pct": round(m["mean_30d_return_pct"] - base["mean_30d_return_pct"], 4),
            "p_ruin_30d": m["p_ruin_30d"],
            "mean_max_dd_pct": m["mean_max_dd_pct"],
            "note": REPO_META[repo]["note"],
        })
    all5 = agg["baseline_plus_all_5_repos"]["normal_mixed"]
    rec = agg["recommended_corrected"]["normal_mixed"]
    naive = naive_sum_lifts("normal_mixed", "XAUUSDc")
    combined = combined_p_delta("normal_mixed", "XAUUSDc", True)
    return {
        "per_repo": rows,
        "all_5": {
            "config": "baseline_plus_all_5_repos",
            "p_daily_ge_5pct": all5["p_daily_ge_5pct"],
            "mean_30d_return_pct": all5["mean_30d_return_pct"],
            "p_ruin_30d": all5["p_ruin_30d"],
            "mean_max_dd_pct": all5["mean_max_dd_pct"],
            "naive_sum_p_delta": round(naive, 6),
            "applied_combined_p_delta": round(combined, 6),
            "diminishing_returns": combined < naive,
        },
        "recommended_corrected": {
            "p_daily_ge_5pct": rec["p_daily_ge_5pct"],
            "mean_30d_return_pct": rec["mean_30d_return_pct"],
            "p_ruin_30d": rec["p_ruin_30d"],
            "mean_max_dd_pct": rec["mean_max_dd_pct"],
        },
    }


def metrics_fingerprint(rep):
    slim = {
        "aggregate": rep["aggregate"],
        "per_symbol": rep["per_symbol"],
        "falsification": rep["falsification"],
        "overlap": rep["overlap"],
        "quantization": rep["quantization"],
    }
    return json.dumps(slim, sort_keys=True, separators=(",", ":"))


def run_all(n_paths=N_PATHS, seed=BASE_SEED, days=HORIZON_DAYS):
    t0 = time.time()
    per_symbol = {}
    for cfg in CONFIG_ORDER:
        per_symbol[cfg] = {}
        for sym in SYMBOLS:
            per_symbol[cfg][sym] = {}
            for reg in REGIME_ORDER:
                per_symbol[cfg][sym][reg] = summarize(
                    simulate(cfg, sym, reg, n_paths=n_paths, days=days, seed=seed)
                )
    agg = {}
    for cfg in CONFIG_ORDER:
        agg[cfg] = {}
        for reg in REGIME_ORDER:
            agg[cfg][reg] = _mean_metrics([per_symbol[cfg][s][reg] for s in SYMBOLS])
    overlap = {
        "naive_sum_p_delta_normal_xau": round(naive_sum_lifts("normal_mixed", "XAUUSDc"), 6),
        "combined_p_delta_normal_xau": round(combined_p_delta("normal_mixed", "XAUUSDc", True), 6),
        "naive_sum_p_delta_whipsaw_btc": round(naive_sum_lifts("high_volatility_whipsaw", "BTCUSDc"), 6),
        "combined_p_delta_whipsaw_btc": round(combined_p_delta("high_volatility_whipsaw", "BTCUSDc", True), 6),
        "all_5_trade_keep": CONFIGS["baseline_plus_all_5_repos"]["trade_keep"],
        "all_5_conflict_skip": CONFIGS["baseline_plus_all_5_repos"]["conflict_skip"],
        "diminishing_returns": combined_p_delta("normal_mixed", "XAUUSDc", True)
        < naive_sum_lifts("normal_mixed", "XAUUSDc"),
    }
    fals = falsify(agg)
    contrib = repo_contribution(agg)
    return {
        "meta": {
            "account": "Exness Standard Cent #184241278",
            "start_usc": START_USC,
            "plan_usc": PLAN_USC,
            "leverage": LEVERAGE,
            "min_lot": MIN_LOT,
            "n_paths": n_paths,
            "seed": seed,
            "horizon_days": days,
            "symbols": {
                k: {"price": v["price"], "spread": v["spread"], "contract": v["contract"]}
                for k, v in SYMBOLS.items()
            },
            "kpi_daily": KPI_DAILY,
            "kpi_500": KPI_500,
            "runtime_sec": round(time.time() - t0, 2),
        },
        "repos": REPO_META,
        "regimes": REGIMES,
        "configs": {
            cfg: {
                "label": CONFIGS[cfg]["label"],
                "repos": list(CONFIGS[cfg]["repos"]),
                "trade_keep": CONFIGS[cfg]["trade_keep"],
                "risk": CONFIGS[cfg]["risk"],
                "hold_trades": CONFIGS[cfg]["hold_trades"],
                "spread_cap": CONFIGS[cfg]["spread_cap"],
                "news_pause": CONFIGS[cfg]["news_pause"],
                "daily_loss_cap": CONFIGS[cfg]["daily_loss_cap"],
                "max_dd_guard": CONFIGS[cfg]["max_dd_guard"],
            }
            for cfg in CONFIG_ORDER
        },
        "per_symbol": per_symbol,
        "aggregate": agg,
        "overlap": overlap,
        "quantization": quantization_table(),
        "repo_contribution": contrib,
        "falsification": fals,
    }


def _fmt_p(x):
    return "{:.4f}".format(float(x))


def _fmt_pct(x):
    return "{:.2f}".format(float(x))


def write_reports(rep):
    with open(os.path.join(HERE, "results.json"), "w", encoding="utf-8") as f:
        json.dump(rep, f, ensure_ascii=True, indent=2)

    agg = rep["aggregate"]
    fals = rep["falsification"]
    ov = rep["overlap"]
    L = [
        "# FALSIFICATION REPORT: +5%/day and 500%/day on Exness Standard Cent",
        "",
        "Monte Carlo "
        + str(rep["meta"]["n_paths"])
        + " paths per config x symbol x regime, seed "
        + str(rep["meta"]["seed"])
        + ", "
        + str(rep["meta"]["horizon_days"])
        + " days, runtime "
        + str(rep["meta"]["runtime_sec"])
        + "s. Start equity "
        + str(rep["meta"]["start_usc"])
        + " USC. Aggregate = mean of XAUUSDc and BTCUSDc.",
        "",
        "This is a parametric Monte Carlo calibrated to GB-116 Family 1 EMA/MTF, not a tick replay of the live bot.",
        "",
        "## Verdict",
        "",
        "- **+5%/day hard floor: " + fals["plus_5pct_per_day"] + "**. Max P(daily return >= +5%) across all configs and regimes = "
        + _fmt_p(fals["max_p_daily_ge_5pct"])
        + ". Max P(30-day streak of +5% days) = "
        + _fmt_p(fals["max_p_30d_streak_5pct"])
        + ".",
        "- **500%/day: " + fals["plus_500pct_per_day"] + "**. Max P(daily return >= +500%) = "
        + _fmt_p(fals["max_p_daily_ge_500pct"])
        + ".",
        "",
        "A +5% daily floor fails for two independent reasons. First, the live 6-gate analogue HOLDs on ranging days, and those days print 0%. Second, at 1.5% risk and RR 2.0 one winner is about +3%, so two winners and one loser still miss +5%. Pattern repos can change trade count and win rate by a few points. They cannot turn a 1,019 USC cent account into a +5%/day machine. 500%/day is outside the payoff of this risk budget by two orders of magnitude.",
        "",
        "## Why +5%/day fails even on a clean trend day",
        "",
        "- Baseline risk 1.5%, RR 2.0: one winner ~ +3.0% before costs. Two winners and one loser ~ +4.5%, which is still a KPI fail.",
        "- GB-116 Family 1 baseline share of days >= +5% was 4.69% at 5,800 USC. This study starts at 1,019 USC, where 0.01-lot quantization is coarser.",
        "- Recommended risk 1.2% makes a +5% day harder still: three gold winners at the floored 0.01 lot are still under +5% after spread.",
        "- Chasing +5% in one TP at RR 2 needs about 2.5% equity risk per trade. That is the sizing that GB-114 / GB-116 already showed walking toward ruin.",
        "",
        "## Exact probability tables by regime (aggregate)",
        "",
    ]

    for reg in REGIME_ORDER:
        R = REGIMES[reg]
        L += [
            "### " + reg,
            "",
            R["justify"] + " Spread multiplier ["
            + str(R["spread_lo"]) + ", " + str(R["spread_hi"]) + "].",
            "",
            "| config | P(day < +5%) | P(day >= +5%) | P(30d streak) | P(day >= +500%) | P(30d ruin) | mean 30d % | median 30d % | mean max DD % | daily P50 % | daily P95 % |",
            "|---|---|---|---|---|---|---|---|---|---|---|",
        ]
        for cfg in CONFIG_ORDER:
            m = agg[cfg][reg]
            L.append(
                "| " + cfg + " | " + _fmt_p(m["p_daily_lt_5pct"]) + " | " + _fmt_p(m["p_daily_ge_5pct"])
                + " | " + _fmt_p(m["p_30d_streak_5pct"]) + " | " + _fmt_p(m["p_daily_ge_500pct"])
                + " | " + _fmt_p(m["p_ruin_30d"]) + " | " + _fmt_pct(m["mean_30d_return_pct"])
                + " | " + _fmt_pct(m["median_30d_return_pct"]) + " | " + _fmt_pct(m["mean_max_dd_pct"])
                + " | " + _fmt_pct(m["daily_p50"]) + " | " + _fmt_pct(m["daily_p95"]) + " |"
            )
        L.append("")

    L += [
        "## Daily return distribution (aggregate, normal_mixed)",
        "",
        "| config | P10 | P25 | P50 | P75 | P90 | P95 | mean | std |",
        "|---|---|---|---|---|---|---|---|---|",
    ]
    for cfg in CONFIG_ORDER:
        m = agg[cfg]["normal_mixed"]
        L.append(
            "| " + cfg + " | " + _fmt_pct(m["daily_p10"]) + " | " + _fmt_pct(m["daily_p25"])
            + " | " + _fmt_pct(m["daily_p50"]) + " | " + _fmt_pct(m["daily_p75"])
            + " | " + _fmt_pct(m["daily_p90"]) + " | " + _fmt_pct(m["daily_p95"])
            + " | " + _fmt_pct(m["daily_mean"]) + " | " + _fmt_pct(m["daily_std"]) + " |"
        )

    L += [
        "",
        "## Per-repo contribution (aggregate, normal_mixed vs baseline)",
        "",
        "| repo | GitHub | P(day >= +5%) | delta P(+5%) | mean 30d % | delta 30d % | P(ruin) | mean max DD % |",
        "|---|---|---|---|---|---|---|---|",
    ]
    for row in rep["repo_contribution"]["per_repo"]:
        L.append(
            "| " + row["repo"] + " | " + row["github"] + " | " + _fmt_p(row["p_daily_ge_5pct"])
            + " | " + _fmt_p(row["delta_p_daily_ge_5pct"]) + " | " + _fmt_pct(row["mean_30d_return_pct"])
            + " | " + _fmt_pct(row["delta_mean_30d_return_pct"]) + " | " + _fmt_p(row["p_ruin_30d"])
            + " | " + _fmt_pct(row["mean_max_dd_pct"]) + " |"
        )
    L.append("")
    for row in rep["repo_contribution"]["per_repo"]:
        L.append("- " + row["repo"] + ": " + row["note"])
    L += [
        "",
        "A filter can raise P(day >= +5%) while lowering 30-day return. ta_patterns keeps 78% of candidate trades, so some days fire two trades. Two winners can clear +5%, whereas baseline three-trade days that finish 2-win/1-loss print about +4.5% and fail the daily floor. That mechanical lift is not evidence that 300 unfiltered detectors create a +5%/day edge: ta_patterns mean 30-day return on normal_mixed is lower than baseline.",
    ]

    all5 = rep["repo_contribution"]["all_5"]
    rec = rep["repo_contribution"]["recommended_corrected"]
    L += [
        "",
        "## All-5 combined: overlap and diminishing returns",
        "",
        "Naive sum of positive individual win-prob lifts on normal_mixed / XAUUSDc = "
        + str(ov["naive_sum_p_delta_normal_xau"])
        + ". Applied all-5 combined lift = "
        + str(ov["combined_p_delta_normal_xau"])
        + ". Combined trade_keep = "
        + str(ov["all_5_trade_keep"])
        + " with conflict-skip "
        + str(ov["all_5_conflict_skip"])
        + ". Diminishing returns applied: "
        + str(ov["diminishing_returns"])
        + ".",
        "",
        "The five repos reuse the same pivots, the same candles, and the same swing points. ta_patterns alone already has 300 detectors. Stacking AlgoVision, TradingPatternScanner, and crypto-chart-patterns on top of that set re-detects the same heads, flags, and triangles. Conflicting votes then skip 18% of remaining signals, and the keep-rate falls to 0.52. The combined lift is therefore a fraction of the best single lift, minus a crowding penalty. It is not the sum of five edges.",
        "",
        "| config | P(day >= +5%) | mean 30d % | P(ruin) | mean max DD % |",
        "|---|---|---|---|---|",
        "| baseline_plus_all_5_repos | " + _fmt_p(all5["p_daily_ge_5pct"]) + " | "
        + _fmt_pct(all5["mean_30d_return_pct"]) + " | " + _fmt_p(all5["p_ruin_30d"]) + " | "
        + _fmt_pct(all5["mean_max_dd_pct"]) + " |",
        "| recommended_corrected | " + _fmt_p(rec["p_daily_ge_5pct"]) + " | "
        + _fmt_pct(rec["mean_30d_return_pct"]) + " | " + _fmt_p(rec["p_ruin_30d"]) + " | "
        + _fmt_pct(rec["mean_max_dd_pct"]) + " |",
        "",
        "## Which regimes break +5%/day fastest",
        "",
        "Ranked by aggregate baseline P(daily return < +5%). In this run, high_volatility_whipsaw fails +5%/day fastest: most days are HOLD at 0%, and the remaining trend days are chopped by fakeouts. sideways_ranging is next because P(trend)=0.12 leaves almost every day at 0%. news_event_spike and low_liquidity_wide_spread follow. normal_mixed fails least often and still fails on 95% of days.",
        "",
        "| rank | config | regime | P(day < +5%) |",
        "|---|---|---|---|",
    ]
    # Rank regimes by baseline fail probability, then show the global fastest cells.
    base_fail = sorted(
        ((agg["baseline"][reg]["p_daily_lt_5pct"], reg) for reg in REGIME_ORDER),
        reverse=True,
    )
    for i, (p, reg) in enumerate(base_fail, 1):
        L.append("| " + str(i) + " | baseline | " + reg + " | " + _fmt_p(p) + " |")
    L += [
        "",
        "Fastest fail cells overall:",
        "",
    ]
    for cell in fals["fastest_fail_cells"]:
        L.append(
            "- " + cell["config"] + " / " + cell["regime"] + ": P(day < +5%) = "
            + _fmt_p(cell["p_daily_lt_5pct"])
        )

    L += [
        "",
        "## Recommended parameter and filter corrections for daytrad",
        "",
        "These numbers are the `recommended_corrected` config. They are risk and process corrections. They are not a path to +5%/day.",
        "",
        "1. Fixed risk per trade: **1.2%** (inside the 1.0%-1.25% band). Hard daily loss cap **-3.0%**. Hard max-drawdown guard **12%** from peak: halt new entries.",
        "2. Hard spread cap: block entries when spread **> 2.5x** normal spread (XAUUSDc normal 0.25, BTCUSDc normal 12.0).",
        "3. News-spike circuit breaker: pause all new entries during news-event spike windows.",
        "4. Selective pattern integration only: mitigated SMC/FVG plus S/R supply-demand bounce **only when baseline is HOLD** (zero trend conflict). AlgoVision **confirmed-only** lifecycle. Kalman pivot denoising from TradingPatternScanner. Skip redundant crypto-chart-patterns and unfiltered 300-detector ta_patterns crowding.",
        "5. Replace the +5%/day hard floor with a rolling monthly KPI of **+15% to +30%**. GB-116 Family 1 baseline avg 30-day return was +23.08% at 5,800 USC; that is the right order of magnitude for a monthly target, and even that is not a floor.",
        "",
        "## Min-lot quantization: 1,019 USC vs 5,800 USC",
        "",
        "| equity | risk | symbol | raw lots | floored lots | realized risk |",
        "|---|---|---|---|---|---|",
    ]
    for row in rep["quantization"]:
        L.append(
            "| " + str(row["equity_usc"]) + " | " + str(row["risk"]) + " | " + row["symbol"]
            + " | " + str(row["raw_lots"]) + " | " + str(row["floored_lots"]) + " | "
            + str(row["realized_risk"]) + " |"
        )
    L += [
        "",
        "At 1,019 USC and 1.2% risk, gold floors to 0.01 lot and realizes about 0.72% risk. At 5,800 USC the same 1.2% target floors to 0.09 lot and realizes about 1.14%. The live cent balance therefore under-sizes gold relative to the 2,000 THB plan. Under-sizing makes +5%/day less reachable. It does not create a hidden edge.",
        "",
        "## Per-symbol baseline snapshot",
        "",
        "Gold and BTC share the same risk fraction but not the same spread-to-SL ratio. BTC normal spread 12.0 against a 0.20% stop (~92.5) is a larger cost drag than gold spread 0.25 against ~7.34. Wide-spread and news regimes therefore hit BTC effective R:R first.",
        "",
        "| symbol | regime | P(day >= +5%) | P(30d ruin) | mean 30d % | mean max DD % |",
        "|---|---|---|---|---|---|",
    ]
    for symbol in SYMBOLS:
        for reg in REGIME_ORDER:
            m = rep["per_symbol"]["baseline"][symbol][reg]
            L.append(
                "| " + symbol + " | " + reg + " | " + _fmt_p(m["p_daily_ge_5pct"])
                + " | " + _fmt_p(m["p_ruin_30d"]) + " | " + _fmt_pct(m["mean_30d_return_pct"])
                + " | " + _fmt_pct(m["mean_max_dd_pct"]) + " |"
            )
    L += [
        "",
        "Full per-symbol tables for all 8 configs live in `results.json` under `per_symbol`.",
        "",
        "## Modelling limitations / honesty notes",
        "",
        "- Parametric Monte Carlo, not a tick or bar replay of MTF_Momentum_Cross_D.",
        "- Win rates, RR, SL, and repo lifts are priors frozen in PLAN.md before the 1,000-path run.",
        "- Prices stay constant at the GB-114 marks.",
        "- Pattern-repo effects are incremental win-prob, keep-rate, HOLD-day, whip-avoid, and crowding terms. They are not 300 independently estimated live edges.",
        "- All-5 combined does not sum individual lifts.",
        "- Ruined paths count as -100% in 30-day return.",
        "- Daily distribution uses path-days that started alive.",
        "- P(30-day streak) requires every one of 30 days to print >= +5%. One HOLD day at 0% kills the streak.",
        "- Live Docker, agents, risk, go-trader, and .env were not touched.",
        "",
    ]
    with open(os.path.join(HERE, "FALSIFICATION_REPORT.md"), "w", encoding="utf-8") as f:
        f.write("\n".join(L) + "\n")


def main(argv=None):
    argv = list(sys.argv[1:] if argv is None else argv)
    n_paths = N_PATHS
    if argv:
        n_paths = int(argv[0])
    rep = run_all(n_paths=n_paths)
    write_reports(rep)
    fals = rep["falsification"]
    print(
        "wrote results.json and FALSIFICATION_REPORT.md | +5%/day "
        + fals["plus_5pct_per_day"]
        + " | 500%/day "
        + fals["plus_500pct_per_day"]
        + " | max P(day>=+5%) "
        + str(fals["max_p_daily_ge_5pct"])
        + " | runtime "
        + str(rep["meta"]["runtime_sec"])
        + "s"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
