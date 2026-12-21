# FALSIFICATION REPORT: +5%/day and 500%/day on Exness Standard Cent

Monte Carlo 1000 paths per config x symbol x regime, seed 20261221, 30 days, runtime 3.87s. Start equity 1019.0 USC. Aggregate = mean of XAUUSDc and BTCUSDc.

This is a parametric Monte Carlo calibrated to GB-116 Family 1 EMA/MTF, not a tick replay of the live bot.

## Verdict

- **+5%/day hard floor: FALSIFIED**. Max P(daily return >= +5%) across all configs and regimes = 0.0588. Max P(30-day streak of +5% days) = 0.0000.
- **500%/day: FALSIFIED**. Max P(daily return >= +500%) = 0.0000.

A +5% daily floor fails for two independent reasons. First, the live 6-gate analogue HOLDs on ranging days, and those days print 0%. Second, at 1.5% risk and RR 2.0 one winner is about +3%, so two winners and one loser still miss +5%. Pattern repos can change trade count and win rate by a few points. They cannot turn a 1,019 USC cent account into a +5%/day machine. 500%/day is outside the payoff of this risk budget by two orders of magnitude.

## Why +5%/day fails even on a clean trend day

- Baseline risk 1.5%, RR 2.0: one winner ~ +3.0% before costs. Two winners and one loser ~ +4.5%, which is still a KPI fail.
- GB-116 Family 1 baseline share of days >= +5% was 4.69% at 5,800 USC. This study starts at 1,019 USC, where 0.01-lot quantization is coarser.
- Recommended risk 1.2% makes a +5% day harder still: three gold winners at the floored 0.01 lot are still under +5% after spread.
- Chasing +5% in one TP at RR 2 needs about 2.5% equity risk per trade. That is the sizing that GB-114 / GB-116 already showed walking toward ruin.

## Exact probability tables by regime (aggregate)

### normal_mixed

GB-116 baseline mix of trend and ranging days; normal Exness Cent spread. Spread multiplier [1.0, 1.0].

| config | P(day < +5%) | P(day >= +5%) | P(30d streak) | P(day >= +500%) | P(30d ruin) | mean 30d % | median 30d % | mean max DD % | daily P50 % | daily P95 % |
|---|---|---|---|---|---|---|---|---|---|---|
| baseline | 0.9527 | 0.0473 | 0.0000 | 0.0000 | 0.0000 | 21.47 | 21.01 | 7.10 | 0.00 | 4.10 |
| baseline_plus_ta_patterns | 0.9466 | 0.0534 | 0.0000 | 0.0000 | 0.0000 | 16.19 | 15.49 | 6.59 | 0.00 | 5.20 |
| baseline_plus_smart_money_concepts | 0.9427 | 0.0573 | 0.0000 | 0.0000 | 0.0000 | 20.96 | 19.46 | 6.47 | 0.00 | 5.31 |
| baseline_plus_algovision | 0.9412 | 0.0588 | 0.0000 | 0.0000 | 0.0000 | 20.33 | 19.19 | 6.39 | 0.00 | 5.28 |
| baseline_plus_trading_pattern_scanner | 0.9497 | 0.0503 | 0.0000 | 0.0000 | 0.0000 | 17.75 | 17.43 | 7.11 | 0.00 | 5.05 |
| baseline_plus_crypto_chart_patterns | 0.9496 | 0.0504 | 0.0000 | 0.0000 | 0.0000 | 20.88 | 19.45 | 7.12 | 0.00 | 4.98 |
| baseline_plus_all_5_repos | 0.9719 | 0.0281 | 0.0000 | 0.0000 | 0.0000 | 7.30 | 6.97 | 5.40 | 0.00 | 2.82 |
| recommended_corrected | 0.9828 | 0.0172 | 0.0000 | 0.0000 | 0.0000 | 12.33 | 11.50 | 4.71 | 0.00 | 3.53 |

### sideways_ranging

Low trend probability. Trend bot mostly HOLDs. Mean-reversion / HOLD-day setups dominate. Spread multiplier [1.0, 1.3].

| config | P(day < +5%) | P(day >= +5%) | P(30d streak) | P(day >= +500%) | P(30d ruin) | mean 30d % | median 30d % | mean max DD % | daily P50 % | daily P95 % |
|---|---|---|---|---|---|---|---|---|---|---|
| baseline | 0.9858 | 0.0142 | 0.0000 | 0.0000 | 0.0000 | 6.02 | 5.48 | 4.27 | 0.00 | 3.67 |
| baseline_plus_ta_patterns | 0.9815 | 0.0185 | 0.0000 | 0.0000 | 0.0000 | 4.99 | 4.40 | 3.80 | 0.00 | 1.20 |
| baseline_plus_smart_money_concepts | 0.9797 | 0.0203 | 0.0000 | 0.0000 | 0.0000 | 6.45 | 5.60 | 3.86 | 0.00 | 3.58 |
| baseline_plus_algovision | 0.9802 | 0.0198 | 0.0000 | 0.0000 | 0.0000 | 6.03 | 4.88 | 3.80 | 0.00 | 2.77 |
| baseline_plus_trading_pattern_scanner | 0.9833 | 0.0167 | 0.0000 | 0.0000 | 0.0000 | 5.02 | 4.20 | 4.22 | 0.00 | 1.23 |
| baseline_plus_crypto_chart_patterns | 0.9841 | 0.0159 | 0.0000 | 0.0000 | 0.0000 | 6.29 | 4.91 | 4.25 | 0.00 | 3.70 |
| baseline_plus_all_5_repos | 0.9908 | 0.0092 | 0.0000 | 0.0000 | 0.0000 | 2.37 | 1.58 | 2.70 | 0.00 | 1.13 |
| recommended_corrected | 0.9946 | 0.0054 | 0.0000 | 0.0000 | 0.0000 | 3.76 | 3.04 | 2.70 | 0.00 | 2.36 |

### high_volatility_whipsaw

Elevated fakeouts and stop-hunts; poor momentum follow-through. P(trend)=0.18. Spread multiplier [1.2, 2.0].

| config | P(day < +5%) | P(day >= +5%) | P(30d streak) | P(day >= +500%) | P(30d ruin) | mean 30d % | median 30d % | mean max DD % | daily P50 % | daily P95 % |
|---|---|---|---|---|---|---|---|---|---|---|
| baseline | 0.9975 | 0.0025 | 0.0000 | 0.0000 | 0.0000 | -7.99 | -8.46 | 11.13 | 0.00 | 0.00 |
| baseline_plus_ta_patterns | 0.9958 | 0.0042 | 0.0000 | 0.0000 | 0.0000 | -6.43 | -6.75 | 9.26 | 0.00 | 0.00 |
| baseline_plus_smart_money_concepts | 0.9956 | 0.0044 | 0.0000 | 0.0000 | 0.0000 | -7.01 | -7.48 | 10.17 | 0.00 | 0.00 |
| baseline_plus_algovision | 0.9921 | 0.0079 | 0.0000 | 0.0000 | 0.0000 | -3.64 | -4.86 | 8.50 | 0.00 | 0.76 |
| baseline_plus_trading_pattern_scanner | 0.9942 | 0.0058 | 0.0000 | 0.0000 | 0.0000 | -5.33 | -6.23 | 9.40 | 0.00 | 0.00 |
| baseline_plus_crypto_chart_patterns | 0.9967 | 0.0033 | 0.0000 | 0.0000 | 0.0000 | -7.94 | -8.36 | 11.03 | 0.00 | 0.00 |
| baseline_plus_all_5_repos | 0.9961 | 0.0039 | 0.0000 | 0.0000 | 0.0000 | -3.01 | -3.46 | 5.80 | 0.00 | 0.29 |
| recommended_corrected | 0.9976 | 0.0024 | 0.0000 | 0.0000 | 0.0000 | -2.26 | -2.43 | 5.95 | 0.00 | 0.63 |

### news_event_spike

Flash spikes with slippage through SL and sudden spread blowouts. P(trend)=0.28. Spread multiplier [2.0, 4.0].

| config | P(day < +5%) | P(day >= +5%) | P(30d streak) | P(day >= +500%) | P(30d ruin) | mean 30d % | median 30d % | mean max DD % | daily P50 % | daily P95 % |
|---|---|---|---|---|---|---|---|---|---|---|
| baseline | 0.9853 | 0.0147 | 0.0000 | 0.0000 | 0.0000 | -59.84 | -63.14 | 62.25 | 0.00 | 2.35 |
| baseline_plus_ta_patterns | 0.9893 | 0.0107 | 0.0000 | 0.0000 | 0.0000 | -52.03 | -55.65 | 54.96 | 0.00 | 2.29 |
| baseline_plus_smart_money_concepts | 0.9880 | 0.0120 | 0.0000 | 0.0000 | 0.0000 | -56.19 | -59.84 | 58.95 | 0.00 | 2.35 |
| baseline_plus_algovision | 0.9869 | 0.0131 | 0.0000 | 0.0000 | 0.0000 | -55.92 | -59.03 | 58.72 | 0.00 | 2.39 |
| baseline_plus_trading_pattern_scanner | 0.9894 | 0.0106 | 0.0000 | 0.0000 | 0.0000 | -57.18 | -60.55 | 59.58 | 0.00 | 2.23 |
| baseline_plus_crypto_chart_patterns | 0.9869 | 0.0131 | 0.0000 | 0.0000 | 0.0000 | -59.37 | -62.07 | 61.73 | 0.00 | 2.31 |
| baseline_plus_all_5_repos | 0.9960 | 0.0040 | 0.0000 | 0.0000 | 0.0000 | -37.66 | -40.71 | 40.73 | 0.00 | 1.95 |
| recommended_corrected | 1.0000 | 0.0000 | 0.0000 | 0.0000 | 0.0000 | 0.00 | 0.00 | 0.00 | 0.00 | 0.00 |

### low_liquidity_wide_spread

3x-10x spreads erode effective R:R and raise cost drag. Spread multiplier [3.0, 10.0].

| config | P(day < +5%) | P(day >= +5%) | P(30d streak) | P(day >= +500%) | P(30d ruin) | mean 30d % | median 30d % | mean max DD % | daily P50 % | daily P95 % |
|---|---|---|---|---|---|---|---|---|---|---|
| baseline | 0.9710 | 0.0290 | 0.0000 | 0.0000 | 0.0000 | -1.67 | -2.04 | 13.33 | 0.00 | 2.94 |
| baseline_plus_ta_patterns | 0.9798 | 0.0202 | 0.0000 | 0.0000 | 0.0000 | -1.04 | -1.06 | 11.31 | 0.00 | 3.11 |
| baseline_plus_smart_money_concepts | 0.9729 | 0.0271 | 0.0000 | 0.0000 | 0.0000 | 0.71 | 0.71 | 11.29 | 0.00 | 3.40 |
| baseline_plus_algovision | 0.9748 | 0.0252 | 0.0000 | 0.0000 | 0.0000 | 0.30 | 0.28 | 11.55 | 0.00 | 3.38 |
| baseline_plus_trading_pattern_scanner | 0.9773 | 0.0227 | 0.0000 | 0.0000 | 0.0000 | -2.29 | -2.82 | 12.69 | 0.00 | 2.99 |
| baseline_plus_crypto_chart_patterns | 0.9724 | 0.0276 | 0.0000 | 0.0000 | 0.0000 | -1.40 | -2.00 | 12.86 | 0.00 | 2.99 |
| baseline_plus_all_5_repos | 0.9929 | 0.0071 | 0.0000 | 0.0000 | 0.0000 | -1.92 | -2.16 | 8.35 | 0.00 | 2.23 |
| recommended_corrected | 1.0000 | 0.0000 | 0.0000 | 0.0000 | 0.0000 | 0.00 | 0.00 | 0.00 | 0.00 | 0.00 |

## Daily return distribution (aggregate, normal_mixed)

| config | P10 | P25 | P50 | P75 | P90 | P95 | mean | std |
|---|---|---|---|---|---|---|---|---|
| baseline | -0.40 | 0.00 | 0.00 | 0.00 | 3.85 | 4.10 | 0.65 | 2.37 |
| baseline_plus_ta_patterns | -0.40 | 0.00 | 0.00 | 0.00 | 3.77 | 5.20 | 0.50 | 2.08 |
| baseline_plus_smart_money_concepts | -0.39 | 0.00 | 0.00 | 0.00 | 3.87 | 5.31 | 0.64 | 2.24 |
| baseline_plus_algovision | -0.39 | 0.00 | 0.00 | 0.00 | 3.85 | 5.28 | 0.62 | 2.23 |
| baseline_plus_trading_pattern_scanner | -0.40 | 0.00 | 0.00 | 0.00 | 3.83 | 5.05 | 0.55 | 2.24 |
| baseline_plus_crypto_chart_patterns | -0.40 | 0.00 | 0.00 | 0.00 | 3.86 | 4.98 | 0.63 | 2.34 |
| baseline_plus_all_5_repos | -1.49 | 0.00 | 0.00 | 0.00 | 2.62 | 2.82 | 0.23 | 1.52 |
| recommended_corrected | -0.27 | 0.00 | 0.00 | 0.00 | 2.54 | 3.53 | 0.39 | 1.50 |

## Per-repo contribution (aggregate, normal_mixed vs baseline)

| repo | GitHub | P(day >= +5%) | delta P(+5%) | mean 30d % | delta 30d % | P(ruin) | mean max DD % |
|---|---|---|---|---|---|---|---|
| ta_patterns | AdventuresInDataScience/ta_patterns | 0.0534 | 0.0061 | 16.19 | -5.28 | 0.0000 | 6.59 |
| smart_money_concepts | joshyattridge/smart-money-concepts | 0.0573 | 0.0100 | 20.96 | -0.51 | 0.0000 | 6.47 |
| algovision | OrenRachamim/AlgoVision | 0.0588 | 0.0115 | 20.33 | -1.14 | 0.0000 | 6.39 |
| trading_pattern_scanner | white07S/TradingPatternScanner | 0.0503 | 0.0030 | 17.75 | -3.72 | 0.0000 | 7.11 |
| crypto_chart_patterns | tysoncung/crypto-chart-patterns | 0.0504 | 0.0031 | 20.88 | -0.59 | 0.0000 | 7.12 |

- ta_patterns: 106 candlestick + 194 chart incl. harmonic/busted/volume; unfiltered confluence.
- smart_money_concepts: FVG, BOS, CHoCH, Order Blocks with volume strength + mitigation, Liquidity.
- algovision: Classic chart patterns, multi-scale pivot dedup, forming/confirmed/failed/expired lifecycle.
- trading_pattern_scanner: Classic chart patterns with Kalman / Savitzky-Golay / Wavelet denoising.
- crypto_chart_patterns: Crypto classic chart patterns; ~100% overlap with the existing 55-pattern set.

A filter can raise P(day >= +5%) while lowering 30-day return. ta_patterns keeps 78% of candidate trades, so some days fire two trades. Two winners can clear +5%, whereas baseline three-trade days that finish 2-win/1-loss print about +4.5% and fail the daily floor. That mechanical lift is not evidence that 300 unfiltered detectors create a +5%/day edge: ta_patterns mean 30-day return on normal_mixed is lower than baseline.

## All-5 combined: overlap and diminishing returns

Naive sum of positive individual win-prob lifts on normal_mixed / XAUUSDc = 0.038. Applied all-5 combined lift = -0.0187. Combined trade_keep = 0.52 with conflict-skip 0.18. Diminishing returns applied: True.

The five repos reuse the same pivots, the same candles, and the same swing points. ta_patterns alone already has 300 detectors. Stacking AlgoVision, TradingPatternScanner, and crypto-chart-patterns on top of that set re-detects the same heads, flags, and triangles. Conflicting votes then skip 18% of remaining signals, and the keep-rate falls to 0.52. The combined lift is therefore a fraction of the best single lift, minus a crowding penalty. It is not the sum of five edges.

| config | P(day >= +5%) | mean 30d % | P(ruin) | mean max DD % |
|---|---|---|---|---|
| baseline_plus_all_5_repos | 0.0281 | 7.30 | 0.0000 | 5.40 |
| recommended_corrected | 0.0172 | 12.33 | 0.0000 | 4.71 |

## Which regimes break +5%/day fastest

Ranked by aggregate baseline P(daily return < +5%). In this run, high_volatility_whipsaw fails +5%/day fastest: most days are HOLD at 0%, and the remaining trend days are chopped by fakeouts. sideways_ranging is next because P(trend)=0.12 leaves almost every day at 0%. news_event_spike and low_liquidity_wide_spread follow. normal_mixed fails least often and still fails on 95% of days.

| rank | config | regime | P(day < +5%) |
|---|---|---|---|
| 1 | baseline | high_volatility_whipsaw | 0.9975 |
| 2 | baseline | sideways_ranging | 0.9858 |
| 3 | baseline | news_event_spike | 0.9853 |
| 4 | baseline | low_liquidity_wide_spread | 0.9710 |
| 5 | baseline | normal_mixed | 0.9527 |

Fastest fail cells overall:

- recommended_corrected / news_event_spike: P(day < +5%) = 1.0000
- recommended_corrected / low_liquidity_wide_spread: P(day < +5%) = 1.0000
- recommended_corrected / high_volatility_whipsaw: P(day < +5%) = 0.9976
- baseline / high_volatility_whipsaw: P(day < +5%) = 0.9975
- baseline_plus_crypto_chart_patterns / high_volatility_whipsaw: P(day < +5%) = 0.9967
- baseline_plus_all_5_repos / high_volatility_whipsaw: P(day < +5%) = 0.9961
- baseline_plus_all_5_repos / news_event_spike: P(day < +5%) = 0.9960
- baseline_plus_ta_patterns / high_volatility_whipsaw: P(day < +5%) = 0.9958

## Recommended parameter and filter corrections for daytrad

These numbers are the `recommended_corrected` config. They are risk and process corrections. They are not a path to +5%/day.

1. Fixed risk per trade: **1.2%** (inside the 1.0%-1.25% band). Hard daily loss cap **-3.0%**. Hard max-drawdown guard **12%** from peak: halt new entries.
2. Hard spread cap: block entries when spread **> 2.5x** normal spread (XAUUSDc normal 0.25, BTCUSDc normal 12.0).
3. News-spike circuit breaker: pause all new entries during news-event spike windows.
4. Selective pattern integration only: mitigated SMC/FVG plus S/R supply-demand bounce **only when baseline is HOLD** (zero trend conflict). AlgoVision **confirmed-only** lifecycle. Kalman pivot denoising from TradingPatternScanner. Skip redundant crypto-chart-patterns and unfiltered 300-detector ta_patterns crowding.
5. Replace the +5%/day hard floor with a rolling monthly KPI of **+15% to +30%**. GB-116 Family 1 baseline avg 30-day return was +23.08% at 5,800 USC; that is the right order of magnitude for a monthly target, and even that is not a floor.

## Min-lot quantization: 1,019 USC vs 5,800 USC

| equity | risk | symbol | raw lots | floored lots | realized risk |
|---|---|---|---|---|---|
| 1019.0 | 0.015 | XAUUSDc | 0.020835 | 0.02 | 0.014399 |
| 1019.0 | 0.015 | BTCUSDc | 0.1652 | 0.16 | 0.014528 |
| 1019.0 | 0.012 | XAUUSDc | 0.016668 | 0.01 | 0.007199 |
| 1019.0 | 0.012 | BTCUSDc | 0.13216 | 0.13 | 0.011804 |
| 5800.0 | 0.015 | XAUUSDc | 0.118591 | 0.11 | 0.013913 |
| 5800.0 | 0.015 | BTCUSDc | 0.940293 | 0.94 | 0.014995 |
| 5800.0 | 0.012 | XAUUSDc | 0.094873 | 0.09 | 0.011384 |
| 5800.0 | 0.012 | BTCUSDc | 0.752234 | 0.75 | 0.011964 |

At 1,019 USC and 1.2% risk, gold floors to 0.01 lot and realizes about 0.72% risk. At 5,800 USC the same 1.2% target floors to 0.09 lot and realizes about 1.14%. The live cent balance therefore under-sizes gold relative to the 2,000 THB plan. Under-sizing makes +5%/day less reachable. It does not create a hidden edge.

## Per-symbol baseline snapshot

Gold and BTC share the same risk fraction but not the same spread-to-SL ratio. BTC normal spread 12.0 against a 0.20% stop (~92.5) is a larger cost drag than gold spread 0.25 against ~7.34. Wide-spread and news regimes therefore hit BTC effective R:R first.

| symbol | regime | P(day >= +5%) | P(30d ruin) | mean 30d % | mean max DD % |
|---|---|---|---|---|---|
| XAUUSDc | normal_mixed | 0.0475 | 0.0000 | 22.69 | 6.17 |
| XAUUSDc | sideways_ranging | 0.0146 | 0.0000 | 6.73 | 3.80 |
| XAUUSDc | high_volatility_whipsaw | 0.0020 | 0.0000 | -5.61 | 8.88 |
| XAUUSDc | news_event_spike | 0.0134 | 0.0000 | -35.63 | 39.44 |
| XAUUSDc | low_liquidity_wide_spread | 0.0382 | 0.0000 | 10.51 | 7.52 |
| BTCUSDc | normal_mixed | 0.0471 | 0.0000 | 20.24 | 8.03 |
| BTCUSDc | sideways_ranging | 0.0138 | 0.0000 | 5.32 | 4.75 |
| BTCUSDc | high_volatility_whipsaw | 0.0030 | 0.0000 | -10.36 | 13.37 |
| BTCUSDc | news_event_spike | 0.0160 | 0.0000 | -84.05 | 85.07 |
| BTCUSDc | low_liquidity_wide_spread | 0.0198 | 0.0000 | -13.85 | 19.14 |

Full per-symbol tables for all 8 configs live in `results.json` under `per_symbol`.

## Modelling limitations / honesty notes

- Parametric Monte Carlo, not a tick or bar replay of MTF_Momentum_Cross_D.
- Win rates, RR, SL, and repo lifts are priors frozen in PLAN.md before the 1,000-path run.
- Prices stay constant at the GB-114 marks.
- Pattern-repo effects are incremental win-prob, keep-rate, HOLD-day, whip-avoid, and crowding terms. They are not 300 independently estimated live edges.
- All-5 combined does not sum individual lifts.
- Ruined paths count as -100% in 30-day return.
- Daily distribution uses path-days that started alive.
- P(30-day streak) requires every one of 30 days to print >= +5%. One HOLD day at 0% kills the streak.
- Live Docker, agents, risk, go-trader, and .env were not touched.

