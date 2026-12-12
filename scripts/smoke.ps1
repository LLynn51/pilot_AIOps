param(
  [string]$BaseUrl = "http://localhost:8080",
  [switch]$IncludeChat,
  [string]$Config = "",
  [string]$PrometheusUrl = "http://localhost:9090",
  [string]$JaegerUrl = "http://localhost:16686"
)
$ErrorActionPreference = "Stop"
$ready = Invoke-RestMethod "$BaseUrl/api/v1/health/ready"
if (-not $ready.success -or -not $ready.data.ready) { throw "Pilot is not ready" }

$id = "smoke-" + [guid]::NewGuid().ToString("N")
$created = $false
try {
  $document = @{ id = $id; title = $id; source = "scripts/smoke.ps1"; content = "Inspect readiness dependencies, error rates and downstream latency." } | ConvertTo-Json
  $upload = Invoke-RestMethod -Method Post -Uri "$BaseUrl/api/v1/knowledge/documents" -ContentType "application/json" -Body $document
  $created = $upload.success
  if (-not $created -or $upload.data.chunk_count -lt 1) { throw "Knowledge upload was not chunked" }
  $search = Invoke-RestMethod "$BaseUrl/api/v1/knowledge/search/detailed?q=$id&limit=3"
  $matches = @($search.data.items | Where-Object { $_.document.id -eq $id -and $_.document.chunk_id })
  if (-not $search.success -or $matches.Count -eq 0) { throw "Uploaded document identity was not retrieved" }
  $metrics = (Invoke-WebRequest "$BaseUrl/metrics").Content
  if ($metrics -notmatch "pilot_http_requests_total") { throw "HTTP metrics are missing" }
} finally {
  if ($created) {
    try { Invoke-RestMethod -Method Delete -Uri "$BaseUrl/api/v1/knowledge/documents/$id" | Out-Null }
    catch { Write-Warning "Smoke document cleanup failed: $id" }
  }
}

if ($IncludeChat) {
  Push-Location (Split-Path -Parent $PSScriptRoot)
  try {
    $arguments = @("run", "./cmd/e2echeck", "-base-url", $BaseUrl, "-prometheus", $PrometheusUrl, "-jaeger", $JaegerUrl)
    if ($Config) { $arguments += @("-config", $Config) }
    & go @arguments
    if ($LASTEXITCODE -ne 0) { throw "Real Chat/persistence/telemetry E2E failed" }
  } finally { Pop-Location }
}
Write-Host "Pilot smoke test passed" -ForegroundColor Green
