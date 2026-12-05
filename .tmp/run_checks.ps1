$ErrorActionPreference = "Stop"
Set-Location "e:\Aggrelay"
go test ./internal/httpx/ ./internal/webhook/ ./internal/api/ ./internal/user/ ./internal/auth/ ./internal/app/ -count=1
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
go test ./... -count=1
exit $LASTEXITCODE
