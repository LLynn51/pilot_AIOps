param([string]$RuntimeImage = "pilot-pilot:latest", [switch]$SkipE2E)
$ErrorActionPreference = "Stop"
# Offline build uses only an already-installed runtime image. Production Dockerfile stays reproducible.
$root = Split-Path -Parent $PSScriptRoot
Push-Location $root
$previousGoos = $env:GOOS
$previousCgo = $env:CGO_ENABLED
try {
  New-Item -ItemType Directory -Force artifacts/runtime | Out-Null
  $env:GOOS = "linux"
  $env:CGO_ENABLED = "0"
  go build -trimpath -o artifacts/runtime/pilot ./cmd/pilot
  if ($LASTEXITCODE -ne 0) { throw "Pilot build failed" }
  go build -trimpath -o artifacts/runtime/e2echeck ./cmd/e2echeck
  if ($LASTEXITCODE -ne 0) { throw "E2E build failed" }
  go build -trimpath -o artifacts/runtime/migrateknowledge ./cmd/migrateknowledge
  if ($LASTEXITCODE -ne 0) { throw "Migration tool build failed" }
  @"
FROM $RuntimeImage
COPY artifacts/runtime/pilot /app/pilot
COPY artifacts/runtime/e2echeck /app/e2echeck
COPY artifacts/runtime/migrateknowledge /app/migrateknowledge
COPY manifest /app/manifest
"@ | Set-Content -Encoding utf8 artifacts/runtime/Dockerfile
  docker build --pull=false -f artifacts/runtime/Dockerfile -t pilot-pilot:latest .
  if ($LASTEXITCODE -ne 0) { throw "Local runtime image build failed" }
  docker compose up -d --no-build --wait --wait-timeout 120 pilot prometheus
  if ($LASTEXITCODE -ne 0) { throw "Pilot start failed" }
  if (-not $SkipE2E) {
    docker compose exec -T pilot /app/e2echeck -config /app/manifest/config/config.docker.yaml
    if ($LASTEXITCODE -ne 0) { throw "E2E verification failed" }
  } else { Write-Host "Pilot started; E2E explicitly skipped" }
} finally {
  $env:GOOS = $previousGoos
  $env:CGO_ENABLED = $previousCgo
  Pop-Location
}
