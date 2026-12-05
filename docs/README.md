# 文档索引

更新时间：2026-11-26  
适用环境：Windows 本机检查、Ubuntu 24.04 LTS 生产验证规划  
维护范围：Aggrelay 全部工程交付物

## 阅读顺序

1. [项目现状调查](architecture/initial-assessment.md)
2. [版本策略](architecture/version-policy.md)
3. [Windows 环境盘点](reports/environment/windows-20261126.md)
4. [整机资源预算](deployment/server-resource-budget.md)
5. [数据库连接架构](database/connection-architecture.md)
6. [数据库连接池 ADR](decisions/ADR-0001-database-pool.md)
7. [阶段门禁](standards/phase-gates.md)
8. [测试策略](testing/test-strategy.md)
9. [阶段 3 配置模板说明](deployment/native-config-templates.md)
10. [阶段 4 提前实施 ADR](decisions/ADR-0002-phase4-before-g3.md)
11. [分片上传与断点续传 ADR](decisions/ADR-0003-chunked-upload.md)
12. [Go 服务骨架](components/backend/go.md)
13. [API 契约（OpenAPI 3.1）](api/openapi.json)
14. [2026-11-26 阶段 1～3 验证报告](reports/verification/20261126-stage-1-3.md)
15. [2026-11-26 阶段 4 骨架验证报告](reports/verification/20261126-stage-4-skeleton.md)

## 状态约定

文档统一使用以下状态，禁止把计划写成完成：

- **已验证**：所列命令已在适用环境真实执行且通过。
- **设计完成**：设计与静态检查完成，但目标环境实测未完成。
- **待验证**：实现或设计已写入，检查尚未执行。
- **未实现/未执行**：对应功能或验证不存在。
- **受阻**：缺少必要环境、输入或前置门禁。

## 维护规则

代码、配置、接口、权限、数据结构和运维方式变化时，必须同步更新相关文档与测试。文件使用 UTF-8，内部链接必须指向真实文件，示例不得包含真实秘密。
