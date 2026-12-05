[CmdletBinding()]
param(
    [string]$OutputPath = ""
)

$ErrorActionPreference = "Stop"
$utf8 = New-Object System.Text.UTF8Encoding($false)
[Console]::OutputEncoding = $utf8
$OutputEncoding = $utf8

$script:RepoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$reportDirectory = Join-Path $script:RepoRoot "docs\reports\environment"
if ([string]::IsNullOrWhiteSpace($OutputPath)) {
    $OutputPath = Join-Path $reportDirectory "windows-current.md"
}

function ConvertTo-SafePath {
    param([string]$Path)
    if ([string]::IsNullOrEmpty($Path)) { return "" }
    $safe = $Path
    if (-not [string]::IsNullOrEmpty($env:USERPROFILE)) {
        $safe = $safe.Replace($env:USERPROFILE, "<USERPROFILE>")
    }
    return $safe.Replace($script:RepoRoot, "<REPO>")
}

function Get-ToolInfo {
    param(
        [string]$Name,
        [string[]]$Arguments
    )
    $command = Get-Command $Name -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($null -eq $command) {
        return [pscustomobject]@{ Name = $Name; Found = $false; Version = "未找到"; Source = "" }
    }
    $version = (& $command.Source @Arguments 2>&1 | Select-Object -First 1).ToString()
    return [pscustomobject]@{
        Name = $Name
        Found = $true
        Version = $version
        Source = (ConvertTo-SafePath -Path $command.Source)
    }
}

$os = Get-CimInstance Win32_OperatingSystem
$tools = @(
    Get-ToolInfo -Name "go" -Arguments @("version")
    Get-ToolInfo -Name "git" -Arguments @("--version")
    Get-ToolInfo -Name "node" -Arguments @("--version")
    Get-ToolInfo -Name "npm" -Arguments @("--version")
    Get-ToolInfo -Name "psql" -Arguments @("--version")
    Get-ToolInfo -Name "pgbouncer" -Arguments @("--version")
    Get-ToolInfo -Name "redis-server" -Arguments @("--version")
    Get-ToolInfo -Name "nginx" -Arguments @("-v")
)
$services = @(Get-Service -ErrorAction SilentlyContinue | Where-Object {
    $_.Name -match "^(postgresql|redis|pgbouncer|nginx)"
} | Select-Object Name, Status)
$disks = @(Get-PSDrive -PSProvider FileSystem | Select-Object Name, Used, Free)

$lines = @(
    "# Windows 环境盘点（自动采集）",
    "",
    "采集时间：$(Get-Date -Format 'yyyy-MM-dd HH:mm:ss K')",
    "说明：仅只读采集；用户目录和仓库路径已脱敏；不证明任何服务兼容性。",
    "",
    "## 操作系统",
    "",
    "| 项目 | 结果 |",
    "|---|---|",
    "| 系统 | $($os.Caption) |",
    "| 版本 | $($os.Version) |",
    "| Build | $($os.BuildNumber) |",
    "| 架构 | $($os.OSArchitecture) |",
    "| PowerShell | $($PSVersionTable.PSVersion.ToString()) |",
    "",
    "## 命令与版本",
    "",
    "| 命令 | 是否找到 | 版本输出 | 脱敏路径 |",
    "|---|---|---|---|"
)
foreach ($tool in $tools) {
    $lines += "| $($tool.Name) | $($tool.Found) | $($tool.Version) | $($tool.Source) |"
}
$lines += @("", "## 相关服务", "", "| 服务 | 状态 |", "|---|---|")
if ($services.Count -eq 0) {
    $lines += "| 未发现匹配服务 | - |"
} else {
    foreach ($service in $services) { $lines += "| $($service.Name) | $($service.Status) |" }
}
$lines += @("", "## 文件系统", "", "| 驱动器 | 已用 GiB | 可用 GiB |", "|---|---:|---:|")
foreach ($disk in $disks) {
    $used = if ($null -eq $disk.Used) { 0 } else { [math]::Round($disk.Used / 1GB, 2) }
    $free = if ($null -eq $disk.Free) { 0 } else { [math]::Round($disk.Free / 1GB, 2) }
    $lines += "| $($disk.Name) | $used | $free |"
}
$lines += @("", "## 边界", "", "- 命令路径和客户端版本不等于正在运行的服务端版本。", "- Ubuntu、原生服务、性能、备份恢复与安全兼容性均需独立验证。")

New-Item -ItemType Directory -Path (Split-Path -Parent $OutputPath) -Force | Out-Null
Set-Content -LiteralPath $OutputPath -Value $lines -Encoding UTF8
Write-Output "环境盘点报告已写入：$OutputPath"
