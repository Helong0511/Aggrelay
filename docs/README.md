# 文档索引

更新时间：2026-12-08
适用环境：Ubuntu 22.04.5 LTS 生产部署
维护范围：Aggrelay（Go Universal Admin V2.0 母版）全部工程交付物

## 阅读顺序

0. [V2.0 阶段实施进度](V2.0/09-阶段实施进度.md)（母版能力边界与落地状态；详设见同目录 `01`～`08`）
1. [项目现状调查](architecture/项目现状调查.md)
2. [版本策略](architecture/版本策略.md)
3. [Windows 环境盘点](reports/environment/20261126-Windows环境盘点.md)
4. [整机资源预算](deployment/整机资源预算.md)
5. [数据库连接架构](database/数据库连接架构.md)
6. [数据库连接池 ADR](decisions/ADR-0001-数据库连接池.md)
7. [阶段门禁](standards/阶段门禁.md)
8. [测试策略](testing/测试策略.md)
9. [原生配置模板说明](deployment/原生配置模板说明.md)
10. [生产部署指南](deployment/生产部署指南.md)
11. [阶段 4 提前实施 ADR](decisions/ADR-0002-阶段4提前实施.md)
12. [分片上传与断点续传 ADR](decisions/ADR-0003-分片上传与断点续传.md)
13. [Go 服务骨架](components/backend/Go服务骨架.md)
14. [API 契约（OpenAPI 3.1）](api/openapi.json)
15. [2026-11-26 阶段 1～3 验证报告](reports/verification/20261126-阶段1-3验证报告.md)
16. [2026-11-26 阶段 4 骨架验证报告](reports/verification/20261126-阶段4骨架验证报告.md)
17. [2026-11-27 阶段 5 文件骨架验证报告](reports/verification/20261127-阶段5文件骨架验证报告.md)
18. [2026-11-28 真实依赖集成验证报告](reports/verification/20261128-真实依赖集成验证报告.md)
19. [命名与注释规范](standards/命名与注释规范.md)
20. [2026-12-06 命名与注释全量审查报告](reports/verification/20261206-命名与注释全量审查报告.md)
21. [标准母版化评估与分级蓝图](architecture/标准母版化评估与分级蓝图.md)
22. [数据交互与验证规范](standards/数据交互与验证规范.md)
23. [2026-12-06 数据交互标准化符合性评估](reports/verification/20261206-数据交互标准化符合性评估.md)
24. [多区域适配规范](standards/多区域适配规范.md)
25. [部署安全与代码保护规范](standards/部署安全与代码保护规范.md)
26. [2026-12-06 多区域与安全加固及遗留项全量评估](reports/verification/20261206-多区域与安全加固及遗留项全量评估.md)
27. [S4 集群能力与部署模板](deployment/S4集群能力与部署模板.md)
28. [ADR-001 数据契约灰度迁移](architecture/ADR-001-数据契约灰度迁移.md)
29. [2026-12-06 遗留项补全完成度评估](reports/verification/20261206-遗留项补全完成度评估.md)
30. [跨浏览器与移动端兼容规范](standards/跨浏览器与移动端兼容规范.md)
31. [并发、缓存与分页一致性规范](standards/并发缓存与分页一致性规范.md)
32. [2026-12-06 并发、缓存、分页与架构层专项评估](reports/verification/20261206-并发缓存分页架构专项评估.md)
33. [2026-12-06 前端菜单与 RBAC 体验评估（联网检索 + GitHub 参照）](reports/verification/20261206-前端菜单与RBAC体验评估.md)
34. [前端信息架构与权限管理规范](standards/前端信息架构与权限管理规范.md)
35. [2026-12-06 前端菜单与 RBAC 体验优化 Phase 1 实施与验证](reports/verification/20261206-前端菜单与RBAC-Phase1实施与验证.md)
36. [用户 / 角色 / 功能设置与数据库结构规范](standards/用户角色功能设置与数据库规范.md)
37. [2026-12-06 用户/角色/功能全可配置与数据库优化综合验证](reports/verification/20261206-用户角色功能设置与数据库优化验证.md)
38. [用户主体类型与扩展能力规范](standards/用户主体类型与扩展能力规范.md)
39. [2026-12-07 用户扩展能力综合验证](reports/verification/20261207-用户扩展能力综合验证.md)
40. [全量数据库基线与创建方法（含完整 SQL 语句）](../sql/README.md)
41. [2026-12-07 全量数据库基线综合验证](reports/verification/20261207-全量数据库基线验证.md)
42. [Windows 10/11 本机无域名运行指南](deployment/Windows本机无域名运行指南.md)

## 状态约定

文档统一使用以下状态，禁止把计划写成完成：

- **已验证**：所列命令已在适用环境真实执行且通过。
- **设计完成**：设计与静态检查完成，但目标环境实测未完成。
- **待验证**：实现或设计已写入，检查尚未执行。
- **未实现/未执行**：对应功能或验证不存在。
- **受阻**：缺少必要环境、输入或前置门禁。

## 维护规则

代码、配置、接口、权限、数据结构和运维方式变化时，必须同步更新相关文档与测试。文件使用 UTF-8，内部链接必须指向真实文件，示例不得包含真实秘密。

静态门禁共 G1～G18，统一由 `node --test "tests/gates/*.test.mjs" "tests/*.test.mjs" "tests/web/*.test.mjs"` 或 `make gates` 执行；新增门禁必须同步登记到[阶段门禁](standards/阶段门禁.md)与 `.github/workflows/quality.yml`。母版仓库禁止固化真实生产 IP、域名与凭据（G10-11），文档示例统一使用 RFC 5737 / RFC 2606 保留值。
