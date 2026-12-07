param()

$ErrorActionPreference = "Stop"
$projectRoot = Split-Path -Parent $PSScriptRoot
$backendDir = Join-Path $projectRoot "Backend"
$envFile = Join-Path $backendDir ".env"

if (-not (Test-Path -LiteralPath $envFile)) {
    Write-Error "Missing Backend\.env. Copy .env.example to Backend\.env and set the required values."
}

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    Write-Error "Go is not installed or is not on PATH. Install Go, then run this script again."
}

Push-Location $backendDir
try {
    Write-Host "Starting MediaLog at http://localhost:8080"
    go run .
}
finally {
    Pop-Location
}
