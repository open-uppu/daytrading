# daytrad go-trader (Phase 1, shadow / read-only)

Hybrid Go port of chart patterns, entry-readiness scoring, the X radar sidecar, and a read-only MT5 GET client. This tree never places orders and never POSTs to the MT5 bridge.

Go is not required on the Windows host. Use Docker:

```powershell
docker run --rm -v D:/workspace/open-uppu/trader/daytrad/go-trader:/src -w /src golang:1.23-alpine go test -v ./...
docker run --rm -v D:/workspace/open-uppu/trader/daytrad/go-trader:/src -w /src golang:1.23 go test -race -v ./...
docker run --rm -v D:/workspace/open-uppu/trader/daytrad/go-trader:/src -w /src golang:1.23-alpine go vet ./...
docker run --rm -v D:/workspace/open-uppu/trader/daytrad/go-trader:/src -w /src golang:1.23-alpine go build ./...
docker build -t daytrad-go-phase1 .
```

## Shadow scanner

Reads cached bars with HTTP GET `/api/mt5/bars`, scores Strategy D readiness, detects chart patterns, and prints the Thai `[ENTRY-READINESS]` line. Default decision is `HOLD` with reason `shadow scan`.

```powershell
docker run --rm --network host -v D:/workspace/open-uppu/trader/daytrad/go-trader:/src -w /src daytrad-go-phase1 scanner --bridge http://127.0.0.1:8000 --symbols XAUUSDc,BTCUSDc --timeframe M15 --interval 5s --once --journal /src/out
```

Flags:

- `--bridge` default `http://agentic_mt5_bridge:8000` (env `MT5_BRIDGE_URL`)
- `--symbols` default `XAUUSDc,BTCUSDc`
- `--timeframe` default `M15`
- `--interval` default `5s`
- `--once` run a single scan
- `--journal` directory that holds `x_radar_signal.json` (default `./out`)
- `--write-jsonl` append `entry_readiness.jsonl` under the journal dir (off by default; never writes into live `journal_cent`)

## Radar sidecar

Go rewrite of `radar_sidecar/radar_worker.py`. Default port is **8096** so it does not collide with the live sidecar on 8095.

```powershell
docker run --rm -v D:/workspace/open-uppu/trader/daytrad/go-trader/out:/journal daytrad-go-phase1 radar --port 8096 --journal /journal --once
```

Env names match the Python sidecar: `X_RADAR_JOURNAL_DIR`, `X_RADAR_RSS_INTERVAL_SEC`, `X_RADAR_TTL_SEC`, `X_RADAR_WEBHOOK_URL`, `X_RADAR_WEBHOOK_SECRET`, `X_RADAR_WEBHOOK_COOLDOWN_SEC`.

## Parity

`go test ./...` checks `internal/patterns` and `internal/readiness` against `fixtures/python_parity.json`.
