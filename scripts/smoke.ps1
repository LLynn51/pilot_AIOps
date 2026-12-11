param(
  [string]$BaseUrl = "http://localhost:8080",
  [switch]$IncludeChat
)

$ErrorActionPreference = "Stop"

$ready = Invoke-RestMethod "$BaseUrl/api/v1/health/ready"
if (-not $ready.success -or -not $ready.data.ready) {
  throw "Pilot is not ready"
}

$document = @{
  id = "smoke-runbook"
  title = "Smoke Test Runbook"
  source = "scripts/smoke.ps1"
  content = "When the smoke test fails, inspect readiness dependencies and recent traces."
} | ConvertTo-Json
Invoke-RestMethod -Method Post -Uri "$BaseUrl/api/v1/knowledge/documents" -ContentType "application/json" -Body $document | Out-Null

$search = Invoke-RestMethod "$BaseUrl/api/v1/knowledge/search?q=smoke%20test&limit=3"
if (-not $search.success -or $search.data.Count -lt 1) {
  throw "Knowledge search did not return the smoke document"
}

$metrics = (Invoke-WebRequest "$BaseUrl/metrics").Content
if ($metrics -notmatch "pilot_http_requests_total") {
  throw "Prometheus metrics are missing"
}

if ($IncludeChat) {
  $chat = @{
    user_id = "smoke-user"
    session_id = "smoke-session"
    query = "What should I inspect when the smoke test fails?"
  } | ConvertTo-Json
  $answer = Invoke-RestMethod -Method Post -Uri "$BaseUrl/api/v1/chat" -ContentType "application/json" -Body $chat
  if (-not $answer.success -or [string]::IsNullOrWhiteSpace($answer.data)) {
    throw "Chat smoke test failed"
  }
}

Write-Host "Pilot smoke test passed" -ForegroundColor Green
