# Aggrelay

Aggrelay 是面向 4 核 CPU、8GB 内存、100GB 磁盘单机设计的 Go Web 后台管理框架项目，已在 Ubuntu 22.04.5 LTS 生产服务器完成部署验证。

> 当前状态：已完成生产部署。生产服务器为 Ubuntu 22.04.5 LTS（4 vCPU / 3.6GB RAM / 50GB），部署于 `43.159.228.15`，域名为 `yh-ad.com`，部署根目录 `/data/Aggrelay`。PostgreSQL 16、PgBouncer、Redis 7.4、Nginx 与 aggrelay-api 均已配置运行。阶段 1～5 全部能力（认证、租户 RBAC、登录限流与熔断、并发保护、幂等、安全事件、文件中心、任务中心、事件中心/Webhook、通知中心）已通过本机编译、测试、静态门禁与真实依赖集成验证。完整的生产部署步骤见[生产部署指南](docs/deployment/生产部署指南.md)。

## 当前边界

- 全项目禁止使用 Docker、Docker Compose 或容器作为运行前提。
- 单机架构存在单点故障，不承诺自动高可用、零停机或无损容灾。
- 生产部署根目录固定为 `/data/Aggrelay`：二进制、文件存储与备份位于该目录，配置、秘密与证书位于 `/etc/aggrelay`，日志位于 `/var/log/aggrelay`；`/data` 必须是已挂载的数据盘。

## 文档入口

- [文档索引](docs/README.md)
- [生产部署指南](docs/deployment/生产部署指南.md)
- [项目现状调查](docs/architecture/项目现状调查.md)
- [版本策略](docs/architecture/版本策略.md)
- [整机资源预算](docs/deployment/整机资源预算.md)
- [数据库连接架构](docs/database/数据库连接架构.md)
- [阶段门禁](docs/standards/阶段门禁.md)
- [测试策略](docs/testing/测试策略.md)
- [测试入口](tests/README.md)
- [Go 服务骨架](docs/components/backend/Go服务骨架.md)
- [原生配置模板说明](docs/deployment/原生配置模板说明.md)
- [阶段 4 骨架验证报告](docs/reports/verification/20261126-阶段4骨架验证报告.md)
- [阶段 5 文件骨架验证报告](docs/reports/verification/20261127-阶段5文件骨架验证报告.md)
- [真实依赖集成与端到端验证报告](docs/reports/verification/20261128-真实依赖集成验证报告.md)
- [阶段 4 提前实施 ADR](docs/decisions/ADR-0002-阶段4提前实施.md)
- [分片上传与断点续传 ADR](docs/decisions/ADR-0003-分片上传与断点续传.md)
- [本轮验证报告](docs/reports/verification/20261126-阶段1-3验证报告.md)
- [工程总规范](提示词/Cursor_Go_4核8G高并发后台框架_官方核验完整修订版_20261120.md)

## 当前可执行检查

安装 Node.js 24 后，在仓库根目录使用 PowerShell：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/windows/check-env.ps1
node --test tests/gates/docs.test.mjs tests/gates/resource-budget.test.mjs
node --test tests/gates/config-templates.test.mjs
go build ./...
go vet ./...
go test ./...
```

> 注意：Windows 本机无 cgo 工具链时 `go test -race` 不可用，需在 Linux 服务器上执行 race 检测。

这些命令验证文档、预算、配置模板与 Go 骨架，不代表生产环境性能压测通过。

数据库迁移使用 `cmd/aggrelay-migrate`，按文件名顺序幂等执行 `deploy/migrations/*.sql` 并记录到 `schema_migrations`：

```bash
/data/Aggrelay/bin/aggrelay-migrate -config /etc/aggrelay/config.yaml -dir /data/Aggrelay/deploy/migrations -dry-run   # 只列待应用
/data/Aggrelay/bin/aggrelay-migrate -config /etc/aggrelay/config.yaml -dir /data/Aggrelay/deploy/migrations            # 真实执行
```

已应用的迁移文件不得修改，否则校验和不一致会拒绝执行。

## 生产部署

详见[生产部署指南](docs/deployment/生产部署指南.md)，包含从全新 Ubuntu 22.04 服务器开始的完整步骤：系统调优、Go/PostgreSQL 16/PgBouncer/Redis 7.4/Nginx 安装与针对 3.6GB 内存的参数配置、目录结构、秘密管理、TLS 证书、数据库迁移、管理员引导、systemd 服务、备份恢复与运维手册。

## 字符集

所有文本、脚本和配置统一使用 UTF-8。中文、特殊符号及跨平台行为必须按测试策略验证，禁止依赖系统默认字符集。
