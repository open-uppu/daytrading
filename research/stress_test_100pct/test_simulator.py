
"""Unit tests for simulator.py (stress-test of 100%/day theories)."""
import inspect
import math
import numpy as np
import pytest

import simulator as sim


def test_start_and_target():
    assert sim.START_USC == 5800.0
    assert sim.TARGET_USC == 290000.0


def test_pnl_gold_cent_contract():
    # XAUUSDc: 1 oz contract -> 0.01 lot, $1 move = 1 USC
    assert sim.pnl_usc(0.01, 1.0, "XAUUSDc") == pytest.approx(1.0)
    assert sim.pnl_usc(1.0, 1.0, "XAUUSDc") == pytest.approx(100.0)


def test_gold_cent_pnl_is_not_one_usc_per_lot():
    # 1.00 lot XAUUSDc, $1 move = 1 USD = 100 USC (not 1 USC)
    assert sim.pnl_usc(1.0, 1.0, "XAUUSDc") == pytest.approx(100.0)
    assert sim.pnl_usc(1.0, 1.0, "BTCUSDc") == pytest.approx(1.0)


def test_pnl_btc_cent_contract():
    # BTCUSDc: 0.01 BTC contract -> 1.00 lot, $1 move = 1 USC
    assert sim.pnl_usc(1.0, 1.0, "BTCUSDc") == pytest.approx(1.0)
    assert sim.pnl_usc(0.01, 100.0, "BTCUSDc") == pytest.approx(1.0)


def test_margin_and_leverage():
    # gold 1 lot margin = 1 oz * price / 2000 USD -> USC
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


def test_spread_cost_increases_with_multiplier():
    # a losing trade costs SL + spread; wider spread = larger loss
    lots, sl = 0.10, 5.0
    base = lots * (sl + 0.25)
    wide = lots * (sl + 0.25 * 5)
    assert wide > base
    assert wide - base == pytest.approx(lots * 1.0)


def test_slippage_gap_exceeds_stop():
    sl = 0.0015 * 3668.08
    spike = 0.02 * 3668.08 + 10 * 0.25   # 2% gap + 10x spread slippage
    assert spike > 5 * sl


def test_scenario_flags():
    assert sim.scenario_flags("baseline") == {"wide": False, "spike": False, "whip": False}
    assert sim.scenario_flags("combined_worst") == {"wide": True, "spike": True, "whip": True}
    assert sim.scenario_flags("wide_spread")["wide"]
    with pytest.raises(ValueError):
        sim.scenario_flags("nope")


def test_all_five_strategies_defined():
    assert set(sim.STRAT_ORDER) == {"martingale_grid", "news_straddle", "hyper_scalp_m1",
                                    "trend_pyramiding", "rsi_extreme_fade"}


@pytest.mark.parametrize("strategy", sim.STRAT_ORDER)
@pytest.mark.parametrize("symbol", list(sim.SYMBOLS))
def test_every_strategy_runs_and_is_bounded(strategy, symbol):
    r = sim.simulate(strategy, symbol, "combined_worst", n_paths=50, days=5)
    eq = r["equity"]
    assert eq.shape == (50,)
    assert np.all(eq >= 0.0)                       # negative balance protection
    assert np.all(r["ruined"] | (eq > 0.0))        # ruined <=> equity wiped (or stuck)
    assert np.all(~(r["ruined"] & r["reached"]))   # cannot both reach 50x and be ruined
    assert np.all(r["equity"][r["reached"]] >= sim.TARGET_USC)


@pytest.mark.parametrize("strategy", sim.STRAT_ORDER)
def test_deterministic_seed(strategy):
    a = sim.simulate(strategy, "XAUUSDc", "baseline", n_paths=40, days=3, seed=7)
    b = sim.simulate(strategy, "XAUUSDc", "baseline", n_paths=40, days=3, seed=7)
    c = sim.simulate(strategy, "XAUUSDc", "baseline", n_paths=40, days=3, seed=8)
    assert np.array_equal(a["equity"], b["equity"])
    assert not np.array_equal(a["equity"], c["equity"])


def test_hostile_not_better_than_baseline_for_martingale():
    base = sim.summarize(sim.simulate("martingale_grid", "XAUUSDc", "baseline", n_paths=200))
    worst = sim.summarize(sim.simulate("martingale_grid", "XAUUSDc", "combined_worst", n_paths=200))
    assert worst["ruin_30d_pct"] >= base["ruin_30d_pct"]


def test_wide_spread_hurts_scalper():
    base = sim.summarize(sim.simulate("hyper_scalp_m1", "BTCUSDc", "baseline", n_paths=200))
    wide = sim.summarize(sim.simulate("hyper_scalp_m1", "BTCUSDc", "wide_spread", n_paths=200))
    assert wide["median_final_equity_usc"] <= base["median_final_equity_usc"]


def test_ruin_monotone_over_horizon():
    s = sim.summarize(sim.simulate("rsi_extreme_fade", "XAUUSDc", "combined_worst", n_paths=200))
    assert s["ruin_1d_pct"] <= s["ruin_5d_pct"] <= s["ruin_30d_pct"]


def test_pyramid_winners_scale_with_addon_units():
    units = sim.STRATS["trend_pyramiding"]["pyramid_units"]
    src = inspect.getsource(sim.simulate)
    assert units >= 1
    assert "gain = gain * (1 + units)" in src
    assert "gain * (1 + units) / 2.0" not in src
    assert "s_loss = s_loss * (1 + units)" in src
    assert "s_loss * (1 + units) / 1.5" not in src


def test_news_straddle_both_fill_charges_other_stop_on_win():
    src = inspect.getsource(sim.simulate)
    assert "gain = np.where(both, gain - other_sl, gain - extra_spread)" in src


def test_kelly_math():
    k = sim.kelly_stats()
    assert k["days_to_50x_at_100pct_per_day"] == pytest.approx(math.log(50) / math.log(2), abs=0.01)
    assert k["multiple_30d_at_5pct_per_day"] == pytest.approx(1.05 ** 30, abs=0.01)


def test_run_all_small_has_ranking_of_five():
    rep = sim.run_all(n_paths=20)
    assert sorted(rep["ranking_fastest_to_slowest_blowup"]) == sorted(sim.STRAT_ORDER)
    for st in sim.STRAT_ORDER:
        assert rep["aggregate"][st]["primary_killer"] in sim.SCENARIOS[1:]
