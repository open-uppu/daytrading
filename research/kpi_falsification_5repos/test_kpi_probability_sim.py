"""Unit tests for kpi_probability_sim.py. Criteria frozen in PLAN.md before the 1,000-path run."""
from __future__ import annotations

import json
import math
import os

import numpy as np
import pytest

import kpi_probability_sim as sim

HERE = os.path.dirname(os.path.abspath(__file__))


def test_gold_pnl_one_lot_one_dollar():
    assert sim.pnl_usc(1.0, 1.0, "XAUUSDc") == 100.0


def test_btc_pnl_one_lot_one_dollar():
    assert sim.pnl_usc(1.0, 1.0, "BTCUSDc") == 1.0


def test_gold_min_lot_pnl():
    assert sim.pnl_usc(0.01, 1.0, "XAUUSDc") == 1.0


def test_gold_pnl_is_not_lots_times_move():
    assert sim.pnl_usc(1.0, 1.0, "XAUUSDc") != 1.0


def test_margin_uses_leverage_2000():
    price = sim.SYMBOLS["XAUUSDc"]["price"]
    expected = 1.0 * 1.0 * price / 2000.0 * 100.0
    assert sim.margin_usc(1.0, price, "XAUUSDc") == pytest.approx(expected)


def test_round_lot_floors_and_drops_below_min():
    assert sim.round_lot(0.029) == 0.02
    assert sim.round_lot(0.01) == 0.01
    assert sim.round_lot(0.009) == 0.0
    assert sim.round_lot(0.0) == 0.0


def test_stop_out_at_zero_equity():
    assert sim.is_stop_out(0.0) is True
    assert sim.is_stop_out(-1.0) is True
    assert sim.is_stop_out(1.0) is False


def test_start_equity_is_live_cent_balance():
    assert sim.START_USC == 1019.0
    assert sim.PLAN_USC == 5800.0


def test_lots_scale_with_equity_and_shrink_when_sl_widens():
    a = sim.raw_risk_lots(1019.0, 0.015, "XAUUSDc")
    b = sim.raw_risk_lots(2038.0, 0.015, "XAUUSDc")
    assert b == pytest.approx(2.0 * a)
    wide = (1019.0 * 0.015) / ((sim.BASE_SL * 2.0) * sim.SYMBOLS["XAUUSDc"]["price"] * 100.0)
    assert wide < a


def test_lots_never_exceed_margin_capacity():
    lots = sim.sized_lots(1019.0, 0.015, "BTCUSDc")
    cap = sim.max_lots_by_margin(1019.0, sim.SYMBOLS["BTCUSDc"]["price"], "BTCUSDc")
    assert lots <= cap + 1e-12


def test_quantization_gold_1019_and_5800():
    g15 = sim.sized_lots(1019.0, 0.015, "XAUUSDc")
    g12 = sim.sized_lots(1019.0, 0.012, "XAUUSDc")
    g58 = sim.sized_lots(5800.0, 0.015, "XAUUSDc")
    assert g15 == 0.02
    assert g12 == 0.01
    assert g58 == 0.11
    table = sim.quantization_table()
    equities = {row["equity_usc"] for row in table}
    assert equities == {1019.0, 5800.0}


def test_config_and_regime_and_repo_registries():
    assert sim.CONFIG_ORDER == (
        "baseline",
        "baseline_plus_ta_patterns",
        "baseline_plus_smart_money_concepts",
        "baseline_plus_algovision",
        "baseline_plus_trading_pattern_scanner",
        "baseline_plus_crypto_chart_patterns",
        "baseline_plus_all_5_repos",
        "recommended_corrected",
    )
    assert sim.REGIME_ORDER == (
        "normal_mixed",
        "sideways_ranging",
        "high_volatility_whipsaw",
        "news_event_spike",
        "low_liquidity_wide_spread",
    )
    assert sim.REPO_IDS == (
        "ta_patterns",
        "smart_money_concepts",
        "algovision",
        "trading_pattern_scanner",
        "crypto_chart_patterns",
    )
    assert sim.CONFIGS["baseline_plus_ta_patterns"]["repos"] == ("ta_patterns",)
    assert sim.CONFIGS["baseline_plus_smart_money_concepts"]["repos"] == ("smart_money_concepts",)
    assert sim.CONFIGS["baseline_plus_algovision"]["repos"] == ("algovision",)
    assert sim.CONFIGS["baseline_plus_trading_pattern_scanner"]["repos"] == ("trading_pattern_scanner",)
    assert sim.CONFIGS["baseline_plus_crypto_chart_patterns"]["repos"] == ("crypto_chart_patterns",)
    assert tuple(sim.CONFIGS["baseline_plus_all_5_repos"]["repos"]) == sim.REPO_IDS
    rec = sim.CONFIGS["recommended_corrected"]["repos"]
    assert "smart_money_concepts" in rec
    assert "algovision" in rec
    assert "trading_pattern_scanner" in rec
    assert "crypto_chart_patterns" not in rec
    assert "ta_patterns" not in rec


def test_five_repos_named_in_source_and_meta():
    src = open(os.path.join(HERE, "kpi_probability_sim.py"), encoding="utf-8").read()
    for repo in sim.REPO_IDS:
        assert repo in src
        assert repo in sim.REPO_META
        assert sim.REPO_META[repo]["github"]
    assert "AdventuresInDataScience/ta_patterns" in src
    assert "joshyattridge/smart-money-concepts" in src
    assert "OrenRachamim/AlgoVision" in src
    assert "white07S/TradingPatternScanner" in src
    assert "tysoncung/crypto-chart-patterns" in src


def test_regime_boundaries():
    assert sim.REGIMES["normal_mixed"]["p_trend"] == 0.38
    assert sim.REGIMES["normal_mixed"]["spread_lo"] == 1.0
    assert sim.REGIMES["normal_mixed"]["spread_hi"] == 1.0
    assert sim.REGIMES["sideways_ranging"]["p_trend"] == 0.12
    assert sim.REGIMES["high_volatility_whipsaw"]["whip"] is True
    assert sim.REGIMES["news_event_spike"]["spike"] is True
    assert sim.REGIMES["news_event_spike"]["spread_lo"] >= 2.0
    assert sim.REGIMES["low_liquidity_wide_spread"]["spread_lo"] == 3.0
    assert sim.REGIMES["low_liquidity_wide_spread"]["spread_hi"] == 10.0
    assert sim.CONFIGS["recommended_corrected"]["spread_cap"] == 2.5
    assert sim.CONFIGS["recommended_corrected"]["news_pause"] is True
    assert sim.CONFIGS["recommended_corrected"]["risk"] == 0.012
    assert sim.CONFIGS["recommended_corrected"]["daily_loss_cap"] == 0.03
    assert sim.CONFIGS["recommended_corrected"]["max_dd_guard"] == 0.12


def test_baseline_holds_on_ranging_day_small_run():
    res = sim.simulate("baseline", "XAUUSDc", "sideways_ranging", n_paths=40, days=8, seed=20261221)
    daily = res["daily"]
    # Most sideways days are range days, so most baseline daily returns are exactly 0.
    pooled = daily[np.isfinite(daily)]
    zero_share = float(np.mean(np.abs(pooled) < 1e-12))
    assert zero_share > 0.70


def test_recommended_pauses_news_and_wide_spread():
    news = sim.simulate("recommended_corrected", "XAUUSDc", "news_event_spike", n_paths=20, days=6, seed=7)
    wide = sim.simulate("recommended_corrected", "BTCUSDc", "low_liquidity_wide_spread", n_paths=20, days=6, seed=7)
    news_rets = news["daily"][np.isfinite(news["daily"])]
    wide_rets = wide["daily"][np.isfinite(wide["daily"])]
    assert np.allclose(news_rets, 0.0)
    assert np.allclose(wide_rets, 0.0)


def test_all5_diminishing_returns_vs_naive_sum():
    naive = sim.naive_sum_lifts("normal_mixed", "XAUUSDc")
    combined = sim.combined_p_delta("normal_mixed", "XAUUSDc", True)
    assert combined < naive
    assert naive > 0.03
    keeps = [
        sim.CONFIGS[c]["trade_keep"]
        for c in sim.CONFIG_ORDER
        if c.startswith("baseline_plus_") and c != "baseline_plus_all_5_repos"
    ]
    assert sim.CONFIGS["baseline_plus_all_5_repos"]["trade_keep"] < min(keeps)
    assert sim.CONFIGS["baseline_plus_all_5_repos"]["conflict_skip"] == 0.18


def test_small_grid_math_sanity_and_bounds():
    for cfg in sim.CONFIG_ORDER:
        for symbol in sim.SYMBOLS:
            for regime in sim.REGIME_ORDER:
                res = sim.simulate(cfg, symbol, regime, n_paths=8, days=5, seed=20261221)
                assert np.all(res["equity"] >= 0.0)
                assert np.all(np.isfinite(res["equity"]))
                assert np.all(np.isfinite(res["final_ret"]))
                m = sim.summarize(res)
                for k in sim.METRIC_KEYS:
                    assert math.isfinite(m[k])
                for k in sim.PROB_KEYS:
                    assert 0.0 <= m[k] <= 1.0
                assert m["p_daily_lt_5pct"] + m["p_daily_ge_5pct"] == pytest.approx(1.0, abs=1e-9)
                assert m["p_30d_streak_5pct"] <= m["p_daily_ge_5pct"] + 1e-12
                assert 0.0 <= m["mean_max_dd_pct"] <= 100.0 + 1e-9


def test_baseline_500pct_is_zero_on_small_run():
    res = sim.simulate("baseline", "XAUUSDc", "normal_mixed", n_paths=30, days=10, seed=20261221)
    m = sim.summarize(res)
    assert m["p_daily_ge_500pct"] == 0.0


def test_determinism_same_seed_same_equity():
    a = sim.simulate("baseline", "BTCUSDc", "high_volatility_whipsaw", n_paths=16, days=7, seed=20261221)
    b = sim.simulate("baseline", "BTCUSDc", "high_volatility_whipsaw", n_paths=16, days=7, seed=20261221)
    assert np.array_equal(a["equity"], b["equity"])
    assert np.array_equal(a["daily"], b["daily"], equal_nan=True)


def test_different_seed_changes_equity():
    a = sim.simulate("baseline", "XAUUSDc", "normal_mixed", n_paths=16, days=7, seed=20261221)
    b = sim.simulate("baseline", "XAUUSDc", "normal_mixed", n_paths=16, days=7, seed=20261222)
    assert not np.array_equal(a["equity"], b["equity"])


def test_run_all_small_contains_full_grid_and_is_deterministic():
    a = sim.run_all(n_paths=4, seed=20261221, days=3)
    b = sim.run_all(n_paths=4, seed=20261221, days=3)
    assert sim.metrics_fingerprint(a) == sim.metrics_fingerprint(b)
    assert set(a["aggregate"]) == set(sim.CONFIG_ORDER)
    for cfg in sim.CONFIG_ORDER:
        assert set(a["aggregate"][cfg]) == set(sim.REGIME_ORDER)
        assert set(a["per_symbol"][cfg]) == set(sim.SYMBOLS)
        for symbol in sim.SYMBOLS:
            assert set(a["per_symbol"][cfg][symbol]) == set(sim.REGIME_ORDER)
            for regime in sim.REGIME_ORDER:
                cell = a["per_symbol"][cfg][symbol][regime]
                for k in sim.METRIC_KEYS:
                    assert k in cell
                    assert math.isfinite(cell[k])
                assert cell["p_daily_lt_5pct"] + cell["p_daily_ge_5pct"] == pytest.approx(1.0, abs=1e-9)
                assert cell["p_30d_streak_5pct"] <= cell["p_daily_ge_5pct"] + 1e-12
    assert a["overlap"]["diminishing_returns"] is True
    assert a["falsification"]["plus_500pct_per_day"] == "FALSIFIED"


def test_recommended_not_worse_survival_than_all5_on_small_normal():
    rep = sim.run_all(n_paths=24, seed=20261221, days=10)
    rec = rep["aggregate"]["recommended_corrected"]["normal_mixed"]
    all5 = rep["aggregate"]["baseline_plus_all_5_repos"]["normal_mixed"]
    assert rec["p_ruin_30d"] <= all5["p_ruin_30d"] + 1e-12
    better_return = rec["mean_30d_return_pct"] >= all5["mean_30d_return_pct"]
    better_dd = rec["mean_max_dd_pct"] <= all5["mean_max_dd_pct"]
    assert better_return or better_dd


def test_falsify_helpers_and_report_writer(tmp_path, monkeypatch):
    agg = {}
    for cfg in sim.CONFIG_ORDER:
        agg[cfg] = {}
        for reg in sim.REGIME_ORDER:
            agg[cfg][reg] = {
                "p_daily_ge_5pct": 0.04,
                "p_daily_lt_5pct": 0.96,
                "p_30d_streak_5pct": 0.0,
                "p_daily_ge_500pct": 0.0,
                "p_ruin_30d": 0.0,
                "mean_30d_return_pct": 5.0,
                "median_30d_return_pct": 4.0,
                "mean_max_dd_pct": 8.0,
                "daily_p10": -1.0,
                "daily_p25": 0.0,
                "daily_p50": 0.0,
                "daily_p75": 1.0,
                "daily_p90": 2.0,
                "daily_p95": 3.0,
                "daily_mean": 0.2,
                "daily_std": 1.1,
            }
    fals = sim.falsify(agg)
    assert fals["plus_5pct_per_day"] == "FALSIFIED"
    assert fals["plus_500pct_per_day"] == "FALSIFIED"

    monkeypatch.setattr(sim, "HERE", str(tmp_path))
    rep = sim.run_all(n_paths=3, seed=1, days=2)
    sim.write_reports(rep)
    report = (tmp_path / "FALSIFICATION_REPORT.md").read_text(encoding="utf-8")
    results = json.loads((tmp_path / "results.json").read_text(encoding="utf-8"))
    for repo in sim.REPO_IDS:
        assert repo in report
    assert "diminishing returns" in report.lower() or "Diminishing returns" in report
    assert "1.2%" in report
    assert "2.5x" in report
    assert "+15% to +30%" in report
    assert "aggregate" in results
    assert "per_symbol" in results


def test_ta_patterns_detector_count_is_modelled():
    assert sim.REPO_META["ta_patterns"]["detectors"] == 300
    assert sim.repo_p_delta("ta_patterns", "normal_mixed", "XAUUSDc", True) == pytest.approx(0.004)


def test_crypto_overlap_is_near_zero_on_gold():
    gold = sim.repo_p_delta("crypto_chart_patterns", "normal_mixed", "XAUUSDc", True)
    btc = sim.repo_p_delta("crypto_chart_patterns", "normal_mixed", "BTCUSDc", True)
    assert gold == pytest.approx(-0.003)
    assert btc == pytest.approx(0.001)
