[CmdletBinding()]
param(
    [switch]$StartDev
)

# Windows 本机测试侧专用：重建 web/node_modules。
# 背景：npm ci 会先删掉整个 node_modules；若 Vite/esbuild 仍在运行，
# esbuild.exe 被进程持有，Windows 会拒绝删除并报 EPERM / errno -4048（unlink）。
# 因此必须先停掉占用进程再重装。此脚本只作用于本项目，不影响 Ubuntu 生产侧。

$ErrorActionPreference = "Stop"
$utf8 = New-Object System.Text.UTF8Encoding($false)
[Console]::OutputEncoding = $utf8
$OutputEncoding = $utf8

$script:RepoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$webDir = Join-Path $script:RepoRoot "web"
$modulesDir = Join-Path $webDir "node_modules"

if (-not (Test-Path -LiteralPath (Join-Path $webDir "package-lock.json"))) {
    throw "未找到 web\package-lock.json，请确认脚本位于 <repo>/scripts/windows/ 下。"
}

# 只收集本项目 web 目录下的 node/esbuild 进程，以及 5173 监听者；
# 绝不触碰 WorkBuddy 自身或其他项目的 node 进程。
$pathPattern = [regex]::Escape($webDir)
$byCommand = @(Get-CimInstance Win32_Process -Filter "Name='node.exe' OR Name='esbuild.exe'" |
    Where-Object { $_.CommandLine -and $_.CommandLine -match $pathPattern })
$byPort = @()
$listenPids = @(Get-NetTCPConnection -LocalPort 5173 -State Listen -ErrorAction SilentlyContinue |
    Select-Object -ExpandProperty OwningProcess -Unique)
foreach ($pidValue in $listenPids) {
    $proc = Get-CimInstance Win32_Process -Filter "ProcessId=$pidValue" -ErrorAction SilentlyContinue
    if ($proc -and $proc.Name -match '^(node|esbuild)\.exe$') { $byPort += $proc }
}

$allTargets = @($byCommand) + @($byPort)
$targets = @($allTargets | Sort-Object -Property ProcessId -Unique)
if ($targets.Count -gt 0) {
    Write-Output "检测到 $($targets.Count) 个占用前端依赖的进程，先停止："
    foreach ($proc in $targets) {
        Write-Output ("  PID {0}  {1}" -f $proc.ProcessId, $proc.Name)
        Stop-Process -Id $proc.ProcessId -Force -ErrorAction SilentlyContinue
    }
    Start-Sleep -Milliseconds 800
} else {
    Write-Output "未发现占用前端依赖的进程，可直接重装。"
}

Set-Location -LiteralPath $webDir
Write-Output "执行 npm.cmd ci（约 1-3 分钟，需公网可达 registry.npmjs.org）..."
& npm.cmd ci --no-audit --no-fund
if ($LASTEXITCODE -ne 0) { throw "npm ci 失败，退出码 $LASTEXITCODE" }

$viteCmd = Join-Path $modulesDir ".bin\vite.cmd"
$viteJs = Join-Path $modulesDir "vite\bin\vite.js"
if (-not (Test-Path -LiteralPath $viteCmd)) { throw "缺少 $viteCmd，依赖仍不完整" }
if (-not (Test-Path -LiteralPath $viteJs)) { throw "缺少 $viteJs，依赖仍不完整" }
Write-Output "依赖重建完成：.bin\vite.cmd 与 vite\bin\vite.js 均已就绪。"

if ($StartDev) {
    Write-Output "启动 Vite（Ctrl+C 停止）..."
    & npm.cmd run dev
} else {
    Write-Output "现在可在 $webDir 执行 npm.cmd run dev。"
}
