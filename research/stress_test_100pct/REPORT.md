# Stress-test: 100%/day theories from 2,000 THB (5,800 USC)

Monte Carlo 500 paths per strategy/symbol/scenario, seed 20261221, 30 days, runtime 4.73s. Aggregate = mean of XAUUSDc and BTCUSDc.

| # | Theory | ruin 1d % (combined) | ruin 30d % (combined) | ruin 30d % (baseline) | reach 50x % (baseline) | reach 50x % (combined) | primary killer |
|---|---|---|---|---|---|---|---|
| 1 | High-Leverage News Straddle | 100.0 | 100.0 | 99.7 | 0.3 | 0.0 | fakeout / whipsaw chop |
| 2 | Hyper-Scalping M1 All-In | 100.0 | 100.0 | 98.1 | 1.9 | 0.0 | wide spread 3-10x |
| 3 | Martingale / Recovery Grid | 70.6 | 100.0 | 98.5 | 0.0 | 0.0 | combined realistic worst-case day |
| 4 | Aggressive Trend Pyramiding | 50.4 | 100.0 | 0.0 | 95.8 | 0.0 | combined realistic worst-case day |
| 5 | RSI Extreme Fade (High Lev) | 48.6 | 100.0 | 38.2 | 0.2 | 0.0 | flash news spike + slippage |

## Per symbol

### Martingale / Recovery Grid
| symbol | scenario | ruin1d% | ruin5d% | ruin30d% | 50x% | median days to ruin |
|---|---|---|---|---|---|---|
| XAUUSDc | baseline | 9.6 | 44.6 | 98.0 | 0.0 | 6.0 |
| XAUUSDc | wide_spread | 12.6 | 55.6 | 100.0 | 0.0 | 5.0 |
| XAUUSDc | flash_spike | 22.0 | 78.2 | 100.0 | 0.0 | 3.0 |
| XAUUSDc | whipsaw | 43.2 | 97.6 | 100.0 | 0.0 | 2.0 |
| XAUUSDc | combined_worst | 53.0 | 100.0 | 100.0 | 0.0 | 1.0 |
| BTCUSDc | baseline | 9.6 | 51.8 | 99.0 | 0.0 | 5.0 |
| BTCUSDc | wide_spread | 64.8 | 99.6 | 100.0 | 0.0 | 1.0 |
| BTCUSDc | flash_spike | 36.0 | 91.4 | 100.0 | 0.0 | 2.0 |
| BTCUSDc | whipsaw | 43.8 | 96.8 | 100.0 | 0.0 | 2.0 |
| BTCUSDc | combined_worst | 88.2 | 100.0 | 100.0 | 0.0 | 1.0 |

### High-Leverage News Straddle
| symbol | scenario | ruin1d% | ruin5d% | ruin30d% | 50x% | median days to ruin |
|---|---|---|---|---|---|---|
| XAUUSDc | baseline | 84.2 | 97.6 | 99.4 | 0.6 | 1.0 |
| XAUUSDc | wide_spread | 84.4 | 99.6 | 100.0 | 0.0 | 1.0 |
| XAUUSDc | flash_spike | 71.2 | 91.0 | 91.0 | 9.0 | 1.0 |
| XAUUSDc | whipsaw | 100.0 | 100.0 | 100.0 | 0.0 | 1.0 |
| XAUUSDc | combined_worst | 100.0 | 100.0 | 100.0 | 0.0 | 1.0 |
| BTCUSDc | baseline | 64.6 | 95.2 | 100.0 | 0.0 | 1.0 |
| BTCUSDc | wide_spread | 96.0 | 100.0 | 100.0 | 0.0 | 1.0 |
| BTCUSDc | flash_spike | 73.0 | 93.8 | 93.8 | 6.2 | 1.0 |
| BTCUSDc | whipsaw | 100.0 | 100.0 | 100.0 | 0.0 | 1.0 |
| BTCUSDc | combined_worst | 100.0 | 100.0 | 100.0 | 0.0 | 1.0 |

### Hyper-Scalping M1 All-In
| symbol | scenario | ruin1d% | ruin5d% | ruin30d% | 50x% | median days to ruin |
|---|---|---|---|---|---|---|
| XAUUSDc | baseline | 96.2 | 96.2 | 96.2 | 3.8 | 1.0 |
| XAUUSDc | wide_spread | 100.0 | 100.0 | 100.0 | 0.0 | 1.0 |
| XAUUSDc | flash_spike | 96.0 | 96.0 | 96.0 | 4.0 | 1.0 |
| XAUUSDc | whipsaw | 99.2 | 99.2 | 99.2 | 0.8 | 1.0 |
| XAUUSDc | combined_worst | 100.0 | 100.0 | 100.0 | 0.0 | 1.0 |
| BTCUSDc | baseline | 99.8 | 100.0 | 100.0 | 0.0 | 1.0 |
| BTCUSDc | wide_spread | 100.0 | 100.0 | 100.0 | 0.0 | 1.0 |
| BTCUSDc | flash_spike | 99.6 | 100.0 | 100.0 | 0.0 | 1.0 |
| BTCUSDc | whipsaw | 100.0 | 100.0 | 100.0 | 0.0 | 1.0 |
| BTCUSDc | combined_worst | 100.0 | 100.0 | 100.0 | 0.0 | 1.0 |

### Aggressive Trend Pyramiding
| symbol | scenario | ruin1d% | ruin5d% | ruin30d% | 50x% | median days to ruin |
|---|---|---|---|---|---|---|
| XAUUSDc | baseline | 0.0 | 0.0 | 0.0 | 97.4 | None |
| XAUUSDc | wide_spread | 0.0 | 0.0 | 0.0 | 80.0 | None |
| XAUUSDc | flash_spike | 49.8 | 95.6 | 99.2 | 0.8 | 1.0 |
| XAUUSDc | whipsaw | 0.0 | 0.0 | 100.0 | 0.0 | 9.0 |
| XAUUSDc | combined_worst | 50.0 | 97.6 | 100.0 | 0.0 | 1.5 |
| BTCUSDc | baseline | 0.0 | 0.0 | 0.0 | 94.2 | None |
| BTCUSDc | wide_spread | 0.0 | 0.0 | 18.8 | 1.0 | 25.0 |
| BTCUSDc | flash_spike | 50.0 | 97.2 | 99.8 | 0.2 | 1.0 |
| BTCUSDc | whipsaw | 0.0 | 0.0 | 100.0 | 0.0 | 12.0 |
| BTCUSDc | combined_worst | 50.8 | 97.6 | 100.0 | 0.0 | 1.0 |

### RSI Extreme Fade (High Lev)
| symbol | scenario | ruin1d% | ruin5d% | ruin30d% | 50x% | median days to ruin |
|---|---|---|---|---|---|---|
| XAUUSDc | baseline | 0.0 | 0.0 | 21.0 | 0.4 | 25.0 |
| XAUUSDc | wide_spread | 0.0 | 0.0 | 98.8 | 0.0 | 15.0 |
| XAUUSDc | flash_spike | 49.4 | 98.0 | 100.0 | 0.0 | 2.0 |
| XAUUSDc | whipsaw | 0.0 | 74.0 | 100.0 | 0.0 | 5.0 |
| XAUUSDc | combined_worst | 48.8 | 100.0 | 100.0 | 0.0 | 2.0 |
| BTCUSDc | baseline | 0.0 | 0.0 | 55.4 | 0.0 | 25.0 |
| BTCUSDc | wide_spread | 0.0 | 24.4 | 100.0 | 0.0 | 6.0 |
| BTCUSDc | flash_spike | 48.8 | 96.2 | 100.0 | 0.0 | 2.0 |
| BTCUSDc | whipsaw | 0.0 | 14.0 | 100.0 | 0.0 | 6.0 |
| BTCUSDc | combined_worst | 48.4 | 100.0 | 100.0 | 0.0 | 2.0 |

## Kelly / compounding

~~~
{
  "p_survive_30d_if_double_or_nothing_daily_p0.5": 0.0,
  "p_survive_30d_if_double_or_nothing_daily_p0.55": 0.0,
  "p_survive_30d_if_double_or_nothing_daily_p0.6": 0.0,
  "days_to_50x_at_100pct_per_day": 5.64,
  "days_to_50x_at_5pct_per_day": 80.2,
  "multiple_30d_at_50pct_per_day": 191751.1,
  "multiple_30d_at_10pct_per_day": 17.45,
  "multiple_30d_at_5pct_per_day": 4.32
}
~~~
