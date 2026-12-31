# Windows 11 本机启动脚本：所有日志统一保留在 E:\Aggrelay\logs
# 用法（PowerShell 5.1+）：
#   powershell -NoProfile -ExecutionPolicy Bypass -File E:\Aggrelay\scripts\windows\start-local.ps1
#   powershell -NoProfile -ExecutionPolicy Bypass -File E:\Aggrelay\scripts\windows\start-local.ps1 -Stop
# 秘密仅从当前 PowerShell 会话环境变量读取，不写入仓库或日志：
#   $env:AGGRELAY_DB_PASSWORD = "..."
#   $env:AGGRELAY_JWT_SECRET  = "..."

param(
    [switch]$Stop,
    [switch]$APIOnly
)

$ErrorActionPreference = 'Stop'
$Root = 'E:\Aggrelay'
Set-Location -LiteralPath $Root
$LogRoot = Join-Path $Root 'logs'
$Categories = @('app', 'web', 'nginx', 'redis', 'postgres', 'pgbouncer', 'backup', 'audit', 'migrate')
foreach ($c in $Categories) {
    New-Item -ItemType Directory -Force -Path (Join-Path $LogRoot $c) | Out-Null
}
$AppLogDir = Join-Path $LogRoot 'app'
$WebLogDir = Join-Path $LogRoot 'web'
$TmpDir = Join-Path $Root '.tmp'
New-Item -ItemType Directory -Force -Path $TmpDir | Out-Null
$PidFile = Join-Path $TmpDir 'local-pids.json'
# 给后台进程提供有效的 stdin 句柄，避免子进程因 stdin 关闭触发管道错误。
$StdinFile = Join-Path $TmpDir 'stdin-empty.txt'
if (-not (Test-Path $StdinFile)) { New-Item -ItemType File -Path $StdinFile -Force | Out-Null }

if ($Stop) {
    if (Test-Path $PidFile) {
        $saved = Get-Content -LiteralPath $PidFile -Raw | ConvertFrom-Json
        if ($saved.api) {
            try { taskkill /T /F /PID $saved.api 2>&1 | Out-Null } catch { }
        }
        Remove-Item -LiteralPath $PidFile -Force
    }
    # 同时清理窗口 B 前台运行的 Vite（按 5173 监听 PID）。
    $conns = Get-NetTCPConnection -LocalPort 5173 -State Listen -ErrorAction SilentlyContinue
    foreach ($conn in $conns) {
        try { taskkill /T /F /PID $conn.OwningProcess 2>&1 | Out-Null } catch { }
    }
    Write-Host "已停止本机 API / Web 进程；日志保留在 $LogRoot" -ForegroundColor Green
    return
}

foreach ($name in 'AGGRELAY_DB_PASSWORD', 'AGGRELAY_JWT_SECRET') {
    if ([string]::IsNullOrWhiteSpace([Environment]::GetEnvironmentVariable($name))) {
        throw "缺少环境变量 $name，请先在当前 PowerShell 会话设置后再启动。"
    }
}
$goBin = 'D:\Program Files\Go\bin'
if (Test-Path $goBin) { $env:PATH = "$goBin;$env:PATH" }
if (-not (Get-Command go.exe -ErrorAction SilentlyContinue)) {
    throw "未找到 go.exe，请确认 Go 已安装（默认 D:\Program Files\Go\bin）。"
}

# 每次启动使用独立时间戳文件，绝不覆盖历史日志。
$stamp = Get-Date -Format 'yyyy-MM-dd-HHmmss'
$apiOut = Join-Path $AppLogDir "api.stdout-$stamp.log"
$apiErr = Join-Path $AppLogDir "api.stderr-$stamp.log"
$apiExe = Join-Path $TmpDir 'aggrelay-api.exe'
& go.exe build -o $apiExe ./cmd/aggrelay-api 2>> $apiErr
if ($LASTEXITCODE -ne 0) { throw "Go 编译失败，错误已写入 $apiErr" }
$apiProc = Start-Process -FilePath $apiExe `
    -ArgumentList @('-config', 'configs/aggrelay-api.local.yaml') `
    -WorkingDirectory $Root `
    -RedirectStandardInput $StdinFile `
    -RedirectStandardOutput $apiOut `
    -RedirectStandardError $apiErr `
    -WindowStyle Hidden -PassThru
@{ api = $apiProc.Id } | ConvertTo-Json -Compress | Set-Content -LiteralPath $PidFile -Encoding UTF8

Write-Host "API 已启动 PID=$($apiProc.Id)" -ForegroundColor Green
Write-Host "  stdout: $apiOut" -ForegroundColor DarkGray
Write-Host "  stderr: $apiErr" -ForegroundColor DarkGray
Write-Host "  业务日志: $AppLogDir\access.log / error.log / severe.log" -ForegroundColor DarkGray

if (-not $APIOnly) {
    Write-Host ""
    Write-Host "另开一个 PowerShell 窗口（窗口 B）照抄执行，启动 Vite 并落盘日志：" -ForegroundColor Cyan
    Write-Host "  Set-Location -Path '$Root\web'" -ForegroundColor Yellow
    Write-Host "  npm.cmd run dev *> '$WebLogDir\vite-$stamp.log'" -ForegroundColor Yellow
    Write-Host "  （Vite/esbuild 在 Windows 上必须前台运行；*> 捕获全部输出到 E:\Aggrelay\logs\web）" -ForegroundColor DarkGray
}

Write-Host ""
Write-Host "全部日志根目录：$LogRoot" -ForegroundColor Cyan
Write-Host "健康检查：curl.exe http://127.0.0.1:8080/healthz" -ForegroundColor Cyan
Write-Host "停止服务：powershell -NoProfile -ExecutionPolicy Bypass -File $Root\scripts\windows\start-local.ps1 -Stop" -ForegroundColor Cyan
