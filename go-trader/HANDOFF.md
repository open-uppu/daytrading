# GB-112 Go Phase 1 handoff

Shadow / read-only Go port lives entirely under `go-trader/`. No Python, compose, journal, or live container changes. No git commit or push. MT5 client is GET-only.

## Files
- `go.mod` (module `daytrad/go-trader`, Go 1.23, stdlib only)
- `internal/patterns` — chart pattern port + parity tests vs `fixtures/python_parity.json`
- `internal/readiness` — indicators, Strategy D score, live gates, Thai log line, JSONL, radar note
- `internal/radar` — ForexFactory/CoinDesk parse, classify/merge, signal write, `/health` + `POST /ingest`, webhook HMAC
- `internal/mt5client` — GET `/api/mt5/bars`, `/quotes`, `/status`, 3s timeout
- `cmd/scanner` — shadow scanner (`--once`, `--write-jsonl` default false)
- `cmd/radar` — sidecar binary, default port 8096
- `Dockerfile`, `.dockerignore`, `README.md`

## Verification defect fixes
1. Scanner stale check now uses `changed_at` or `received_at` from GET `/api/mt5/bars` with a 90s limit, matching Python `MarketDataStale`. Bar open timestamps are not used.
2. Pattern tag is printed once, appended to the `[ENTRY-READINESS]` line.
3. Radar `fetchURL` returns an error for non-2xx HTTP status, so a 429 HTML page is not parsed as XML.
4. Radar XML parsing sets `xml.Decoder.CharsetReader` for `windows-1252` and `iso-8859-1`/`latin1`, so ForexFactory declarations no longer fail with `CharsetReader is nil`. CoinDesk uses the same decoder.

Regression tests: `TestScannerUsesChangedAtNotBarOpenForStale`, `TestScannerMarksStaleFromChangedAt`, `TestScannerPrintsPatternTagOnceOnReadinessLine`, `TestFetchURLRejectsNon2xxHTML`, `TestParseWindows1252DeclaredForexFactoryXML`.

## Verification
- `go vet ./...` pass (`golang:1.23-alpine`)
- `go test -race ./...` pass (`golang:1.23`)
- `docker build -t daytrad-go-phase1 .` pass
- `radar --once` into `go-trader/out/radar-once-smoke`: wrote `x_radar_signal.json`. Live FF returned HTTP 429 (`GET ... status 429`), which is a real HTTP error, not an XML charset failure. CoinDesk parsed on the first `--once` run.
- Earlier live scanner smoke matched Python `agentic_squad_agent_cent` lines at 06:42 Bangkok:
  - XAU BUY 67% (4/6), missing โมเมนตัม and ไล่ราคา, pattern หัวไหล่ (BEAR), no ตลาดปิด
  - BTC SELL 50% (3/6), missing โมเมนตัม, RSI, แนวรับ/ต้าน, no ตลาดปิด

## Unfinished
None of the Phase 1 deliverables or the verification defects. Live FF parse-on-200 could not be rechecked in this pass because the feed returned 429.
