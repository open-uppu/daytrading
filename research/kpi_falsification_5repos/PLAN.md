# PLAN: KPI falsification and quantitative probability study (5 GitHub pattern repos)

Closed loop: (1) plan, (2) define outcomes, (3) write unit tests / verification criteria, (4) execute, (5) verify, (6) fix and re-verify until all pass.

Work stays inside `research/kpi_falsification_5repos`. Read-only reuse of:

- `../stress_test_all_strategies/all_strategies_sim.py` (cent contract math, Family 1 EMA/MTF calibration)
- `../stress_test_all_strategies/results.json` and `CONFLICT_AUDIT.md` (Family 1 baseline numbers)
- `../stress_test_100pct/simulator.py` and `report.json` (same cent math)

No Docker, no git, no live-bot edits, no files outside this folder.

## 0. What the prior stress tests already showed

Read before coding. These are Monte Carlo results, not standing market facts.

- GB-116 Family 1 EMA/MTF (live 6-gate analogue): 3 trades/day, p=0.42, RR=2.0, SL=0.20% of price, 1.5% risk, HOLD on ranging days. Aggregate baseline share of days >= +5% was **4.69%**. Avg 30-day return +23.08%. 30-day ruin 0%.
- GB-116 red-team: a hard +5%/day floor is not supported. Best risk-sized family hit +5% on 16.18% of days. One RR=2 winner needs about 2.5% equity risk to print +5%.
- At 1.5% risk and RR 2.0, one winner is about +3.0%. Two winners and one loser is about +4.5%, which still fails a +5% daily floor. Three winners (~+9%) can pass. With P(trend day)=0.38 and HOLD days at 0%, P(day >= +5%) is bounded well below 10% even before costs.
- Cent math: XAUUSDc 1.00 lot = 100 USC per $1; BTCUSDc 1.00 lot = 1 USC per $1. `pnl_usc = lots * contract * price_move_usd * 100`. Min lot 0.01. Leverage 1:2000. Stop-out equity <= 0.
- Live cent baseline in this study is **1,019.00 USC** (journal_cent 2026-12-20). The 2,000 THB plan is ~5,800 USC and is a sensitivity case only.

This study asks a narrower question: after adding each of 5 public pattern repos (and all 5 together, and a selective correction), what is the probability that the bot still prints +5%/day or 500%/day on the live 1,019 USC cent account?

## 1. Plan

### Account and contract math (Exness Standard Cent #184241278)

- Start equity: **1,019.00 USC**.
- Symbols: `XAUUSDc`, `BTCUSDc`. Aggregate = mean of the two symbols. Per-symbol stats saved.
- Min lot 0.01. Leverage 1:2000. Stop-out when equity <= 0. Lots floored to 0.01. Cap 200 lots.
- Prices and normal spreads (GB-114 / GB-116 marks, held constant):
  - XAUUSDc: price 3668.08, spread 0.25
  - BTCUSDc: price 46262.18, spread 12.0
- `pnl_usc = lots * contract * price_move_usd * 100`
- Margin: `lots * contract * price / 2000 * 100`
- Risk lots: `lots = (equity * risk) / (sl_dist * usc_per_1usd_per_lot)`, then margin-capped and floored to 0.01.

### Min-lot quantization sensitivity (1,019 vs 5,800 USC)

Gold SL distance = 0.0020 * 3668.08 = 7.33616. USC risk per 0.01 lot ≈ 7.336 USC.

| equity | risk | gold raw lots | gold floored | gold realized risk | BTC raw lots | BTC floored | BTC realized risk |
|---|---|---|---|---|---|---|---|
| 1,019 | 1.5% | 0.02083 | 0.02 | 1.44% | 0.1652 | 0.16 | 1.45% |
| 1,019 | 1.2% | 0.01667 | 0.01 | 0.72% | 0.1322 | 0.13 | 1.18% |
| 5,800 | 1.5% | 0.1186 | 0.11 | 1.39% | 0.9404 | 0.94 | 1.50% |
| 5,800 | 1.2% | 0.0949 | 0.09 | 1.14% | 0.7523 | 0.75 | 1.20% |

At 1,019 USC the 0.01 lot step is coarse. Recommended 1.2% risk on gold floors to 0.01 lot and realizes only ~0.72% risk. That makes +5%/day harder, not easier. The 5,800 USC plan quantizes more finely. The simulator records realized lots and realized risk at both equities; the Monte Carlo itself runs at 1,019 USC.

### Monte Carlo

- Deterministic seed **20261221**.
- **1,000 paths** per config x symbol x regime.
- Horizon **30 trading days**.
- Daily returns pooled across live path-days for the distribution metrics.
- Ruined paths contribute -100% to 30-day cumulative return.
- Runtime is recorded but excluded from the determinism fingerprint.

### Five explicit market regimes

Each path-day draws a trend/range flag from `p_trend`. Family-1 style trend logic: win probability +0.08 on trend days, -0.06 on range days (GB-116). Baseline HOLDs (zero trades) on ranging days.

| regime | p_trend | spread multiplier | extra hazard | justification |
|---|---|---|---|---|
| `normal_mixed` | 0.38 | 1.0 | none | GB-116 baseline mix of trend and ranging days; normal Exness Cent spread. |
| `sideways_ranging` | 0.12 | U(1.0, 1.3) | none | Low trend probability. Trend bot mostly HOLDs. Mean-reversion / HOLD-day setups are the only way to trade. |
| `high_volatility_whipsaw` | 0.18 | U(1.2, 2.0) | 45% of fired trades forced to loss (fakeout / stop-hunt); extra -0.06 win-prob | GB-116 whipsaw P(trend)=0.18. Poor momentum follow-through. |
| `news_event_spike` | 0.28 | U(2.0, 4.0) | one random trade/day: gap through SL + slippage 5x-20x normal spread; 50% adverse | GB-116 flash_spike P(trend)=0.28. Spike magnitude U(1.5%, 3.0%) gold, U(4%, 8%) BTC. |
| `low_liquidity_wide_spread` | 0.32 | U(3.0, 10.0) | none beyond spread | GB-116 wide_spread. 3x-10x spreads erode effective R:R and raise cost drag. |

### Eight explicit configurations

Baseline engine is Family 1 `MTF_Momentum_Cross_D` / EMA-MTF: trades=3, p=0.42, RR=2.0, sl=0.0020, risk=1.5%, HOLD on range.

Pattern-repo modifiers are **honest and small**. They are literature-style priors fixed here before seeing results. They are not tuned.

| config | repos used | trade_keep | win-prob delta | other modifiers |
|---|---|---|---|---|
| `baseline` | none | 1.00 | 0 | HOLD on range. 1.5% risk. |
| `baseline_plus_ta_patterns` | AdventuresInDataScience/ta_patterns | 0.78 | +0.012 confluence, -0.008 unfiltered 300-detector noise (net +0.004) | 300 point-in-time detectors (106 candlestick + 194 chart incl. harmonic/busted/volume). Filtering cuts trade count. Mild overfitting penalty because the 300 are unfiltered. |
| `baseline_plus_smart_money_concepts` | joshyattridge/smart-money-concepts | 0.88 | +0.018 on mitigated OB/FVG quality | FVG, BOS, CHoCH, Order Blocks with volume strength + mitigation tracking, Liquidity. Guarded HOLD-day: 1 extra trade, p=0.47, RR=1.6, same risk. Still fully exposed to wide spreads and spikes. |
| `baseline_plus_algovision` | OrenRachamim/AlgoVision | 0.86 | +0.016 | Multi-scale pivot dedup + forming/confirmed/failed/expired lifecycle. 30% of forced whipsaw losses avoided. Slightly fewer trades. |
| `baseline_plus_trading_pattern_scanner` | white07S/TradingPatternScanner | 0.90 | +0.025 in `high_volatility_whipsaw`; -0.012 on trend days (entry lag) | Kalman / Savitzky-Golay / Wavelet denoising. Fewer false pivots in chop. Small lag drag on fast trends. |
| `baseline_plus_crypto_chart_patterns` | tysoncung/crypto-chart-patterns | 0.97 | XAU +0.000; BTC +0.004; -0.003 redundancy cost | ~100% overlap with the existing 55-pattern set (GB-115). Negligible gold edge. Tiny BTC filter. Slight redundancy cost. |
| `baseline_plus_all_5_repos` | all 5 | 0.52 | `overlap_keep=0.35 * max(individual positive deltas) - 0.025 crowding` | Must **not** sum individual lifts. Models pattern overlap, diminishing returns, conflicting votes (18% of remaining signals skipped), signal crowding across 300+ overlapping detectors, and over-filtering. HOLD-day SMC trades kept at 1 but win-prob reduced by crowding. |
| `recommended_corrected` | selective: mitigated SMC/FVG + S/R bounce on HOLD only; AlgoVision confirmed-only; Kalman pivot denoise. Skip crypto-chart-patterns and unfiltered 300-detector crowding. | 0.90 on trend entries | +0.010 confirmed/denoise; +0.020 in whipsaw; -0.008 lag on trend days | Risk **1.2%**. Hard daily loss cap **-3.0%**. Hard max-DD guard **12%** from peak (halt new entries). Spread cap: block entries when spread > **2.5x** normal. News-spike circuit breaker: pause all entries in `news_event_spike`. HOLD-day: 2 selective trades, p=0.50, RR=1.5. KPI reframed as rolling monthly **+15% to +30%**, not a +5%/day floor. |

All-5 combined win-prob delta is computed in code as:

```
raw = [ta net +0.004, smc +0.018, algovision +0.016, scanner regime delta, crypto symbol delta]
combined_p_delta = 0.35 * max(raw) - 0.025
```

That value must be strictly less than the sum of the positive individual deltas.

### Daily path mechanics

1. Draw trend/range, spread multiplier, optional whip mask, optional spike trade.
2. If recommended spread-cap or news-pause fires, the day takes zero trades.
3. If baseline-style HOLD and the config has no HOLD-day trades, the day takes zero trades.
4. Otherwise fire `round(trades * trade_keep)` trend trades on trend days (minimum 1 if trade_keep > 0 and the day is a trade day), plus any HOLD-day trades on range days.
5. Size lots from current equity and config risk. Floor to 0.01. If equity cannot support min-lot margin, the path is ruined.
6. Each trade pays the regime spread. Win/loss uses config RR and SL. Costs reduce winner PnL and increase loser PnL.
7. Daily loss cap (recommended only): once day PnL <= -3% of day-start equity, remaining trades that day are skipped.
8. Max-DD guard (recommended only): once peak-to-trough DD >= 12%, remaining days take zero trades.
9. Equity floored at 0. Stop-out when equity <= 0.

### Required metrics (every config x regime, aggregate + per-symbol)

- Daily return distribution (%): P10, P25, P50, P75, P90, P95, mean, std
- `p_daily_lt_5pct` = P(daily return < +5%)  [KPI FAIL]
- `p_daily_ge_5pct` = P(daily return >= +5%)  [complement]
- `p_30d_streak_5pct` = P(all 30 days >= +5%)
- `p_daily_ge_500pct` = P(daily return >= +500%)
- `p_ruin_30d` = P(stop-out equity <= 0 within 30 days)
- `mean_30d_return_pct`, `median_30d_return_pct`, `mean_max_dd_pct`

Probabilities stored in [0, 1]. Percents stored as percent points where the name ends in `_pct` and the value is a return or drawdown.

### Deliverables

1. `PLAN.md` (this file)
2. `kpi_probability_sim.py` — `python kpi_probability_sim.py` writes `results.json` and `FALSIFICATION_REPORT.md`
3. `test_kpi_probability_sim.py`
4. `results.json`
5. `FALSIFICATION_REPORT.md`

### Execution commands

```
D:\Python312\python.exe -m pytest -q -p no:cacheprovider test_kpi_probability_sim.py
D:\Python312\python.exe kpi_probability_sim.py
```

Run the 1,000-path simulation twice. Metrics must match exactly (runtime excluded).

## 2. Outcomes

1. All 8 configs run on both symbols and all 5 regimes (80 symbol cells + 40 aggregate cells).
2. Cent PnL, margin, min-lot, and stop-out match GB-114 / GB-116 contract math.
3. Same seed produces identical equity paths and identical `results.json` metrics.
4. Every required metric is present, finite, and inside its mathematical bounds.
5. `p_daily_lt_5pct + p_daily_ge_5pct = 1` (within 1e-12) on every cell.
6. `p_30d_streak_5pct <= p_daily_ge_5pct` on every cell.
7. All 5 repos appear by name in config definitions, in `results.json`, and in `FALSIFICATION_REPORT.md`.
8. All-5 combined lift is strictly smaller than the naive sum of individual lifts (diminishing returns / overlap).
9. `recommended_corrected` has lower or equal 30-day ruin than `baseline_plus_all_5_repos` on `normal_mixed`, and a higher or equal mean 30-day return on `normal_mixed` **or** a strictly lower mean max drawdown. Selective integration plus risk guards must not look worse than unfiltered crowding on survival.
10. Honest falsification verdicts:
    - **+5%/day hard floor is FALSIFIED** if every config x regime has `p_daily_ge_5pct < 0.50` **or** `p_30d_streak_5pct < 0.01`. Expected: both, for every cell. A hard daily floor is not a KPI the 1,019 USC cent bot can meet.
    - **500%/day is FALSIFIED** if every cell has `p_daily_ge_500pct == 0` (or < 1e-6).
11. Report names the regimes that drive `p_daily_lt_5pct` toward 1.0 fastest, ranked from the simulated baseline fail probabilities. Prior expectation before the run: HOLD-heavy `sideways_ranging` and chopped `high_volatility_whipsaw` fail first. The report must follow the measured ranking, not the prior.
12. Report gives concrete daytrad corrections with exact numbers: 1.2% risk, -3.0% daily loss cap, 12% max-DD halt, 2.5x spread cap, news pause, selective HOLD-day SMC/FVG + S/R, AlgoVision confirmed-only, Kalman denoise, monthly +15% to +30% rolling target.
13. pytest passes 100%. `python kpi_probability_sim.py` exits 0 and writes both report files.

## 3. Unit tests / verification criteria (written before coding)

`test_kpi_probability_sim.py` must cover:

### Contract math
- `pnl_usc(1.0, 1.0, "XAUUSDc") == 100`
- `pnl_usc(1.0, 1.0, "BTCUSDc") == 1`
- `pnl_usc(0.01, 1.0, "XAUUSDc") == 1`
- Gold PnL is not `lots * price_move`
- Margin uses leverage 2000
- `round_lot` floors to 0.01 and drops below min lot to 0
- Stop-out at equity <= 0
- Start equity is 1019.0

### Lot sizing and quantization
- Risk-based lots scale with equity and shrink when SL widens
- Lots never exceed margin capacity
- At 1,019 USC and 1.5% risk, gold floored lots are 0.02
- At 1,019 USC and 1.2% risk, gold floored lots are 0.01
- At 5,800 USC and 1.5% risk, gold floored lots are 0.11
- Sensitivity helper reports both 1,019 and 5,800

### Registries
- `CONFIG_ORDER` has exactly the 8 prompt configs
- `REGIME_ORDER` has exactly the 5 prompt regimes
- `REPO_IDS` has exactly the 5 repos
- Each of the 5 single-repo configs names exactly one repo
- `baseline_plus_all_5_repos` names all 5
- `recommended_corrected` names SMC, AlgoVision, and TradingPatternScanner, and does not treat crypto-chart-patterns or unfiltered ta_patterns as additive edge

### Regime boundaries
- `normal_mixed` p_trend == 0.38 and spread multiplier 1.0
- `sideways_ranging` p_trend == 0.12
- `high_volatility_whipsaw` enables whip
- `news_event_spike` enables spike and spread blowout
- `low_liquidity_wide_spread` spread multiplier is in [3, 10]
- Baseline takes zero trades on ranging days
- Recommended blocks entries when spread > 2.5x
- Recommended takes zero entries in `news_event_spike`

### All-5 overlap / diminishing returns
- `combined_p_delta("baseline_plus_all_5_repos") < sum of individual positive p deltas`
- All-5 `trade_keep` < every single-repo `trade_keep`
- All-5 applies a crowding / conflict penalty
- Naive sum of lifts is stored and is strictly larger than the applied combined lift

### Simulation sanity (small n)
- Each config x symbol x regime runs 8 paths x 5 days without NaN/Inf
- Equity stays >= 0
- Daily returns are finite
- Probabilities in [0, 1]
- Complement identity holds
- 30d streak probability <= daily pass probability
- `p_daily_ge_500pct` is 0 on the small run for baseline

### Full-grid presence (can use a tiny n_paths fixture that still walks all configs/regimes)
- `run_all` output contains all 8 configs and all 5 regimes
- Aggregate and per-symbol blocks exist
- All required metric keys exist

### Reproducibility
- Same seed, same config/symbol/regime -> identical equity
- Different seed -> different equity
- `run_all` small-n twice -> identical aggregate metrics

### Report / falsification helpers
- Falsification verdict is FAIL for +5%/day when max `p_daily_ge_5pct` < 0.50 or max streak < 0.01
- Falsification verdict is FAIL for 500%/day when max `p_daily_ge_500pct` == 0
- Report writer includes all 5 repo names and the diminishing-returns section

### End-to-end verification (after coding)
- pytest 100% pass
- `kpi_probability_sim.py` writes `results.json` and `FALSIFICATION_REPORT.md`
- Second 1,000-path run produces identical metrics
- Inspect tables: no probability outside [0, 1], complements hold, streak <= daily pass, 500%/day ~ 0, all-5 lift < naive sum

## Parameter freeze

All numbers in sections 1 and 3 are frozen before the first 1,000-path run. If a later verification loop changes a frozen prior, PLAN.md must be updated with the reason. Tuning priors after seeing +5% probabilities is not allowed.
