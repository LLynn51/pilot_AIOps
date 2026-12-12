param([int]$Port = 18080)
$ErrorActionPreference = "Stop"
Push-Location (Split-Path -Parent $PSScriptRoot)
$id = "rerank-" + [guid]::NewGuid().ToString("N")
$containerName = "pilot-" + $id
$started = $false
$created = $false
$base = "http://127.0.0.1:$Port"
try {
  New-Item -ItemType Directory -Force artifacts/runtime | Out-Null
  $path = Join-Path (Get-Location) "artifacts/runtime/config.rerank.yaml"
  $config = (Get-Content manifest/config/config.docker.yaml -Raw).Replace("reranker_mode: lexical", "reranker_mode: model")
  if ($config -notmatch "reranker_mode: model") { throw "Model reranker config was not enabled" }
  Set-Content -LiteralPath $path -Value $config -Encoding utf8
  docker compose run --rm -d --no-deps --name $containerName -p "127.0.0.1:${Port}:8080" --volume "${path}:/app/manifest/config/rerank.yaml:ro" pilot -config /app/manifest/config/rerank.yaml | Out-Null
  if ($LASTEXITCODE -ne 0) { throw "Reranker verifier container did not start" }
  $started = $true
  $ready = $false
  for ($i = 0; $i -lt 40; $i++) {
    try { $health = Invoke-RestMethod "$base/api/v1/health/ready" -TimeoutSec 3; if ($health.data.ready) { $ready = $true; break } } catch { }
    Start-Sleep -Milliseconds 500
  }
  if (-not $ready) { throw "Reranker verifier did not become ready" }
  $body = @{ id = $id; title = $id; source = "verify-rerank"; content = ("Inspect API error rates and downstream latency. " * 50) + " UniqueTail-$id" } | ConvertTo-Json
  $upload = Invoke-RestMethod -Method Post -Uri "$base/api/v1/knowledge/documents" -ContentType application/json -Body $body -TimeoutSec 120
  $created = $upload.success
  if (-not $created -or $upload.data.chunk_count -lt 2) { throw "Reranking fixture did not create multiple chunks" }
  $report = Invoke-RestMethod "$base/api/v1/knowledge/search/detailed?q=UniqueTail-$id&limit=5" -TimeoutSec 120
  if (-not $report.success -or $report.data.degraded -or $report.data.items.Count -lt 1) { throw "Real model reranking failed or fell back: $($report.data.limitations -join '; ')" }
  $matching = @($report.data.items | Where-Object { $_.document.id -eq $id -and $_.document.content.Contains("UniqueTail-$id") })
  if ($matching.Count -eq 0) { throw "Model reranking lost the relevant tail chunk" }
  $metrics = (Invoke-WebRequest "$base/metrics").Content
  if ($metrics -notmatch 'pilot_llm_requests_total\{[^}]*status="success"[^}]*\} [1-9]') { throw "No actual successful model invocation was observed" }
  Write-Host "Real model reranking passed: relevant tail, complete scores, no fallback, actual LLM metric" -ForegroundColor Green
} finally {
  if ($created) { try { Invoke-RestMethod -Method Delete -Uri "$base/api/v1/knowledge/documents/$id" | Out-Null } catch { Write-Warning "Rerank fixture cleanup failed" } }
  if ($started) { docker stop $containerName | Out-Null }
  Pop-Location
}
