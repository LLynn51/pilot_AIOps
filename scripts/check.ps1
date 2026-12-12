param([switch]$Race)
$ErrorActionPreference = "Stop"
Push-Location (Split-Path -Parent $PSScriptRoot)
try {
  $files = @(git ls-files --cached --others --exclude-standard -- '*.go')
  if ($LASTEXITCODE -ne 0) { throw "Git file enumeration failed" }
  $unformatted = @(gofmt -l $files)
  if ($LASTEXITCODE -ne 0 -or $unformatted.Count) { throw "Go formatting check failed: $unformatted" }
  go vet ./...
  if ($LASTEXITCODE -ne 0) { throw "go vet failed" }
  go build ./...
  if ($LASTEXITCODE -ne 0) { throw "go build failed" }
  if ($Race) { go test -race -count=1 ./... } else { go test -count=1 ./... }
  if ($LASTEXITCODE -ne 0) { throw "Go tests failed" }
  node --check web/app.js
  if ($LASTEXITCODE -ne 0) { throw "JavaScript syntax check failed" }
  node --test web/app.test.mjs
  if ($LASTEXITCODE -ne 0) { throw "Frontend tests failed" }
  go mod tidy -diff
  if ($LASTEXITCODE -ne 0) { throw "Module files are not tidy" }
  git diff --check
  if ($LASTEXITCODE -ne 0) { throw "Whitespace check failed" }
  Write-Host "Quality checks passed" -ForegroundColor Green
} finally { Pop-Location }
