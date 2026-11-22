# start_gold_loop.ps1 - (re)start the live gold loop in agentic_dev with the REQUIRED env overrides.
# Why: config.py defaults to cadence_pacer_enabled=True and risk_per_trade_pct=0.005; the live desk runs with
# CADENCE_PACER_ENABLED=false RISK_PER_TRADE_PCT=0.011. A restart that forgets these silently turns the pacer ON
# (happened 2026-11-11 18:37 -> 21:00). Always restart through this script.
# ASCII only on purpose: Windows PowerShell 5.1 reads BOM-less files as ANSI.
# Places REAL orders on the connected MT5 account (that is the point of the loop). Use -DryRun to only print.
param([switch]$DryRun)

$ErrorActionPreference = 'Stop'
$docker = (Get-Command docker -ErrorAction SilentlyContinue).Source
if (-not $docker) { $docker = Join-Path $env:LOCALAPPDATA 'Programs\DockerDesktop\resources\bin\docker.exe' }

$loopCmd = 'CADENCE_PACER_ENABLED=false RISK_PER_TRADE_PCT=0.011 python3 main.py run --agent=gold --mode=mt5 --interval=10 --continuous --no-loss-cutoff --journal-dir=journal/mt5_live >> /app/artifacts/mt5_live.log 2>&1'

if ($DryRun) {
    "DRY RUN - would stop any 'main.py run' in agentic_dev, then run:"
    "$docker exec -d -w /app agentic_dev sh -c `"$loopCmd`""
    exit 0
}

# 1. stop every existing loop (keeps exactly one afterwards)
$pids = & $docker exec agentic_dev python3 /app/scripts/_procs.py |
    ForEach-Object { ($_ -split '\s*\|\s*')[0].Trim() } | Where-Object { $_ -match '^\d+$' }
if ($pids) { & $docker exec agentic_dev sh -c ("kill " + ($pids -join ' ')) | Out-Null; Start-Sleep -Seconds 3 }

# 2. start with the required env
& $docker exec -d -w /app agentic_dev sh -c $loopCmd
Start-Sleep -Seconds 20

# 3. verify: exactly one python loop (+ its sh wrapper)
$now = @(& $docker exec agentic_dev python3 /app/scripts/_procs.py)
$py = @($now | Where-Object { $_ -match '\| python3 main\.py run' })
$now
if ($py.Count -ne 1) { "VERDICT = BAD ($($py.Count) loops)"; exit 2 }
"VERDICT = OK (1 loop)"
exit 0
</Content>
