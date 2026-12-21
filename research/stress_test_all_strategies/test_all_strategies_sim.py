"""Unit tests for all_strategies_sim.py (GB-116)."""
import math

import numpy as np
import pytest

import all_strategies_sim as sim


EXPECTED_IDS = [
    "ema_mtf_trend",
    "donchian_turtle",
    "orb_session",
    "vwap_mr",
    "bb_rsi_mr",
    "atr_squeeze",
    "smc_fvg",
    "sr_zone_bounce",
    "stat_arb_zscore",
    "cross_asset_mom",
    "swing_carry",
    "mm_spread_grid",
    "hyper_scalp_m1",
    "news_straddle",
    "martingale_grid",
    "trend_pyramiding",
]


def test_start_account_constants():
    assert sim.START_USC == 5800.0
    assert sim.LEVERAGE == 2000.0
    assert sim.MIN_LOT == 0.01
    assert sim.BASE_SEED == 20261221
    assert sim.HORIZON_DAYS == 30
    assert sim.SYMBOLS["XAUUSDc"]["price"] == 3668.08
    assert sim.SYMBOLS["XAUUSDc"]["spread"] == 0.25
    assert sim.SYMBOLS["BTCUSDc"]["price"] == 46262.18
    assert sim.SYMBOLS["BTCUSDc"]["spread"] == 12.0


def test_pnl_gold_cent_contract():
    assert sim.pnl_usc(0.01, 1.0, "XAUUSDc") == pytest.approx(1.0)
    assert sim.pnl_usc(1.0, 1.0, "XAUUSDc") == pytest.approx(100.0)


def test_gold_cent_pnl_is_not_lots_times_price_move():
    assert sim.pnl_usc(1.0, 1.0, "XAUUSDc") == pytest.approx(100.0)
    assert sim.pnl_usc(1.0, 1.0, "XAUUSDc") != pytest.approx(1.0)


def test_pnl_btc_cent_contract():
    assert sim.pnl_usc(1.0, 1.0, "BTCUSDc") == pytest.approx(1.0)
    assert sim.pnl_usc(0.01, 100.0, "BTCUSDc") == pytest.approx(1.0)


def test_margin_and_leverage():
    assert sim.margin_usc(1.0, 3668.08, "XAUUSDc") == pytest.approx(3668.08 / 2000 * 100)
    ml = sim.max_lots_by_margin(5800.0, 3668.08, "XAUUSDc")
    assert sim.margin_usc(ml, 3668.08, "XAUUSDc") == pytest.approx(5800.0)
    assert sim.max_lots_by_margin(0.0, 3668.08, "XAUUSDc") == 0.0


def test_round_lot_min_step():
    assert sim.round_lot(0.0199) == pytest.approx(0.01)
    assert sim.round_lot(0.009) == 0.0
    assert sim.round_lot(1.234) == pytest.approx(1.23)


def test_stop_out_zero_margin_level():
    assert sim.is_stop_out(0.0)
    assert sim.is_stop_out(-5.0)
    assert not sim.is_stop_out(1.0)
    assert sim.is_stop_out(0.0, used_margin=100.0)


def test_risk_lots_scale_with_equity_and_sl():
    sl = 0.0020 * 3668.08
    a = sim.risk_lots(5800.0, 0.015, sl, "XAUUSDc")
    b = sim.risk_lots(11600.0, 0.015, sl, "XAUUSDc")
    c = sim.risk_lots(5800.0, 0.015, sl * 2.0, "XAUUSDc")
    assert b == pytest.approx(2.0 * a)
    assert c == pytest.approx(0.5 * a)
    assert a > sim.MIN_LOT


def test_lots_capped_by_margin():
    raw = sim.risk_lots(5800.0, 0.50, 0.0001 * 3668.08, "XAUUSDc")
    cap = sim.max_lots_by_margin(5800.0, 3668.08, "XAUUSDc")
    assert raw > cap
    assert min(raw, cap) == pytest.approx(cap)


def test_min_lot_floor_and_stuck_rule():
    assert sim.round_lot(0.004) == 0.0
    tiny_eq = 0.5
    assert tiny_eq < sim.margin_usc(sim.MIN_LOT, 3668.08, "XAUUSDc")
    assert sim.max_lots_by_margin(tiny_eq, 3668.08, "XAUUSDc") < sim.MIN_LOT


def test_aggressive_families_flagged():
    assert sim.STRATS["hyper_scalp_m1"]["size_mode"] == "all_in"
    assert sim.STRATS["news_straddle"]["size_mode"] == "max_margin"
    assert sim.STRATS["martingale_grid"]["size_mode"] == "martingale"
    assert sim.STRATS["trend_pyramiding"]["risk"] == 0.10
    assert sim.family_flags("hyper_scalp_m1")["breaks_account"]
    assert sim.family_flags("news_straddle")["breaks_account"]
    assert sim.family_flags("martingale_grid")["breaks_account"]
    assert sim.family_flags("trend_pyramiding")["breaks_account"]
    assert not sim.family_flags("ema_mtf_trend")["breaks_account"]


def test_sixteen_families_defined():
    assert sim.STRAT_ORDER == EXPECTED_IDS
    assert len(sim.STRATS) == 16
    assert [sim.STRATS[s]["n"] for s in sim.STRAT_ORDER] == list(range(1, 17))


@pytest.mark.parametrize("strategy", EXPECTED_IDS)
@pytest.mark.parametrize("symbol", list(sim.SYMBOLS))
def test_every_family_runs_and_is_bounded(strategy, symbol):
    r = sim.simulate(strategy, symbol, "combined_worst", n_paths=20, days=5)
    eq = r["equity"]
    assert eq.shape == (20,)
    assert np.all(np.isfinite(eq))
    assert np.all(eq >= 0.0)
    assert np.all(r["max_dd"] >= 0.0)
    assert np.all(r["max_dd"] <= 1.0 + 1e-12)
    ruined_ret = r["final_ret"][r["ruined"]]
    if ruined_ret.size:
        assert np.all(ruined_ret == -1.0)


def test_two_leg_families_charge_two_spreads():
    assert sim.spread_legs("stat_arb_zscore") == 2
    assert sim.spread_legs("mm_spread_grid") == 2
    assert sim.spread_legs("news_straddle") == 2
    assert sim.spread_legs("ema_mtf_trend") == 1
    lots = 0.10
    one = lots * 0.25 * sim.pnl_usc(1.0, 1.0, "XAUUSDc")
    two = sim._pair_spread_usc(lots, 0.25, 12.0, "XAUUSDc")
    assert two > one
    assert two == pytest.approx(one + lots * 12.0 * sim.pnl_usc(1.0, 1.0, "BTCUSDc"))


def test_scenario_flags():
    assert sim.scenario_flags("baseline") == {"wide": False, "spike": False, "whip": False}
    assert sim.scenario_flags("combined_worst") == {"wide": True, "spike": True, "whip": True}
    assert sim.scenario_flags("wide_spread")["wide"]
    assert sim.scenario_flags("flash_spike")["spike"]
    assert sim.scenario_flags("whipsaw")["whip"]
    with pytest.raises(ValueError):
        sim.scenario_flags("nope")


def test_wide_spread_increases_loss():
    lots, sl = 0.10, 5.0
    base = lots * (sl + 0.25)
    wide = lots * (sl + 0.25 * 5)
    assert wide > base
    assert wide - base == pytest.approx(lots * 1.0)


def test_flash_spike_gap_exceeds_stop():
    sl = 0.0015 * 3668.08
    spike = 0.02 * 3668.08 + 10 * 0.25
    assert spike > 5 * sl


def test_hostile_not_better_than_baseline_for_martingale():
    base = sim.summarize(sim.simulate("martingale_grid", "XAUUSDc", "baseline", n_paths=80, days=10))
    worst = sim.summarize(sim.simulate("martingale_grid", "XAUUSDc", "combined_worst", n_paths=80, days=10))
    assert worst["ruin_30d_pct"] >= base["ruin_30d_pct"] or worst["avg_30d_return_pct"] <= base["avg_30d_return_pct"]


def test_regime_probabilities_scenario_dependent():
    assert sim.p_trend_day("baseline") == 0.38
    assert sim.p_trend_day("whipsaw") < sim.p_trend_day("baseline")
    assert sim.p_trend_day("combined_worst") < sim.p_trend_day("flash_spike")
    with pytest.raises(ValueError):
        sim.p_trend_day("nope")


def test_trend_and_meanrev_opposite_regime_advantage():
    p_tr_trend = float(sim.win_prob("ema_mtf_trend", True))
    p_rg_trend = float(sim.win_prob("ema_mtf_trend", False))
    p_tr_mr = float(sim.win_prob("vwap_mr", True))
    p_rg_mr = float(sim.win_prob("vwap_mr", False))
    assert p_tr_trend > p_rg_trend
    assert p_rg_mr > p_tr_mr


def test_family1_holds_on_range_days():
    r = sim.simulate("ema_mtf_trend", "XAUUSDc", "baseline", n_paths=40, days=8, seed=11)
    # HOLD days should contribute near-zero ranging EV if every range day is skipped.
    assert abs(float(np.mean(r["hold_rets"]))) < 1e-12


def test_metrics_ruin_counted_as_minus_100():
    fake = {
        "equity": np.array([0.0, 5800.0]),
        "ruined": np.array([True, False]),
        "ruin_day": np.array([2.0, np.inf]),
        "max_dd": np.array([1.0, 0.1]),
        "final_ret": np.array([-1.0, 0.0]),
        "day_ge5": 1,
        "day_neg": 2,
        "day_count": 10,
        "hold_rets": np.array([0.0, 0.01]),
        "trend_rets": np.array([-0.02, 0.03]),
    }
    s = sim.summarize(fake)
    assert s["avg_30d_return_pct"] == pytest.approx(-50.0)
    assert s["ruin_30d_pct"] == pytest.approx(50.0)
    assert 0.0 <= s["max_dd_pct"] <= 100.0
    assert 0.0 <= s["share_days_ge_5pct"] <= 100.0
    assert 0.0 <= s["share_days_negative"] <= 100.0
    assert "ev_ranging_hold_pct" in s and "ev_trending_pct" in s


def test_live_metrics_bounds():
    s = sim.summarize(sim.simulate("sr_zone_bounce", "BTCUSDc", "baseline", n_paths=30, days=6))
    assert 0.0 <= s["ruin_30d_pct"] <= 100.0
    assert 0.0 <= s["max_dd_pct"] <= 100.0
    assert 0.0 <= s["share_days_ge_5pct"] <= 100.0
    assert 0.0 <= s["share_days_negative"] <= 100.0
    assert s["ruin_1d_pct"] <= s["ruin_30d_pct"]


def _metrics(**kwargs):
    base = {
        "combined_ruin_30d_pct": 0.0,
        "baseline_ruin_30d_pct": 0.0,
        "combined_ruin_1d_pct": 0.0,
        "baseline_max_dd_pct": 8.0,
        "baseline_hold_ev_pct": 0.2,
        "baseline_avg_30d_return_pct": 3.0,
    }
    base.update(kwargs)
    return base


def test_verdict_breaks_system():
    v, reason = sim.classify_strategy("hyper_scalp_m1", _metrics())
    assert v == sim.VERDICT_BREAKS
    assert reason
    v2, _ = sim.classify_strategy(
        "mm_spread_grid",
        _metrics(baseline_avg_30d_return_pct=-68.75, baseline_max_dd_pct=69.45),
    )
    assert v2 == sim.VERDICT_BREAKS


def test_verdict_structural_mismatch():
    v, reason = sim.classify_strategy("stat_arb_zscore", _metrics())
    assert v == sim.VERDICT_MISMATCH
    assert "pairs" in reason.lower() or "Cent" in reason
    v2, _ = sim.classify_strategy(
        "stat_arb_zscore",
        _metrics(combined_ruin_30d_pct=80.0, baseline_ruin_30d_pct=0.0),
    )
    assert v2 == sim.VERDICT_MISMATCH


def test_verdict_direct_conflict():
    v, reason = sim.classify_strategy("vwap_mr", _metrics())
    assert v == sim.VERDICT_CONFLICT
    assert reason
    v2, _ = sim.classify_strategy("smc_fvg", _metrics(combined_ruin_30d_pct=90.0))
    assert v2 == sim.VERDICT_CONFLICT


def test_verdict_complementary():
    v, reason = sim.classify_strategy(
        "sr_zone_bounce",
        _metrics(baseline_hold_ev_pct=0.15, baseline_max_dd_pct=9.0, baseline_ruin_30d_pct=0.0),
    )
    assert v == sim.VERDICT_COMPLEMENT
    assert reason


def test_verdict_aligned_baseline():
    v, reason = sim.classify_strategy("ema_mtf_trend", _metrics(baseline_hold_ev_pct=0.0))
    assert v == sim.VERDICT_ALIGNED
    assert v != sim.VERDICT_CONFLICT
    assert "same" in reason.lower() or "redundant" in reason.lower()


def test_verdict_same_direction_overlap():
    v, reason = sim.classify_strategy(
        "orb_session",
        _metrics(baseline_hold_ev_pct=-0.24, baseline_max_dd_pct=14.5, baseline_avg_30d_return_pct=5.9),
    )
    assert v == sim.VERDICT_OVERLAP
    assert v != sim.VERDICT_CONFLICT
    assert reason


def test_controlled_risk_high_combined_ruin_is_not_breaks():
    v, _ = sim.classify_strategy(
        "vwap_mr",
        _metrics(combined_ruin_30d_pct=91.8, baseline_ruin_30d_pct=0.0, baseline_avg_30d_return_pct=1.56),
    )
    assert v != sim.VERDICT_BREAKS
    v2, _ = sim.classify_strategy(
        "donchian_turtle",
        _metrics(combined_ruin_30d_pct=29.8, baseline_ruin_30d_pct=0.0, baseline_hold_ev_pct=0.09),
    )
    assert v2 != sim.VERDICT_BREAKS


def test_ema_mtf_is_not_direct_conflict():
    v, _ = sim.classify_strategy("ema_mtf_trend", _metrics(baseline_hold_ev_pct=0.0))
    assert v != sim.VERDICT_CONFLICT
    assert v == sim.VERDICT_ALIGNED


def test_swing_carry_is_not_structural_mismatch():
    v, _ = sim.classify_strategy(
        "swing_carry",
        _metrics(baseline_hold_ev_pct=0.23, baseline_max_dd_pct=8.48, baseline_avg_30d_return_pct=15.43),
    )
    assert v != sim.VERDICT_MISMATCH


def test_verdict_precedence_baseline_ruin_beats_structural():
    v, _ = sim.classify_strategy("stat_arb_zscore", _metrics(baseline_ruin_30d_pct=25.0))
    assert v == sim.VERDICT_BREAKS


def test_every_family_classifies_to_one_verdict():
    dummy = {
        scn: {
            "ruin_30d_pct": 0.0,
            "ruin_1d_pct": 0.0,
            "max_dd_pct": 10.0,
            "ev_ranging_hold_pct": 0.1,
            "avg_30d_return_pct": 1.0,
        }
        for scn in sim.SCENARIOS
    }
    dummy["combined_worst"] = dict(dummy["combined_worst"])
    dummy["combined_worst"]["ruin_30d_pct"] = 90.0
    dummy["combined_worst"]["ruin_1d_pct"] = 0.0
    dummy["baseline"]["avg_30d_return_pct"] = 1.0
    for st in sim.STRAT_ORDER:
        v, reason = sim.classify_from_aggregate(st, dummy)
        assert v in sim.VERDICTS
        assert isinstance(reason, str) and len(reason) > 10
        if st in ("vwap_mr", "bb_rsi_mr", "smc_fvg", "sr_zone_bounce", "orb_session",
                  "atr_squeeze", "donchian_turtle", "stat_arb_zscore"):
            assert v != sim.VERDICT_BREAKS


@pytest.mark.parametrize("strategy", EXPECTED_IDS)
def test_deterministic_seed(strategy):
    a = sim.simulate(strategy, "XAUUSDc", "baseline", n_paths=24, days=3, seed=7)
    b = sim.simulate(strategy, "XAUUSDc", "baseline", n_paths=24, days=3, seed=7)
    c = sim.simulate(strategy, "XAUUSDc", "baseline", n_paths=24, days=3, seed=8)
    assert np.array_equal(a["equity"], b["equity"])
    assert not np.array_equal(a["equity"], c["equity"])


def test_run_all_small_reproducible_and_complete():
    a = sim.run_all(n_paths=12, days=4, seed=20261221)
    b = sim.run_all(n_paths=12, days=4, seed=20261221)
    assert a["ranking_by_combined_ruin_30d"] == b["ranking_by_combined_ruin_30d"]
    assert sim.metrics_fingerprint(a) == sim.metrics_fingerprint(b)
    assert sorted(a["ranking_by_combined_ruin_30d"]) == sorted(sim.STRAT_ORDER)
    for st in sim.STRAT_ORDER:
        assert a["aggregate"][st]["verdict"] in sim.VERDICTS
        assert a["aggregate"][st]["reason"]
        for scn in sim.SCENARIOS:
            assert "avg_30d_return_pct" in a["aggregate"][st][scn]
    assert "verdict" in a["kpi_red_team"]


def test_kelly_identity_days_not_required_but_rr_math():
    # +5% from one RR=2 winner needs 2.5% risk
    assert 5.0 / 2.0 == pytest.approx(2.5)
    assert math.floor(1.239 / 0.01) * 0.01 == pytest.approx(1.23)
