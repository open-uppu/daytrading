# CONFLICT AUDIT: 16 strategy families vs UPUP 6-gate Cent system

Monte Carlo 500 paths per strategy/symbol/scenario, seed 20261221, 30 days, runtime 15.81s. Aggregate = mean of XAUUSDc and BTCUSDc. Start 5,800 USC. KPI under audit: +5%/day.

Live system reference: XAUUSDc/BTCUSDc, 6 gates = EMA200 + MTF + RSI + S&R + Chase + News. Family 1 is the closest analogue and HOLDs on ranging days.

## Parameter table

| # | Family | trades/day | p | RR | SL frac | risk / sizing | style | justification |
|---|---|---|---|---|---|---|---|---|
| 1 | EMA / MTF Trend Following | 3 | 0.42 | 2.0 | 0.002 | 1.5% / risk | trend | Live 6-gate analogue; honest WR 42%, 1.5% risk, HOLD on range. |
| 2 | Donchian / Turtle Channel Breakout | 2 | 0.37 | 2.5 | 0.0035 | 1.5% / risk | trend | Turtle: low WR, high RR, wide channel stop. |
| 3 | Opening Range Breakout | 2 | 0.41 | 1.8 | 0.0022 | 1.5% / risk | trend | London/NY gold OR BTC UTC day-open; 1-2 breaks/day. |
| 4 | VWAP Mean-Reversion & Bounce | 4 | 0.53 | 1.1 | 0.0016 | 1.2% / risk | meanrev | Intraday VWAP fade; modest RR; fires against trend impulses. |
| 5 | Bollinger Band + RSI Mean Reversion | 4 | 0.51 | 1.2 | 0.0018 | 1.2% / risk | meanrev | Controlled-risk BB+RSI fade, not the GB-114 15% high-lev fade. |
| 6 | ATR Volatility Squeeze / Expansion Breakout | 2 | 0.38 | 2.2 | 0.0028 | 1.5% / risk | trend | Squeeze breakouts fail often; expansion RR above 2. |
| 7 | SMC / ICT Liquidity Sweep + FVG Retest | 3 | 0.43 | 2.0 | 0.0018 | 1.5% / risk | meanrev | Sweep fade often opposes the EMA/MTF impulse. |
| 8 | Support/Resistance Supply-Demand Zone Bounce | 3 | 0.49 | 1.5 | 0.002 | 1.2% / risk | meanrev | Zone bounce; S&R is already a live gate, not automatically opposite. |
| 9 | Statistical Arbitrage / Gold-BTC Z-Score Spread | 2 | 0.54 | 1.0 | 0.0025 | 1.0% / risk | meanrev | Two legs, two spreads, no rebate; needs a pairs engine. |
| 10 | Cross-Asset Momentum / Macro Regime Rotation | 1 | 0.44 | 2.0 | 0.004 | 1.5% / risk | trend | One daily rotation into the stronger of gold vs BTC. |
| 11 | Swing Carry / Position Trend Holding (H4/D1) | 1 | 0.4 | 2.5 | 0.008 | 1.5% / risk | trend | H4/D1 hold; wide SL; swap is a modelled cost, not a required funding edge. |
| 12 | Market Making / Spread Capture (Passive Limit Grid) | 16 | 0.56 | 0.7 | 0.001 | 0.8% / risk | meanrev | Retail pays spread both ways; no maker rebate on Exness Cent. |
| 13 | Hyper-Scalping M1 Momentum | 60 | 0.55 | 1.0 | 0.0006 | all_in | trend | GB-114 aggressive M1 all-in. |
| 14 | High-Leverage News Straddle / Event Breakout | 2 | 0.4 | 2.0 | 0.001 | max_margin | trend | GB-114 both-leg news straddle at max margin. |
| 15 | Martingale / Recovery Grid | 20 | 0.52 | 1.0 | 0.0015 | 2.0% / martingale | meanrev | GB-114 recovery grid, max 10 doublings. |
| 16 | Aggressive Trend Pyramiding | 6 | 0.36 | 2.2 | 0.0025 | 10.0% / risk | trend | GB-114 one add-on; winners and spike losses scale by 2. |

Regime: P(trend day) baseline 0.38, wide_spread 0.32, flash_spike 0.28, whipsaw 0.18, combined_worst 0.15. Trend families: +0.08 win probability on trend days, -0.06 on range days. Mean-reversion families: +0.06 on range days, -0.10 on trend days.

## Ranked summary (sorted by combined-worst 30-day ruin %)

| # | Family | 30d Ruin % combined | Avg 30d Return % combined | Avg 30d Return % baseline | Verdict | 1-line reason |
|---|---|---|---|---|---|---|
| 1 | Hyper-Scalping M1 Momentum | 100.0 | -100.0 | -100.0 | BREAKS SYSTEM | All-in M1 sizing breaches Cent margin and ruins the 2,000 THB account. |
| 2 | High-Leverage News Straddle / Event Breakout | 100.0 | -100.0 | -100.0 | BREAKS SYSTEM | Max-margin news straddle overleverages Cent equity and causes ruin. |
| 3 | Martingale / Recovery Grid | 100.0 | -100.0 | -83.34 | BREAKS SYSTEM | Martingale doublings breach risk limits and drive 30-day ruin. |
| 4 | Aggressive Trend Pyramiding | 100.0 | -100.0 | 143838.97 | BREAKS SYSTEM | Per-trade risk at or above 8-10% of equity breaks Cent risk limits. |
| 5 | Market Making / Spread Capture (Passive Limit Grid) | 100.0 | -100.0 | -68.75 | BREAKS SYSTEM | Baseline bleed: avg 30d return <= -50% with max DD >= 50% on the Cent account. |
| 6 | VWAP Mean-Reversion & Bounce | 91.8 | -99.81 | 1.56 | DIRECT CONFLICT | Fires opposite to EMA200/MTF trend gates, causing cancellation or whipsaw churn. |
| 7 | SMC / ICT Liquidity Sweep + FVG Retest | 90.2 | -99.75 | 29.65 | DIRECT CONFLICT | Fires opposite to EMA200/MTF trend gates, causing cancellation or whipsaw churn. |
| 8 | Bollinger Band + RSI Mean Reversion | 83.4 | -99.58 | 4.33 | DIRECT CONFLICT | Fires opposite to EMA200/MTF trend gates, causing cancellation or whipsaw churn. |
| 9 | Support/Resistance Supply-Demand Zone Bounce | 57.1 | -97.83 | 17.08 | COMPLEMENTARY | Earns on ranging/HOLD days with controlled drawdown and realistic baseline EV. |
| 10 | Opening Range Breakout | 55.9 | -97.72 | 5.92 | SAME-DIRECTION OVERLAP | Same-direction trend overlap with EMA/MTF; does not earn enough on HOLD days to complement. |
| 11 | ATR Volatility Squeeze / Expansion Breakout | 45.0 | -95.11 | 12.86 | SAME-DIRECTION OVERLAP | Same-direction trend overlap with EMA/MTF; does not earn enough on HOLD days to complement. |
| 12 | Statistical Arbitrage / Gold-BTC Z-Score Spread | 32.5 | -89.88 | -5.39 | STRUCTURAL MISMATCH | Gold-BTC z-score needs a pairs engine and two-leg margin Cent MT5 does not provide. |
| 13 | Donchian / Turtle Channel Breakout | 29.8 | -92.18 | 20.32 | COMPLEMENTARY | Earns on ranging/HOLD days with controlled drawdown and realistic baseline EV. |
| 14 | Cross-Asset Momentum / Macro Regime Rotation | 3.8 | -85.41 | 12.02 | COMPLEMENTARY | Earns on ranging/HOLD days with controlled drawdown and realistic baseline EV. |
| 15 | Swing Carry / Position Trend Holding (H4/D1) | 0.0 | -67.06 | 15.43 | COMPLEMENTARY | Earns on ranging/HOLD days with controlled drawdown and realistic baseline EV. |
| 16 | EMA / MTF Trend Following | 0.0 | -57.47 | 23.08 | ALIGNED BASELINE | Same family as the live 6-gate bot; fires the same direction, redundant, not additive. |

## Per-scenario table (aggregate)

| Family | scenario | 30d ruin % | 1d ruin % | avg 30d ret % | median 30d ret % | max DD % | days >= +5% | days negative | HOLD/range EV % | trend EV % |
|---|---|---|---|---|---|---|---|---|---|---|
| EMA / MTF Trend Following | baseline | 0.0 | 0.0 | 23.08 | 22.35 | 7.71 | 4.69 | 19.2 | 0.0 | 1.82 |
| EMA / MTF Trend Following | wide_spread | 0.0 | 0.0 | -0.33 | -1.56 | 13.89 | 3.17 | 18.07 | 0.0 | -0.14 |
| EMA / MTF Trend Following | flash_spike | 0.1 | 0.0 | -63.23 | -68.41 | 66.31 | 1.75 | 20.58 | 0.0 | -13.96 |
| EMA / MTF Trend Following | whipsaw | 0.0 | 0.0 | -22.5 | -21.25 | 22.5 | 0.0 | 18.11 | 0.0 | -4.67 |
| EMA / MTF Trend Following | combined_worst | 0.0 | 0.0 | -57.47 | -62.16 | 57.47 | 0.0 | 14.88 | 0.0 | -20.26 |
| Donchian / Turtle Channel Breakout | baseline | 0.0 | 0.0 | 20.32 | 16.93 | 13.84 | 13.18 | 41.07 | 0.09 | 1.49 |
| Donchian / Turtle Channel Breakout | wide_spread | 0.0 | 0.0 | -5.21 | -7.05 | 22.52 | 12.87 | 42.88 | -0.68 | 0.76 |
| Donchian / Turtle Channel Breakout | flash_spike | 6.7 | 0.0 | -83.98 | -85.09 | 84.63 | 6.03 | 71.33 | -8.59 | -7.42 |
| Donchian / Turtle Channel Breakout | whipsaw | 0.0 | 0.0 | -58.94 | -58.94 | 58.94 | 0.0 | 100.0 | -2.93 | -2.93 |
| Donchian / Turtle Channel Breakout | combined_worst | 29.8 | 0.0 | -92.18 | -92.35 | 92.18 | 0.0 | 99.94 | -12.45 | -11.97 |
| Opening Range Breakout | baseline | 0.0 | 0.0 | 5.92 | 5.1 | 14.52 | 16.18 | 35.44 | -0.24 | 0.9 |
| Opening Range Breakout | wide_spread | 0.0 | 0.0 | -25.96 | -27.7 | 32.61 | 0.15 | 59.38 | -1.47 | -0.31 |
| Opening Range Breakout | flash_spike | 45.5 | 0.0 | -93.53 | -93.56 | 93.74 | 3.38 | 69.18 | -15.04 | -14.18 |
| Opening Range Breakout | whipsaw | 0.0 | 0.0 | -60.61 | -60.61 | 60.61 | 0.0 | 100.0 | -3.07 | -3.06 |
| Opening Range Breakout | combined_worst | 55.9 | 0.0 | -97.72 | -97.86 | 97.72 | 0.0 | 99.91 | -19.46 | -19.12 |
| VWAP Mean-Reversion & Bounce | baseline | 0.0 | 0.0 | 1.56 | 0.58 | 14.85 | 1.48 | 49.78 | 0.62 | -0.91 |
| VWAP Mean-Reversion & Bounce | wide_spread | 0.0 | 0.0 | -46.09 | -46.76 | 48.84 | 0.0 | 77.66 | -2.0 | -3.54 |
| VWAP Mean-Reversion & Bounce | flash_spike | 48.7 | 0.0 | -94.47 | -94.61 | 94.67 | 1.1 | 72.19 | -15.89 | -17.08 |
| VWAP Mean-Reversion & Bounce | whipsaw | 0.0 | 0.0 | -77.92 | -77.92 | 77.92 | 0.0 | 100.0 | -4.94 | -4.94 |
| VWAP Mean-Reversion & Bounce | combined_worst | 91.8 | 0.0 | -99.81 | -100.0 | 99.81 | 0.0 | 99.72 | -25.53 | -25.38 |
| Bollinger Band + RSI Mean Reversion | baseline | 0.0 | 0.0 | 4.33 | 3.12 | 14.68 | 7.78 | 48.58 | 0.77 | -0.89 |
| Bollinger Band + RSI Mean Reversion | wide_spread | 0.0 | 0.0 | -40.27 | -40.77 | 44.58 | 0.17 | 76.49 | -1.57 | -3.16 |
| Bollinger Band + RSI Mean Reversion | flash_spike | 44.7 | 0.0 | -92.97 | -93.27 | 93.22 | 2.67 | 73.94 | -14.12 | -15.21 |
| Bollinger Band + RSI Mean Reversion | whipsaw | 0.0 | 0.0 | -77.15 | -77.15 | 77.15 | 0.0 | 100.0 | -4.83 | -4.83 |
| Bollinger Band + RSI Mean Reversion | combined_worst | 83.4 | 0.0 | -99.58 | -100.0 | 99.58 | 0.0 | 99.81 | -23.45 | -23.68 |
| ATR Volatility Squeeze / Expansion Breakout | baseline | 0.0 | 0.0 | 12.86 | 11.76 | 14.45 | 14.28 | 39.47 | -0.07 | 1.19 |
| ATR Volatility Squeeze / Expansion Breakout | wide_spread | 0.0 | 0.0 | -14.98 | -16.42 | 26.8 | 9.7 | 52.76 | -1.03 | 0.28 |
| ATR Volatility Squeeze / Expansion Breakout | flash_spike | 30.3 | 0.0 | -89.31 | -90.09 | 89.69 | 5.83 | 71.11 | -11.88 | -10.62 |
| ATR Volatility Squeeze / Expansion Breakout | whipsaw | 0.0 | 0.0 | -59.51 | -59.51 | 59.51 | 0.0 | 100.0 | -2.98 | -2.98 |
| ATR Volatility Squeeze / Expansion Breakout | combined_worst | 45.0 | 0.0 | -95.11 | -95.16 | 95.11 | 0.0 | 99.88 | -15.2 | -15.33 |
| SMC / ICT Liquidity Sweep + FVG Retest | baseline | 0.0 | 0.0 | 29.65 | 28.91 | 15.17 | 8.57 | 60.02 | 1.67 | -0.45 |
| SMC / ICT Liquidity Sweep + FVG Retest | wide_spread | 0.0 | 0.0 | -23.37 | -24.98 | 38.5 | 6.71 | 65.95 | -0.51 | -2.66 |
| SMC / ICT Liquidity Sweep + FVG Retest | flash_spike | 50.2 | 0.0 | -95.14 | -95.39 | 95.47 | 6.16 | 78.64 | -16.51 | -17.99 |
| SMC / ICT Liquidity Sweep + FVG Retest | whipsaw | 0.0 | 0.0 | -75.55 | -75.55 | 75.55 | 0.0 | 100.0 | -4.61 | -4.61 |
| SMC / ICT Liquidity Sweep + FVG Retest | combined_worst | 90.2 | 0.0 | -99.75 | -100.0 | 99.75 | 0.0 | 99.81 | -26.41 | -25.7 |
| Support/Resistance Supply-Demand Zone Bounce | baseline | 0.0 | 0.0 | 17.08 | 16.41 | 10.66 | 5.64 | 51.0 | 1.06 | -0.36 |
| Support/Resistance Supply-Demand Zone Bounce | wide_spread | 0.0 | 0.0 | -21.67 | -22.34 | 30.82 | 0.01 | 62.56 | -0.55 | -1.9 |
| Support/Resistance Supply-Demand Zone Bounce | flash_spike | 37.8 | 0.0 | -90.5 | -91.23 | 90.9 | 2.05 | 74.88 | -12.28 | -13.41 |
| Support/Resistance Supply-Demand Zone Bounce | whipsaw | 0.0 | 0.0 | -67.03 | -67.03 | 67.03 | 0.0 | 100.0 | -3.65 | -3.65 |
| Support/Resistance Supply-Demand Zone Bounce | combined_worst | 57.1 | 0.0 | -97.83 | -97.97 | 97.83 | 0.0 | 99.87 | -19.08 | -18.09 |
| Statistical Arbitrage / Gold-BTC Z-Score Spread | baseline | 0.0 | 0.0 | -5.39 | -5.52 | 11.57 | 0.0 | 70.02 | 0.03 | -0.57 |
| Statistical Arbitrage / Gold-BTC Z-Score Spread | wide_spread | 0.0 | 0.0 | -39.17 | -39.46 | 40.98 | 0.0 | 84.47 | -1.89 | -2.5 |
| Statistical Arbitrage / Gold-BTC Z-Score Spread | flash_spike | 4.0 | 0.0 | -83.41 | -84.1 | 83.64 | 0.06 | 84.28 | -7.88 | -8.23 |
| Statistical Arbitrage / Gold-BTC Z-Score Spread | whipsaw | 0.0 | 0.0 | -48.62 | -48.62 | 48.62 | 0.0 | 100.0 | -2.21 | -2.21 |
| Statistical Arbitrage / Gold-BTC Z-Score Spread | combined_worst | 32.5 | 0.0 | -89.88 | -90.05 | 89.88 | 0.0 | 99.97 | -12.27 | -12.16 |
| Cross-Asset Momentum / Macro Regime Rotation | baseline | 0.0 | 0.0 | 12.02 | 11.06 | 8.35 | 0.0 | 56.42 | 0.15 | 0.76 |
| Cross-Asset Momentum / Macro Regime Rotation | wide_spread | 0.0 | 0.0 | 0.29 | -0.6 | 12.25 | 0.0 | 57.54 | -0.18 | 0.39 |
| Cross-Asset Momentum / Macro Regime Rotation | flash_spike | 1.0 | 0.0 | -81.36 | -82.53 | 81.69 | 0.07 | 78.93 | -7.28 | -6.91 |
| Cross-Asset Momentum / Macro Regime Rotation | whipsaw | 0.0 | 0.0 | -35.97 | -35.97 | 35.97 | 0.0 | 100.0 | -1.48 | -1.48 |
| Cross-Asset Momentum / Macro Regime Rotation | combined_worst | 3.8 | 0.0 | -85.41 | -85.33 | 85.41 | 0.0 | 100.0 | -8.23 | -8.21 |
| Swing Carry / Position Trend Holding (H4/D1) | baseline | 0.0 | 0.0 | 15.43 | 13.11 | 8.48 | 0.0 | 60.69 | 0.23 | 0.89 |
| Swing Carry / Position Trend Holding (H4/D1) | wide_spread | 0.0 | 0.0 | 9.87 | 9.7 | 9.62 | 0.0 | 60.83 | 0.08 | 0.78 |
| Swing Carry / Position Trend Holding (H4/D1) | flash_spike | 0.0 | 0.0 | -58.56 | -59.95 | 59.48 | 0.0 | 80.93 | -3.52 | -3.22 |
| Swing Carry / Position Trend Holding (H4/D1) | whipsaw | 0.0 | 0.0 | -33.62 | -33.62 | 33.62 | 0.0 | 100.0 | -1.36 | -1.36 |
| Swing Carry / Position Trend Holding (H4/D1) | combined_worst | 0.0 | 0.0 | -67.06 | -67.31 | 67.06 | 0.0 | 100.0 | -4.3 | -4.27 |
| Market Making / Spread Capture (Passive Limit Grid) | baseline | 0.0 | 0.0 | -68.75 | -69.14 | 69.45 | 0.17 | 86.69 | -3.35 | -6.51 |
| Market Making / Spread Capture (Passive Limit Grid) | wide_spread | 51.2 | 0.0 | -97.9 | -97.88 | 97.89 | 0.0 | 99.83 | -23.7 | -26.55 |
| Market Making / Spread Capture (Passive Limit Grid) | flash_spike | 59.7 | 0.0 | -97.83 | -97.97 | 97.88 | 0.24 | 92.11 | -21.25 | -23.88 |
| Market Making / Spread Capture (Passive Limit Grid) | whipsaw | 0.0 | 0.0 | -92.33 | -92.37 | 92.35 | 0.0 | 100.0 | -8.82 | -10.26 |
| Market Making / Spread Capture (Passive Limit Grid) | combined_worst | 100.0 | 0.0 | -100.0 | -100.0 | 100.0 | 0.0 | 99.85 | -43.73 | -44.05 |
| Hyper-Scalping M1 Momentum | baseline | 100.0 | 98.2 | -100.0 | -100.0 | 100.0 | 3.7 | 96.03 | -96.19 | 249.45 |
| Hyper-Scalping M1 Momentum | wide_spread | 100.0 | 99.9 | -100.0 | -100.0 | 100.0 | 0.1 | 99.9 | -100.0 | -94.05 |
| Hyper-Scalping M1 Momentum | flash_spike | 100.0 | 99.3 | -100.0 | -100.0 | 100.0 | 0.59 | 99.41 | -89.81 | 8.12 |
| Hyper-Scalping M1 Momentum | whipsaw | 100.0 | 100.0 | -100.0 | -100.0 | 100.0 | 0.0 | 100.0 | -100.0 | -100.0 |
| Hyper-Scalping M1 Momentum | combined_worst | 100.0 | 100.0 | -100.0 | -100.0 | 100.0 | 0.0 | 100.0 | -100.0 | -100.0 |
| High-Leverage News Straddle / Event Breakout | baseline | 100.0 | 75.5 | -100.0 | -100.0 | 100.0 | 20.04 | 79.89 | -33.54 | 9.0 |
| High-Leverage News Straddle / Event Breakout | wide_spread | 100.0 | 93.6 | -100.0 | -100.0 | 100.0 | 4.47 | 95.44 | -85.75 | -83.85 |
| High-Leverage News Straddle / Event Breakout | flash_spike | 100.0 | 76.7 | -100.0 | -100.0 | 100.0 | 26.14 | 73.85 | 199.91 | 468.52 |
| High-Leverage News Straddle / Event Breakout | whipsaw | 100.0 | 100.0 | -100.0 | -100.0 | 100.0 | 0.0 | 100.0 | -100.0 | -100.0 |
| High-Leverage News Straddle / Event Breakout | combined_worst | 100.0 | 100.0 | -100.0 | -100.0 | 100.0 | 0.0 | 100.0 | -100.0 | -100.0 |
| Martingale / Recovery Grid | baseline | 92.8 | 6.6 | -83.34 | -100.0 | 99.45 | 48.75 | 43.88 | 4.22 | -30.17 |
| Martingale / Recovery Grid | wide_spread | 99.1 | 35.1 | -99.97 | -100.0 | 99.98 | 11.75 | 83.32 | -42.73 | -66.84 |
| Martingale / Recovery Grid | flash_spike | 99.9 | 21.7 | -99.99 | -100.0 | 100.0 | 26.5 | 69.02 | -30.53 | -53.88 |
| Martingale / Recovery Grid | whipsaw | 100.0 | 28.6 | -100.0 | -100.0 | 100.0 | 7.44 | 88.22 | -50.27 | -75.71 |
| Martingale / Recovery Grid | combined_worst | 100.0 | 62.4 | -100.0 | -100.0 | 100.0 | 0.18 | 99.58 | -84.92 | -93.02 |
| Aggressive Trend Pyramiding | baseline | 0.0 | 0.0 | 143838.97 | 144589.28 | 64.65 | 64.79 | 32.34 | 24.19 | 65.71 |
| Aggressive Trend Pyramiding | wide_spread | 10.2 | 0.0 | 46181.54 | 30931.35 | 88.77 | 48.51 | 48.95 | 4.58 | 50.09 |
| Aggressive Trend Pyramiding | flash_spike | 100.0 | 48.4 | -100.0 | -100.0 | 100.0 | 33.23 | 66.77 | -29.16 | 5.45 |
| Aggressive Trend Pyramiding | whipsaw | 100.0 | 0.0 | -100.0 | -100.0 | 100.0 | 0.0 | 100.0 | -50.87 | -51.36 |
| Aggressive Trend Pyramiding | combined_worst | 100.0 | 54.5 | -100.0 | -100.0 | 100.0 | 0.0 | 99.95 | -79.83 | -79.33 |

## Top breakers

- Hyper-Scalping M1 Momentum: combined 30d ruin 100.0%, baseline avg 30d return -100.0%. All-in M1 sizing breaches Cent margin and ruins the 2,000 THB account.
- High-Leverage News Straddle / Event Breakout: combined 30d ruin 100.0%, baseline avg 30d return -100.0%. Max-margin news straddle overleverages Cent equity and causes ruin.
- Martingale / Recovery Grid: combined 30d ruin 100.0%, baseline avg 30d return -83.34%. Martingale doublings breach risk limits and drive 30-day ruin.
- Aggressive Trend Pyramiding: combined 30d ruin 100.0%, baseline avg 30d return 143838.97%. Per-trade risk at or above 8-10% of equity breaks Cent risk limits.

## Top complements

- Support/Resistance Supply-Demand Zone Bounce: HOLD/range EV 1.06%, baseline max DD 10.66%. Earns on ranging/HOLD days with controlled drawdown and realistic baseline EV.
- Swing Carry / Position Trend Holding (H4/D1): HOLD/range EV 0.23%, baseline max DD 8.48%. Earns on ranging/HOLD days with controlled drawdown and realistic baseline EV.
- Cross-Asset Momentum / Macro Regime Rotation: HOLD/range EV 0.15%, baseline max DD 8.35%. Earns on ranging/HOLD days with controlled drawdown and realistic baseline EV.

## Red-Team verdict on the +5%/day hard-floor KPI

A hard +5%/day floor is not supported: even the best baseline family hits +5% on only 64.79% of days (Aggressive Trend Pyramiding). Risk-sized families at 1.2-1.5% hit +5% on only 16.18% of days (Opening Range Breakout). Chasing +5% in one TP at RR 2 needs about 2.5% equity risk per trade, and the high-leverage families that reach +5% more often show mean baseline 30d ruin of 73.2%. A hard daily floor therefore pushes sizing toward ruin-type behaviour.

- Best baseline share of days >= +5%: 64.79% (Aggressive Trend Pyramiding).
- Best risk-sized (<=2%) family share of days >= +5%: 16.18% (Opening Range Breakout).
- Equity risk needed to print +5% from one RR=2 winner: 2.5%.
- High-leverage families mean baseline 30d ruin: 73.2%.

## Modelling limitations / honesty notes

- This is a parametric Monte Carlo, not a tick replay of the live 6-gate bot.
- Win rates, RR, and SL distances are literature-typical priors fixed in PLAN.md before seeing results; they were not tuned.
- Prices stay constant at the GB-114 marks (XAUUSDc 3668.08 / 0.25, BTCUSDc 46262.18 / 12.0).
- Family 9 is scored on each labelled symbol path but always charges both gold and BTC spreads.
- Family 12 never receives a maker rebate; both legs pay retail spread.
- Family 1 takes zero trades on ranging days to represent 6-gate HOLD.
- Ruined paths are counted as -100% in average and median 30-day return.
- Max drawdown is the mean of path-level peak-to-trough drawdowns.
- Swap drag on family 11 is a small overnight cost, not a full broker swap table. Position trend holding does not require a funding edge.
- Classification uses explicit thresholds in `classify_strategy`. Combined-worst ruin is reported as a stress metric and is not the BREAKS trigger.
- Precedence: BREAKS SYSTEM, STRUCTURAL MISMATCH, ALIGNED BASELINE, DIRECT CONFLICT, COMPLEMENTARY, SAME-DIRECTION OVERLAP.
- ALIGNED BASELINE is the live 6-gate analogue: same direction, redundant, not additive. DIRECT CONFLICT is reserved for opposite-to-EMA/MTF families.
- Aggressive Trend Pyramiding baseline avg 30d return is model-consistent compounding: 10% risk, winners scaled by (1+pyramid_units)=2, 6 trades/day, 30 days, lots grow with equity, and the 1:2000 margin cap does not bind at these sizes. It assumes every pyramid add-on fills at the full TP, with no liquidity or slippage limit, and is not a realistic live forecast.
- News-straddle flash_spike HOLD EV can print large positive daily means because max-margin lots times 50% of a 1.5-8% spike dominate survivor-day averages, even though 100% of paths still ruin by day 30. That EV is not a tradable edge.
