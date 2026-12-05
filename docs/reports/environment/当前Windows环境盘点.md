# Windows 环境盘点（自动采集）

采集时间：2026-11-26 11:46:02 +08:00
说明：仅只读采集；用户目录和仓库路径已脱敏；不证明任何服务兼容性。

## 操作系统

| 项目 | 结果 |
|---|---|
| 系统 | Microsoft Windows 11 Home |
| 版本 | 10.0.26300 |
| Build | 26300 |
| 架构 | 64-bit |
| PowerShell | 5.1.26100.9818 |

## 命令与版本

| 命令 | 是否找到 | 版本输出 | 脱敏路径 |
|---|---|---|---|
| go | True | go version go1.26.0 windows/amd64 | D:\Program Files\Go\bin\go.exe |
| git | True | git version 2.52.0.windows.1 | C:\Program Files\Git\cmd\git.exe |
| node | True | v24.14.0 | D:\Program Files\nodejs\node.exe |
| npm | True | 11.19.1 | D:\Program Files\nodejs\npm.ps1 |
| psql | False | 未找到 |  |
| pgbouncer | False | 未找到 |  |
| redis-server | False | 未找到 |  |
| nginx | False | 未找到 |  |

## 相关服务

| 服务 | 状态 |
|---|---|
| postgresql-x64-15 | Running |
| redis | Running |

## 文件系统

| 驱动器 | 已用 GiB | 可用 GiB |
|---|---:|---:|
| C | 109.2 | 9.53 |
| D | 41.42 | 58.58 |
| E | 13.32 | 242.91 |
| F | 47.12 | 12.35 |

## 边界

- 命令路径和客户端版本不等于正在运行的服务端版本。
- Ubuntu、原生服务、性能、备份恢复与安全兼容性均需独立验证。
