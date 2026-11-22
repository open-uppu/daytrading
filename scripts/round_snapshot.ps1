# round_snapshot.ps1 - READ-ONLY Phase 0/1 snapshot for the review rounds (no orders, no restarts).
# Deliberately never calls GET /api/mt5/recently_closed (destructive pop that the live loop consumes).
# ASCII only on purpose: Windows PowerShell 5.1 reads BOM-less files as ANSI.
param([string]$Bridge = 'http://localhost:8000')

$ErrorActionPreference = 'Continue'
$repo = Split-Path -Parent $PSScriptRoot
$docker = (Get-Command docker -ErrorAction SilentlyContinue).Source
if (-not $docker) { $docker = Join-Path $env:LOCALAPPDATA 'Programs\DockerDesktop\resources\bin\docker.exe' }
function Get-Json($path) { try { (Invoke-WebRequest -Uri "$Bridge$path" -UseBasicParsing -TimeoutSec 8).Content | ConvertFrom-Json } catch { $null } }

"## round snapshot {0:yyyy-MM-dd HH:mm:ss} local" -f (Get-Date)
"apps: " + ((Get-Process | Where-Object { $_.ProcessName -match 'Docker Desktop|terminal64' } | Group-Object ProcessName | ForEach-Object { "$($_.Name) x$($_.Count)" }) -join ', ')
"containers:"; & $docker ps --format "  {{.Names}} | {{.Status}}" 2>&1 | Where-Object { $_ -match 'agentic' }

$procs = @(& $docker exec agentic_dev python3 /app/scripts/_procs.py 2>&1)
$loops = @($procs | Where-Object { $_ -match '\| python3 main\.py run' })
"loop processes (python): $($loops.Count)  [want exactly 1]"; $procs | ForEach-Object { "  $_" }
$log = Join-Path $repo 'artifacts\mt5_live.log'
"log last write: " + (Get-Item $log).LastWriteTime
$lastPacer = & $docker exec agentic_dev sh -c "grep -a 'CADENCE-PACER' /app/artifacts/mt5_live.log | tail -n 1 | cut -c1-8" 2>&1
"last CADENCE-PACER line time (container UTC; must predate the last loop restart): $lastPacer"

$s = Get-Json '/api/mt5/status'
if (-not $s) { "BRIDGE = DOWN"; exit 2 }
"bridge: $($s.status) connected=$($s.connected) balance=$($s.balance) equity=$($s.equity) sync=$($s.last_sync)"
$s.market_data.PSObject.Properties | Where-Object { $_.Name -like 'XAUUSD*' } | ForEach-Object { "  $($_.Name): bars=$($_.Value.bars) age=$($_.Value.age_sec)s" }
$a = Get-Json '/api/mt5/account'
"open positions: $(@($a.open_positions).Count)"; $a.open_positions | ForEach-Object { "  #$($_.ticket) $($_.type) $($_.lots) lots open=$($_.open_price) sl=$($_.sl) tp=$($_.tp) pnl=$($_.profit)" }
foreach ($q in 'XAUUSDm','BTCUSDm','ETHUSDm') { $r = Get-Json "/api/mt5/quotes?symbol=$q"; "quote $($r.symbol): $($r.bid)/$($r.ask) spread=$($r.spread) age=$($r.age_sec)s" }
"daily baseline: " + (Get-Content (Join-Path $repo 'journal\daily_baseline.json'))

function Ind($sym, $tf) {
    $b = Get-Json "/api/mt5/bars?symbol=$sym&timeframe=$tf&count=250"
    $c = @($b.bars); $cl = $c | ForEach-Object { [double]$_.close }
    function Ema($p) { $k = 2.0 / ($p + 1); $e = $cl[0]; foreach ($x in $cl) { $e = $x * $k + $e * (1 - $k) }; [math]::Round($e, 2) }
    $tr = @(); for ($i = 1; $i -lt $c.Count; $i++) { $tr += [math]::Max($c[$i].high - $c[$i].low, [math]::Max([math]::Abs($c[$i].high - $cl[$i-1]), [math]::Abs($c[$i].low - $cl[$i-1]))) }
    $atr = [math]::Round((($tr | Select-Object -Last 14) | Measure-Object -Average).Average, 2)
    $g = 0; $l = 0; for ($i = $cl.Count - 14; $i -lt $cl.Count; $i++) { $d = $cl[$i] - $cl[$i-1]; if ($d -gt 0) { $g += $d } else { $l -= $d } }
    $rsi = if ($l -eq 0) { 100 } else { [math]::Round(100 - 100 / (1 + ($g / $l)), 1) }
    "$sym $tf n=$($c.Count) last=$([math]::Round($cl[-1],2)) EMA20=$(Ema 20) EMA50=$(Ema 50) EMA200=$(Ema 200) ATR14=$atr RSI14=$rsi"
}
Ind 'XAUUSDm' 'M15'; Ind 'XAUUSDm' 'M5'; Ind 'BTCUSDm' 'M15'; Ind 'ETHUSDm' 'M15'

"entry_log (last 5):"
Get-Content (Join-Path $repo 'journal\mt5_live\xauusd\entry_log.jsonl') -Encoding UTF8 | Select-Object -Last 5 | ForEach-Object {
    $j = $_ | ConvertFrom-Json; "  $($j.time_utc.Substring(0,19))Z $($j.side) #$($j.ticket) in=$([math]::Round($j.entry,2)) sl=$($j.sl) tp=$($j.tp) $($j.signal_type)" }
"files changed in last 6h (code/config):"
Get-ChildItem -Recurse -File -Include *.py,*.yml,*.ps1 -Path (Join-Path $repo 'agents'),(Join-Path $repo 'core'),(Join-Path $repo 'risk'),(Join-Path $repo 'mt5'),(Join-Path $repo 'learning'),(Join-Path $repo 'scripts'),(Join-Path $repo 'tests'),(Join-Path $repo 'config.py'),(Join-Path $repo 'docker-compose.yml') -ErrorAction SilentlyContinue |
    Where-Object { $_.LastWriteTime -gt (Get-Date).AddHours(-6) } | ForEach-Object { "  $($_.FullName) $($_.LastWriteTime)" }
# Backlog #6 tally from the autopsy files the live loop writes (since #8 fixed the reconcile, 2026-11-16 06:45).
$tf = @(Get-ChildItem (Join-Path $repo 'journal\mt5_live\xauusd\trades') -Filter *.md -ErrorAction SilentlyContinue)
if ($tf.Count -gt 0) {
    $w = 0; $net = 0.0
    foreach ($f in $tf) { $t = Get-Content $f.FullName -Encoding UTF8 -Raw
        if ($t -match '\[WIN\]') { $w++ }
        $m = [regex]::Match($t, 'Net PnL\*\*: \$([+\-][\d\.]+)'); if ($m.Success) { $net += [double]$m.Groups[1].Value } }
    "backlog #6 tally (autopsies): n=$($tf.Count) wins=$w losses=$($tf.Count - $w) net=$([math]::Round($net,2)) winrate=$([math]::Round(100*$w/$tf.Count,1))% (gate: n>=20)"
}
$ff = Get-Content (Join-Path $repo 'journal\mt5_live\xauusd\ff_calendar_cache.json') -Raw -Encoding UTF8
"upcoming USD High news (calendar cache):"
[regex]::Matches($ff, '"title":\s*"[^"]*"[^}]*?"country":\s*"USD"[^}]*?"impact":\s*"High"[^}]*?"date":\s*"[^"]*"') | ForEach-Object {
    $t = [regex]::Match($_.Value, '"title":\s*"([^"]*)"').Groups[1].Value; $u = [DateTimeOffset]::Parse([regex]::Match($_.Value, '"date":\s*"([^"]*)"').Groups[1].Value)
    if ($u -gt [DateTimeOffset]::UtcNow) { "  $($u.ToOffset([TimeSpan]::FromHours(7)).ToString('yyyy-MM-dd HH:mm')) ICT $t" } }
exit 0
</Content>
