# GB-112 Go Phase 1 spec (go-trader/)

Goal: hybrid Go port, Phase 1, SHADOW / READ-ONLY. Work ONLY inside this folder go-trader/.
HARD RULES:
- Do NOT modify any file outside go-trader/ (no Python files, no profiles/, no docker-compose, no journal*).
- Do NOT restart/stop/recreate any container (agentic_squad_agent_cent, x_radar_sidecar, agentic_mt5_bridge). Do not touch Herdr tabs t4c / t4f.
- Do NOT git commit or push (the coordinator does that).
- Go host is NOT installed on Windows: run Go via Docker, e.g.
  docker run --rm -v D:/workspace/open-uppu/trader/daytrad/go-trader:/src -w /src golang:1.23-alpine sh -c "go test ./... "
  (race detector needs gcc; alpine may lack it -> use 'go test -v ./...' if -race unsupported, or golang:1.23 image).
- MT5 bridge is READ-ONLY: only HTTP GET /api/mt5/bars, /api/mt5/quotes, /api/mt5/status. Never POST, never queue_command.
- When finished, send a handoff note back via hc-note (e.g. hc-note add ... addressed to grok-bot, mentioning GB-112) summarizing files, test results, anything unfinished.

Python references (read-only): ../agents/entry_readiness.py, ../agents/chart_patterns.py, ../agents/base_agent.py (gate funcs _chase_block_reason, _sr_obstacle_block_reason), ../core/indicators.py, ../radar_sidecar/radar_worker.py, ../mt5/bridge_server.py.
Parity fixtures generated from Python: fixtures/python_parity.json (pattern cases head_shoulders, inverse_head_shoulders, bull_flag, bear_flag, ascending_triangle, descending_triangle, symmetrical_triangle, flat, live_XAUUSDc, live_BTCUSDc with bars + expected result + snapshot + scored). Generator script fixtures/gen_parity.py (do not need to rerun).

## Deliverables
Module: daytrad/go-trader (go.mod, Go 1.23), stdlib only.

1. internal/patterns: port of chart_patterns.py exactly (MIN_BARS=30, LOOKBACK=120, PIVOT_WIDTH=2, fractal pivots, H&S, inverse H&S, triangles asc/desc/sym, bull/bear flag, best confidence, threshold 0.55, round confidence 3 decimals). FormatTag -> "แพทเทิร์น: <label_th> (<bias>)". Fail-open: bad input returns nil, never panics. Parity tests vs fixtures (same name, bias, confidence within 0.001).

2. internal/readiness: port entry readiness.
   - Indicators on last 50 bars (snapshot_from_df): EMA span adjust=False (alpha=2/(span+1), seed = first value); ATR14 = simple rolling mean of TR, bfill; RSI14 = simple rolling mean of gains/losses, loss 0 -> 0.00001, bfill else 50.
   - Strategy conditions mtf_cross / macro_trend / rsi_confirm per side exactly as _side_flags; bias _choose_bias.
   - Live gates (6 gates total typically): news (status NEWS_BLACKOUT_ACTIVE -> missing; status in PORTFOLIO_RISK_BUDGET_REACHED/LOCKED -> not_evaluated; truthy status -> passed), sr_obstacle and chase computed on the FULL df (<=250 bars) with indicators computed on full df, using _sr_obstacle_block_reason (closed bars df[:-1].tail(80), swing window 5, room < 1.0*ATR) and _chase_block_reason (limit max_chase_atr=2.0). entry_quality disabled unless timeframe M5 (note disabled). spread/ml not_evaluated unless status says otherwise (see POST_SPREAD_STATUSES / POST_ML_STATUSES). readiness_pct = round(100*passed/total) (Python round half-even -> use math equivalent).
   - Market closed / early exit handling as emit_entry_readiness.
   - Single-line Thai formatter format_readiness_log_line exactly: "[ENTRY-READINESS] HH:MM SYM BIAS 67% (4/6) | ✓เทรนด์ ✓RSI ... ✗โมเมนตัม | HOLD | ขาด โมเมนตัม, ไล่ราคา" + optional " | ⚠ข่าวด่วน: ..." + optional " | แพทเทิร์น: ...". Symbol shortening _short_readiness_symbol. Time in Asia/Bangkok.
   - JSONL writer append_readiness_jsonl: ensure_ascii=True (escape non-ASCII as \uXXXX), non-finite -> null.
   - Fail-open x_radar_signal.json reader read_x_radar_note (expiry, caution/pause, headline truncated 70 chars, "⚠ข่าวด่วน: ").
   - JSONL record schema same keys as Python.

3. internal/radar: port radar_worker.py: ForexFactory XML + CoinDesk RSS parsing, keyword classification (word boundaries, pause keywords), FF USD high/medium impact rules, external item normalization, merge stronger, build_signal (updated_at/expires_at ISO Z seconds, fail_open true, TTL default 900), atomic write (tmp + rename), external feed file x_external_feed.json, HTTP /health and POST /ingest (same payload shapes and responses), outbound webhook with X-Webhook-Signature sha256=HMAC and Authorization Bearer when secret set, dedup by headline with cooldown 1800s. Env names identical (X_RADAR_JOURNAL_DIR, X_RADAR_RSS_INTERVAL_SEC, X_RADAR_TTL_SEC, X_RADAR_WEBHOOK_*). Tests use httptest servers, no real network needed.

4. internal/mt5client: read-only GET client: Bars(symbol, timeframe) -> /api/mt5/bars?symbol=..&timeframe=.., Quote(symbol) -> /api/mt5/quotes, Status -> /api/mt5/status. Timeout 3s. Parse bars fields timestamp/open/high/low/close/volume (timestamp may be number). Tests with httptest; assert only GET is used.

5. cmd/scanner: shadow-mode scanner. Flags: --bridge (default http://agentic_mt5_bridge:8000, env MT5_BRIDGE_URL), --symbols XAUUSDc,BTCUSDc, --timeframe M15, --interval 5s, --once, --journal (dir containing x_radar_signal.json; default ./out), --write-jsonl (default false; writes only under go-trader/out or given dir, never into live journal_cent). Each scan: GET bars (250), compute readiness (decision HOLD, reason shadow scan; status WAITING_FOR_SETUP unless data missing/stale), detect pattern, read radar note, print the Thai ENTRY-READINESS line plus pattern info. Errors are printed and never crash (fail-open). Never places orders.

6. cmd/radar: Go sidecar binary, flags --port (default 8096 so it never collides with live 8095), --journal dir, --once (one cycle then exit). 

7. Dockerfile multi-stage: golang:1.23-alpine build (CGO_ENABLED=0, -trimpath -ldflags "-s -w") -> alpine:3.20 with ca-certificates, both /usr/local/bin/scanner and /usr/local/bin/radar. .dockerignore.

8. README.md in go-trader: how to test/build/run shadow scanner.

## Verification the agent must run before handoff
- go vet ./... and go test -v ./... (and -race if supported) all pass.
- go build ./... ok.
- docker build -t daytrad-go-phase1 .

