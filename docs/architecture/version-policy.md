# 软件版本策略与官方复核

复核日期：2026-11-26  
适用范围：新项目初始化、依赖升级和生产部署前复核  
状态：官方发布信息已核对，项目兼容性未验证

## 1. 版本矩阵

| 组件 | 项目目标/回退 | 本机或仓库状态 | 官方发布依据 | 项目兼容结论 |
|---|---|---|---|---|
| Go | 首选 1.27.4；回退 1.26.11 | 本机 1.26.0，不满足目标 | [Go Release History](https://go.dev/doc/devel/release) | 未验证；阶段 4 前必须修正工具链 |
| go-zero | v1.10.3 | 尚未引入 | [go-zero v1.10.3](https://github.com/zeromicro/go-zero/releases/tag/v1.10.3) | 未验证 |
| PostgreSQL | 16.16 | PATH 无命令；本机运行服务为 15.17，非目标版本 | [PostgreSQL 16.16 Release Notes](https://www.postgresql.org/docs/release/16.16/) | 未验证；升级时注意官方 REINDEX 指引 |
| PgBouncer | 1.26.1 | 未找到命令或匹配服务 | [PgBouncer 1.26.1](https://www.pgbouncer.org/2026/10/pgbouncer-1-26-1) | 未验证；该版本修复三个 CVE |
| Redis | 7.4.12 | PATH 无命令；本机运行服务为 3.0.504，非目标版本 | [Redis 7.4.12](https://github.com/redis/redis/releases/tag/7.4.12) | 未验证；该发布含安全修复 |
| GORM | v1.31.1 | 尚未引入 | [GORM v1.31.1](https://github.com/go-gorm/gorm/releases/tag/v1.31.1) | 未验证；必须复用统一连接池 |
| JWT | v5.3.0 | 尚未引入 | [JWT v5.3.0](https://github.com/golang-jwt/jwt/releases/tag/v5.3.0) | 未验证；算法与声明校验随实现测试 |
| Casbin | v3.11.0 | 尚未引入 | [Casbin v3.11.0](https://github.com/casbin/casbin/releases/tag/v3.11.0) | 未验证；必须包含 tenant/domain |
| Ubuntu | 24.04 LTS 首个验证基线 | 无目标服务器 | [Ubuntu Release Cycle](https://ubuntu.com/about/release-cycle) | 未执行干净系统部署 |

“官方可获取”不等于“当前最新”或“项目兼容”。本表只锁定首轮评估目标，不声明上游最新版本排名。

## 2. 生命周期与安全结论

- Go 官方支持策略为每个主要版本维护到出现两个更新主要版本；1.27.4 和 1.26.11 的官方发布日期均为 2026-11-10。
- PostgreSQL 16.16 官方发布日期为 2026-11-12。16.x 小版本升级通常不需要 dump/restore，但发行说明要求检查涉及索引损坏修复的条目，不可无差别 REINDEX。
- PgBouncer 1.26.1 官方发布页列出 CVE-2026-107350、CVE-2026-107349、CVE-2026-107348，禁止无理由退回旧版本。
- Redis 7.4.12 官方发布页标记安全修复；保持 7.4 分支是项目决策，不代表 Redis 8 不兼容。
- Ubuntu 26.04 LTS 已发布，但当前项目选择 24.04 LTS；22.04 使用场景仍须检查 Pro/ESM。

## 3. 锁定与变更规则

1. 阶段 4 引入 Go 依赖时提交 `go.mod`、`go.sum`，固定直接依赖，不使用浮动 `latest`。
2. Go 工具链、`go` 指令、CI 与生产构建保持相同版本，或记录并测试明确的兼容矩阵。
3. 每次生产部署前重新检查官方发布页、安全公告、软件源候选版本和校验值。
4. 不自动覆盖操作系统 libc、OpenSSL、systemd、SSH、Python 或 apt/dpkg。
5. 升级或回退必须记录原因、影响、测试结果、风险、回滚办法和复查日期。
6. GORM、JWT、Casbin 的迁移不得与大规模业务变更混在同一不可回滚步骤中。

## 4. 当前阻断项

本机 Go 1.26.0 不能作为目标构建链证据。阶段 4 前须通过官方渠道升级或并行安装 Go 1.27.4，重新执行环境盘点、构建、单测、race 和集成测试；本轮不自动安装软件。
