# GB-116 PLAN: Stress-test 16 strategy families + conflict / red-team audit

Closed loop: (1) plan, (2) define outcomes, (3) write unit tests / verification criteria, (4) execute, (5) verify, (6) fix and re-verify until all pass.

Work stays inside `research/stress_test_all_strategies`. Read-only reuse of `../stress_test_100pct/simulator.py` cent math, prices, spreads, and scenario flags. No Docker, no git, no live-bot edits.

## 1. Plan

### Account and contract math (Exness Standard Cent)
- Start equity: 5,800 USC. Min lot 0.01. Leverage 1:2000. Stop-out when equity <= 0.
- XAUUSDc: 1 oz/lot, so 1.00 lot = 100 USC per 1 USD move. Price 3668.08, spread 0.25.
- BTCUSDc: 0.01 BTC/lot, so 1.00 lot = 1 USC per 1 USD move. Price 46262.18, spread 12.0.
- `pnl_usc = lots * contract * price_move_usd * 100`.
- Margin: `lots * contract * price / 2000 * 100`. Lots floored to 0.01. Cap 200 lots (same as GB-114).

### Monte Carlo
- 500 paths per strategy x symbol x scenario.
- Deterministic seed 20261221. Horizon 30 trading days.
- Aggregates = mean of XAUUSDc and BTCUSDc.
- Scenarios: `baseline`, `wide_spread` (3x-10x), `flash_spike` (gap through SL + slippage), `whipsaw` (forced fakeout losses), `combined_worst` (all three).

### Regime model
Each path-day is trending or ranging. Scenario probabilities of a trend day:
- baseline 0.38, wide_spread 0.32, flash_spike 0.28, whipsaw 0.18, combined_worst 0.15.
Trend-following families get a win-rate bonus on trend days and a penalty on range days.
Mean-reversion families get the opposite.
The 6-gate EMA/MTF bot (family 1) HOLDs on ranging days (zero trades). Other families may still trade, so the audit can measure HOLD-day EV.

### Sizing
Families 1-12 use risk-based lots: `lots = (equity * risk) / (sl_dist * usc_per_1usd_per_lot)`, then margin-capped and floored to 0.01.
Families 13-16 use the aggressive / high-leverage models from GB-114 (all-in scalp, max-margin news straddle, martingale doublings, 10% risk pyramiding).

### Two-leg families
- Family 9 (Gold-BTC z-score): each trade pays both symbols' spreads; PnL uses both contract sizes.
- Family 12 (passive MM grid): each round-trip pays the full retail spread; no rebate.

### Conflict classification (explicit code, tested)
Every family maps to exactly one verdict, in this precedence:
1. BREAKS SYSTEM — design flags (all_in, max_margin, martingale, per-trade risk >= 8%) OR baseline 30d ruin >= 20% OR baseline bleed (avg 30d return <= -50% and max DD >= 50%). Combined-worst ruin is a stress metric, not the BREAKS trigger.
2. STRUCTURAL MISMATCH — needs rebates, exchange MM, or a pairs/multi-asset engine not available on Exness Cent MT5. Swing/H4 holding is not a funding mismatch; swap is a modelled cost.
3. ALIGNED BASELINE — EMA/MTF family 1 is the live 6-gate analogue: same direction, redundant, not additive.
4. DIRECT CONFLICT — fires opposite to EMA200/MTF trend gates.
5. COMPLEMENTARY — positive HOLD/ranging EV, controlled baseline drawdown, low baseline ruin, realistic positive baseline EV.
6. SAME-DIRECTION OVERLAP — trend families that overlap EMA/MTF but do not qualify as complementary.

### Deliverables
`all_strategies_sim.py`, `test_all_strategies_sim.py`, `results.json`, `CONFLICT_AUDIT.md`, this `PLAN.md`.

### Execution commands
```
D:\Python312\python.exe -m pytest -q -p no:cacheprovider test_all_strategies_sim.py
D:\Python312\python.exe all_strategies_sim.py 500
```
Run the 500-path simulation twice and confirm identical metrics (runtime excluded).

## 2. Outcomes

1. All 16 families are simulated on both symbols and all 5 scenarios.
2. Cent PnL, margin, min-lot, and stop-out match the GB-114 contract math.
3. Same seed produces identical equity paths and identical `results.json` metrics.
4. Metrics exist per strategy/symbol/scenario and as XAU/BTC means: 30d ruin %, ruin 1d %, avg 30d return % (ruined paths = -100%), median 30d return %, max drawdown %, share of days >= +5%, share of days negative, EV on ranging/HOLD days, EV on trending days.
5. Every family has exactly one reported verdict and a 1-line reason.
6. `CONFLICT_AUDIT.md` contains the parameter table, ranked table sorted by combined-worst 30d ruin %, per-scenario table, top breakers, top complements, KPI red-team verdict, and honesty notes.
7. pytest passes 100%. `python all_strategies_sim.py 500` exits 0 and writes both report files.

## 3. Unit tests / verification criteria (written before coding)

`test_all_strategies_sim.py` must cover:

### Contract math
- `pnl_usc(1.0, 1.0, "XAUUSDc") == 100`
- `pnl_usc(1.0, 1.0, "BTCUSDc") == 1`
- `pnl_usc(0.01, 1.0, "XAUUSDc") == 1`
- Gold PnL is not `lots * price_move`
- Margin uses leverage 2000
- `round_lot` floors to 0.01 and drops below min lot to 0
- Stop-out at equity <= 0

### Lot sizing
- Risk-based lots scale with equity and shrink when SL widens
- Lots never exceed margin capacity
- Lots below 0.01 become min lot only if margin allows; otherwise the path is stuck/ruined
- Aggressive families 13-16 are flagged high-leverage / all-in / martingale / 10% risk

### All 16 families
- `STRAT_ORDER` has exactly 16 ids matching the prompt list
- Each family runs on XAUUSDc and BTCUSDc for 5 days x 20 paths without NaN
- Equity stays >= 0
- Families 9 and 12 charge two spread legs

### Adversarial scenarios
- `scenario_flags` matches GB-114
- Wide spread 3-10x increases loss vs baseline spread
- Flash spike gap + slippage exceeds a typical SL
- Combined worst enables wide + spike + whip
- Hostile scenarios do not improve martingale 30d ruin vs baseline (small MC)

### Regime logic
- Trend-day probability is scenario-dependent and lower in whipsaw / combined
- Trend families have higher win probability on trend days than range days
- Mean-reversion families have higher win probability on range days than trend days
- Family 1 takes zero trades on ranging days (HOLD)

### Metrics
- Ruined path 30d return is -100%
- Average 30d return uses mean(final/start - 1) with that ruin convention
- Max drawdown is in [0, 100]
- Day-share metrics are in [0, 100]
- HOLD/ranging EV and trending EV are both reported

### Conflict audit
- Classifier returns exactly one reported verdict
- One test per verdict using synthetic flags/metrics:
  - all-in / max-margin / martingale / risk >= 8% / baseline bleed -> BREAKS SYSTEM
  - needs rebates / pairs engine -> STRUCTURAL MISMATCH
  - opposite to EMA/MTF -> DIRECT CONFLICT
  - positive HOLD EV, controlled DD, low ruin, realistic EV -> COMPLEMENTARY
  - EMA/MTF analogue -> ALIGNED BASELINE
  - same-direction trend that is not complementary -> SAME-DIRECTION OVERLAP
- Controlled-risk family with 0% baseline ruin and high combined-worst ruin is NOT BREAKS
- EMA/MTF is not DIRECT CONFLICT
- Precedence: baseline ruin / design break beats structural mismatch
- Every live family classification is one of the four and includes a 1-line reason

### Reproducibility
- Same seed, same strategy/symbol/scenario -> identical equity
- Different seed -> different equity
- `run_all` small-n twice -> identical aggregate metrics

### End-to-end verification (after coding)
- pytest 100% pass
- `all_strategies_sim.py 500` writes `results.json` and `CONFLICT_AUDIT.md`
- Second 500-path run produces identical metrics

## Parameter table (fixed before seeing results; not tuned)

| # | id | trades/day | p | RR | SL frac | risk | style | justification |
|---|---|---|---|---|---|---|---|---|
| 1 | ema_mtf_trend | 3 | 0.42 | 2.0 | 0.0020 | 1.5% | trend, HOLD on range | Closest to live 6-gate bot. Honest WR ~38-48% from later re-runs, not the retracted 74%. 1.5% matches live risk. |
| 2 | donchian_turtle | 2 | 0.37 | 2.5 | 0.0035 | 1.5% | trend | Classic Turtle: low WR, high RR, wide channel stop. |
| 3 | orb_session | 2 | 0.41 | 1.8 | 0.0022 | 1.5% | trend | London/NY gold OR BTC UTC day-open; 1-2 breaks/day. |
| 4 | vwap_mr | 4 | 0.53 | 1.1 | 0.0016 | 1.2% | mean-rev | Intraday VWAP fades; modest RR, tighter stop. |
| 5 | bb_rsi_mr | 4 | 0.51 | 1.2 | 0.0018 | 1.2% | mean-rev | Controlled-risk BB+RSI, unlike GB-114 15% RSI fade. |
| 6 | atr_squeeze | 2 | 0.38 | 2.2 | 0.0028 | 1.5% | trend | Squeeze breakouts fail often; expansion RR > 2. |
| 7 | smc_fvg | 3 | 0.43 | 2.0 | 0.0018 | 1.5% | structure fade | Sweep + FVG retest; often fades the impulse the EMA bot follows. |
| 8 | sr_zone_bounce | 3 | 0.49 | 1.5 | 0.0020 | 1.2% | mean-rev | Zone bounce; S&R is already a live gate, so not automatically opposite. |
| 9 | stat_arb_zscore | 2 | 0.54 | 1.0 | 0.0025 | 1.0% | pairs MR | Two legs, two spreads, no rebate. Needs a pairs engine Cent MT5 does not provide. |
| 10 | cross_asset_mom | 1 | 0.44 | 2.0 | 0.0040 | 1.5% | trend | One daily rotation into the stronger of gold vs BTC. |
| 11 | swing_carry | 1 | 0.40 | 2.5 | 0.0080 | 1.5% | trend | H4/D1 hold; wide SL; swap is a modelled cost, not a required funding edge. |
| 12 | mm_spread_grid | 16 | 0.56 | 0.7 | 0.0010 | 0.8% | inventory | Retail pays spread both ways; no maker rebate on Exness Cent. |
| 13 | hyper_scalp_m1 | 60 | 0.55 | 1.0 | 0.0006 | all-in | trend | GB-114 aggressive M1 all-in. |
| 14 | news_straddle | 2 | 0.40 | 2.0 | 0.0010 | max margin | trend | GB-114 both-leg news straddle. |
| 15 | martingale_grid | 20 | 0.52 | 1.0 | 0.0015 | 2% x2^n | mean-rev | GB-114 recovery grid, max 10 doublings. |
| 16 | trend_pyramiding | 6 | 0.36 | 2.2 | 0.0025 | 10% | trend | GB-114 one add-on; winners and spike losses scale by 2. |

Swap drag for family 11: 0.8 USC per 1.00 lot per day on gold-equivalent exposure, scaled by contract. Family 12 win still pays full spread (no capture of the quoted spread as income).
