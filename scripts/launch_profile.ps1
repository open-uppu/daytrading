# launch_profile.ps1 - start Standard Cent or Standard USD without touching unrelated containers.
# ASCII only: Windows PowerShell 5.1 reads BOM-less files as ANSI.
# Does not rebuild images. Does not compose-down the whole stack.
# REAL orders start only when the selected squad container is started.
param(
    [Parameter(Mandatory = $true)]
    [ValidateSet('standard-cent', 'standard-usd')]
    [string]$Profile,
    [switch]$RestartBridge
)

$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
Set-Location $repo

$docker = (Get-Command docker -ErrorAction SilentlyContinue).Source
if (-not $docker) { $docker = Join-Path $env:LOCALAPPDATA 'Programs\DockerDesktop\resources\bin\docker.exe' }
if (-not (Test-Path $docker) -and -not (Get-Command docker -ErrorAction SilentlyContinue)) {
    throw 'docker.exe not found'
}

$composeFiles = @('-p', 'daytrading', '-f', 'docker-compose.profiles.yml')
$profileFile = Join-Path $repo ("profiles\{0}.env" -f $Profile)
if (-not (Test-Path $profileFile)) { throw "Missing profile file: $profileFile" }

$meta = @{}
Get-Content $profileFile | ForEach-Object {
    $line = $_.Trim()
    if (-not $line -or $line.StartsWith('#')) { return }
    $eq = $line.IndexOf('=')
    if ($eq -lt 1) { return }
    $meta[$line.Substring(0, $eq)] = $line.Substring($eq + 1)
}

$isCent = $Profile -eq 'standard-cent'
$composeProfile = if ($isCent) { 'cent' } else { 'usd' }
$squadService = if ($isCent) { 'squad_cent' } else { 'squad' }
$squadContainer = if ($isCent) { 'agentic_squad_agent_cent' } else { 'agentic_squad_agent' }
$otherContainer = if ($isCent) { 'agentic_squad_agent' } else { 'agentic_squad_agent_cent' }
$journalDir = Join-Path $repo $meta['JOURNAL_HOST_DIR']
$artifactsDir = Join-Path $repo $meta['ARTIFACTS_HOST_DIR']

Write-Host ("PROFILE = {0}" -f $Profile)
Write-Host ("ACCOUNT = {0} {1} {2}" -f $meta['MT5_LOGIN'], $meta['MT5_SERVER'], $meta['ACCOUNT_CURRENCY'])
Write-Host ("SYMBOLS = {0}  AGENT = {1}" -f $meta['BROKER_SYMBOLS'], $meta['SQUAD_AGENT'])
Write-Host ("JOURNAL = {0}" -f $journalDir)
Write-Host ("ARTIFACTS = {0}" -f $artifactsDir)

if (-not (Test-Path $journalDir)) { New-Item -ItemType Directory -Force -Path $journalDir | Out-Null }
if (-not (Test-Path $artifactsDir)) { New-Item -ItemType Directory -Force -Path $artifactsDir | Out-Null }

function Get-ContainerState([string]$Name) {
    $state = & $docker inspect -f '{{.State.Status}}' $Name 2>$null
    if ($LASTEXITCODE -ne 0) { return $null }
    return $state
}

function Wait-BridgeHealthy {
    $deadline = (Get-Date).AddSeconds(90)
    do {
        $health = & $docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' agentic_mt5_bridge 2>$null
        if ($health -eq 'healthy') { return }
        Start-Sleep -Seconds 2
    } while ((Get-Date) -lt $deadline)
    throw 'agentic_mt5_bridge did not become healthy'
}

# Stop only the other daytrad squad so Cent and USD never trade at once.
$otherState = Get-ContainerState $otherContainer
if ($otherState -eq 'running') {
    Write-Host ("Stopping other squad container {0}" -f $otherContainer)
    & $docker stop $otherContainer | Out-Null
}

# Ensure the shared MT5 bridge is up. Do not recreate unrelated services.
$bridgeState = Get-ContainerState 'agentic_mt5_bridge'
if (-not $bridgeState) {
    Write-Host 'Starting bridge'
    & $docker compose @composeFiles up -d bridge
} elseif ($bridgeState -ne 'running') {
    Write-Host 'Starting existing bridge container'
    & $docker start agentic_mt5_bridge | Out-Null
}

if ($RestartBridge) {
    Write-Host 'Restarting bridge to flush in-memory m/c suffix cache'
    & $docker restart agentic_mt5_bridge | Out-Null
}

Wait-BridgeHealthy

Write-Host ("Starting {0} ({1})" -f $squadService, $squadContainer)
& $docker compose @composeFiles --profile $composeProfile up -d --no-deps $squadService
if ($LASTEXITCODE -ne 0) { throw "Failed to start $squadService" }

$started = Get-ContainerState $squadContainer
Write-Host ("SQUAD = {0} {1}" -f $squadContainer, $started)
if ($started -ne 'running') { throw "$squadContainer is not running" }
Write-Host 'LAUNCH = OK'
exit 0

