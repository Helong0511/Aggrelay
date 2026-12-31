# Aggrelay 标准平台 · 全量数据库基线（`sql/`）

> 适用版本：PostgreSQL 18.7，字符集 UTF-8，数据库时区 UTC。
> 状态：**已验证** —— G17 静态门禁 131/131 通过；原在真实 PostgreSQL 16.16 独立临时库执行 `install.sql` + `verify.sql`（含幂等重跑），
> 并用 `aggrelay-migrate` 实跑确认「0 应用 / 18 跳过」。完整证据见[全量数据库基线综合验证](../docs/reports/verification/20261207-全量数据库基线验证.md)；测试服务器部署与端到端验证见[用户扩展能力综合验证](../docs/reports/verification/20261207-用户扩展能力综合验证.md)。
> 2026-12-23 已在本机 PostgreSQL 18.7 复跑：按序执行 `02`～`08` 七个文件（Windows 版 psql 的 `\ir` 不解析中文文件名，故不走 `install.sql`）+ `verify.sql`，全部通过，结构为 46 表 / 118 索引 / 589 约束 / 35 条迁移台账；随后完成管理员引导、健康检查与登录端到端。详见[版本策略 §5](../docs/architecture/版本策略.md)。
> 事实源唯一：本目录全部 DDL/DML 由 `deploy/migrations/0001~0024` 与 `internal/migrate/migrate.go` 推导或逐字提取，由 **G17 门禁**实时比对，禁止形成第二套 schema 事实源。
> 母版仓库不固化真实 IP、域名、口令与私钥；示例一律使用 RFC 5737 / RFC 2606 保留值。

---

## 1. 为什么需要这套文件

增量迁移 `deploy/migrations/` 是**升级路径**，不是**创建路径**。直接拿它做全新安装会遇到四个缺口：

| 缺口 | 增量迁移的现状 | `sql/` 基线怎么补 |
| --- | --- | --- |
| 没有建库语句 | 0001 假定库已存在；`CREATE ROLE` / `CREATE DATABASE` 只在部署指南正文里 | `01_创建数据库.sql` 给出完整实例级 DDL |
| 结构分散在历史迁移文件 | 0007 先建 `files_status_check('active')` 再改成 `('active','deleted')`；0016 补 17 列；0018 再补 4 列；0021 增加策略版本单行表；0022 增加用户安全纪元 | `02_创建表结构.sql` 合并为**最终态**的 28 张表 |
| 全新空库没有租户 | 0013 只从 `users` 回填租户；空库 `tenants` 为 0 行，0014/0017/0019 的租户维度策略也随之为空 | `07_初始化数据.sql` 显式插入首个租户，使角色与 admin 策略开箱即用 |
| 没有验收脚本 | 迁移执行成功 ≠ 结构正确 | `verify.sql` 用 `RAISE EXCEPTION` 做断言，可直接接入 CI |

两条安装路径的关系：

```
deploy/migrations/*.sql  ──(事实源)──>  sql/*.sql  ──(G17 门禁实时比对)──>  不允许漂移
        │                                   │
        └── 已有库升级用 aggrelay-migrate   └── 全新标准安装用 install.sql
```

基线与迁移的**结构完全一致**，唯一差别是初始化数据（首个租户行）。差异原因与影响在 `07_初始化数据.sql` 文件头与本文 §11 明确写出。

---

## 2. 文件清单与执行顺序

| 序 | 文件 | 内容 | 对象数 |
| --- | --- | --- | --- |
| — | `README.md` | 本说明文档（含 SQL 语句与创建方法） | — |
| 1 | `01_创建数据库.sql` | `CREATE ROLE` / `CREATE DATABASE` / `ALTER DATABASE` / `REVOKE` / `GRANT` | 1 角色 + 1 库 |
| 2 | `02_创建表结构.sql` | 28 张表的完整字段、主键、唯一、表内 CHECK、表/列注释 | 28 表 |
| 3 | `03_创建约束.sql` | 外键、CHECK、域约束（迁移中 `ALTER TABLE ADD CONSTRAINT` 的部分） | 24 约束 |
| 4 | `04_创建索引.sql` | 唯一 / 部分 / 表达式 / 复合键集分页 / GIN 索引 | 48 索引 |
| 5 | `05_创建函数与触发器.sql` | 触发器函数 + 11 个 `BEFORE UPDATE` 数据库事件 | 1 函数 + 11 触发器 |
| 6 | `06_创建脱敏视图.sql` | 脱敏只读视图 | 6 视图 |
| 7 | `07_初始化数据.sql` | 租户 / 七角色（含超级管理员角色）/ 功能点 / provider / Casbin 策略基线 | 1 租户 + 7 角色 + 44 功能点 + 6 provider + ≥80 p 规则/租户 |
| 8 | `08_迁移版本台账.sql` | `schema_migrations` 版本与 SHA-256 台账 | 23 行 |
| 9 | `09_创建超级管理员.sql` | **创建首个超级管理员账号**（可选）：校验 admin 角色 + 注入 Argon2id 哈希后写 users/g 绑定 | 1 账号（可选） |
| — | `install.sql` | 一键安装，用 `\ir` 按序包含 02→08（不含 09，避免验收时空库非空） | — |
| — | `verify.sql` | 安装后结构 / 数据 / 脱敏 / 约束生效断言 | — |

`install.sql` 与 `verify.sql` 使用 psql 元命令（`\ir`、`\if`、`\gset`、`\echo`），**必须用 `psql -f` 执行**，不能用 Go 的 `db.Exec` 或图形客户端的「执行 SQL 文本」直接贴入。

---

## 3. 前置条件

1. PostgreSQL 18.7 已安装并运行，`C.UTF-8`（或 `en_US.UTF-8`）locale 可用；`pg_isready` 通过。**Windows 10/11 的 PostgreSQL 没有 `C.UTF-8`**，需在执行 `01_创建数据库.sql` 时加 `-v db_locale=C`（默认值为 Ubuntu 的 `C.UTF-8`）。
2. 具备一个可 `CREATE ROLE` / `CREATE DATABASE` 的超级用户会话（通常是 `sudo -u postgres psql -d postgres`）。
3. 已安装 `psql` 客户端；应用二进制 `aggrelay-migrate`、`aggrelay-bootstrap`、`aggrelay-api` 在目标机就绪。
4. 已准备强口令（≥16 字符，避免单引号、斜杠、`&`），并确认 `pg_hba.conf` 的认证方式与连接串 `SSLMode` 一致。
5. 已有可恢复的备份与回滚窗口；全新库可直接 `DROP DATABASE` 回滚，已有库严禁直接重跑基线。

字符集与时区是硬要求：所有业务时间列均为 `TIMESTAMPTZ`（UTC 绝对时间），`ALTER DATABASE ... SET timezone TO 'UTC'` 不可省略，否则分区边界、DST 与键集分页游标会出现歧义。

---

## 4. 标准安装：完整步骤与命令

### 4.1 路径 A —— 全量基线（推荐，全新环境）

**Step 1｜创建角色与数据库**（超级用户会话，连到 `postgres` 维护库）

```bash
# 口令只经环境变量 / psql 变量传递，不写入任何仓库文件
export AGGRELAY_BOOT_PW="$(openssl rand -base64 24)"

sudo -u postgres psql -d postgres \
  -v db_user=aggrelay_api \
  -v db_name=aggrelay \
  -v db_password="$AGGRELAY_BOOT_PW" \
  -f sql/01_创建数据库.sql
```

该文件中的核心 SQL（完整版见文件，变量由 `-v` 注入）：

```sql
CREATE ROLE aggrelay_api LOGIN PASSWORD '<由 -v db_password 注入>'
    NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION;

CREATE DATABASE aggrelay
    OWNER aggrelay_api
    ENCODING 'UTF8'
    LC_COLLATE 'C.UTF-8'
    LC_CTYPE 'C.UTF-8'
    TEMPLATE template0;

ALTER DATABASE aggrelay SET timezone TO 'UTC';
ALTER DATABASE aggrelay SET datestyle TO 'ISO, YMD';
REVOKE ALL ON DATABASE aggrelay FROM PUBLIC;
GRANT CONNECT, TEMPORARY ON DATABASE aggrelay TO aggrelay_api;
```

> `CREATE DATABASE` 不能在事务块内运行，所以 `01_创建数据库.sql` 刻意不含 `BEGIN/COMMIT`；其余文件都自带事务。
> 文件内置空口令保护：`SELECT CASE WHEN length(:'db_password') >= 16 THEN 'TRUE' ELSE 'FALSE' END AS password_ok \gset` + `\if :password_ok ... \quit 1`。

**Step 2｜建全部对象 + 初始化数据**（应用角色，连到业务库）

```bash
export PGPASSWORD="$AGGRELAY_BOOT_PW"
export TENANT_ID="$(cat /proc/sys/kernel/random/uuid)"

psql -h 127.0.0.1 -p 5432 -U aggrelay_api -d aggrelay \
  -v tenant_id="$TENANT_ID" \
  -v tenant_slug=default \
  -f sql/install.sql
```

`install.sql` 会先拒绝在 `postgres` / `template0` / `template1` 里执行，再按序包含：

```
02_创建表结构.sql → 03_创建约束.sql → 04_创建索引.sql
→ 05_创建函数与触发器.sql → 06_创建脱敏视图.sql
→ 07_初始化数据.sql → 08_迁移版本台账.sql
```

> **Windows 10/11 本机差异**：Windows 版 psql 的 `\ir` 无法解析中文文件名（`-f` 直接给中文路径则正常），
> 所以 Step 2 在 Windows 上不用 `install.sql`，而是按 §2 的顺序逐个执行
> `02` → `08` 七个文件（每个都带 `-v tenant_id=... -v tenant_slug=default` 与 `-v ON_ERROR_STOP=1`）。
> 这正是「无域名本机联调」采用的路径，完整命令见[本机运行指南](../docs/deployment/Windows本机无域名运行指南.md)。

**Step 3｜结构验收（必做）**

```bash
psql -h 127.0.0.1 -U aggrelay_api -d aggrelay -f sql/verify.sql
```

看到 `=== VERIFY_OK：全部结构、数据、脱敏与约束断言通过 ===` 才算安装完成。任一断言失败会以非零退出码结束。

**Step 4｜创建首个管理员（不要手写 SQL 插密码）**

密码哈希由应用层生成，且 `aggrelay-bootstrap` 会同时写入 `g` 规则（用户→角色绑定）与 admin 策略，因此必须用命令：

```bash
export AGGRELAY_DB_PASSWORD="$AGGRELAY_BOOT_PW"
printf '%s\n' '<管理员强口令>' | ./aggrelay-bootstrap \
  -config /etc/aggrelay/aggrelay-api.yaml \
  -tenant "$TENANT_ID" \
  -username admin \
  -role admin \
  -password-stdin
```

**Step 5｜配置应用并启动**

`configs/aggrelay-api.yaml` 的 `Database` 段与 `01_创建数据库.sql` 的变量一一对应：

```yaml
Database:
  Host: 127.0.0.1
  Port: 6432              # 直连 PostgreSQL 时改为 5432；经 PgBouncer 时为 6432
  Name: aggrelay
  User: aggrelay_api
  PasswordEnv: AGGRELAY_DB_PASSWORD
  SSLMode: disable        # 同机回环；跨机必须改为 require / verify-full
  MaxOpenConns: 32
  MaxIdleConns: 16
```

启动后做健康检查与真实登录验证（见 §13）。

### 4.2 路径 B —— 增量迁移（已有库升级 / 与基线并存）

```bash
./aggrelay-migrate -config /etc/aggrelay/aggrelay-api.yaml -dir deploy/migrations
./aggrelay-migrate -config /etc/aggrelay/aggrelay-api.yaml -dir deploy/migrations -dry-run
```

**两个必须注意的点：**

1. 全新空库走迁移时 `tenants` 为 0 行，需要自行插入首个租户，再重跑一次迁移以生成租户维度策略：

   ```sql
   INSERT INTO tenants (id, slug, name)
   VALUES ('00000000-0000-0000-0000-000000000001', 'default', '默认组织')
   ON CONFLICT DO NOTHING;
   ```

2. 迁移会在 `schema_migrations` 写入版本与 SHA-256。**已应用迁移文件禁止改写**；新增基线必须另开迁移并用 `ON CONFLICT DO NOTHING`。若进程外直接写 `casbin_rule`（迁移 / bootstrap），运行中 API 的内存策略不会同步，正确顺序是 **迁移 → 重启 API → 再验证**。

用全量基线安装的库已经回填了 20 个版本的台账与正确 checksum，`aggrelay-migrate` 会全部跳过，不会重放历史迁移。

---

## 5. 数据库、角色与连接：SQL 说明

`01_创建数据库.sql` 的完整语句（变量形式）与逐项含义：

| 语句 | 作用 | 注意 |
| --- | --- | --- |
| `CREATE ROLE ... LOGIN PASSWORD ...` | 应用登录角色 | `NOSUPERUSER NOCREATEDB NOCREATEROLE`，最小权限 |
| `CREATE DATABASE ... ENCODING 'UTF8' TEMPLATE template0` | 业务库 | 必须 `template0` 才能指定与模板不同的 encoding/locale |
| `ALTER DATABASE ... SET timezone TO 'UTC'` | 库级时区 | 消除 DST 歧义，`TIMESTAMPTZ` 统一存 UTC |
| `REVOKE ALL ON DATABASE ... FROM PUBLIC` | 默认拒绝 | 与服务端 deny-by-default 授权口径一致 |
| `GRANT CONNECT, TEMPORARY ...` | 最小连接权限 | 不给 `CREATE` 之外的库级特权 |

**不创建额外 schema**：全部对象位于 `public`，与迁移及 Go 代码里所有无限定表名一致。
**不启用 `pgcrypto`**：PostgreSQL 13+ 在 `pg_catalog` 内置 `gen_random_uuid()`，`roles.id`、`permission_catalog.id`、`user_external_identities.id` 的默认值可直接工作。

---

## 6. 表与字段（28 张）

`02_创建表结构.sql` 按下列分组给出完整 `CREATE TABLE`；下面列出分组与关键字段，完整字段类型/默认值/约束见文件本身。

| 分组 | 表 | 关键字段 |
| --- | --- | --- |
| 版本 | `schema_migrations` | `version` PK, `checksum`, `applied_at` |
| 租户与用户 | `tenants`, `users`, `registration_requests` | `users.subject_type`、`parent_user_id`、`external_ref`、`profile`、`password_hash` |
| 授权 | `casbin_rule`, `roles`, `permission_catalog` | `ptype/v0..v5`、角色元数据、功能点清单 |
| 审计与安全 | `audit_logs`, `security_events`, `idempotency_keys` | `before_data/after_data` JSONB 快照、`request_hash`、幂等唯一键 |
| 文件 | `files`, `upload_sessions`, `upload_parts` | `object_key UNIQUE`、`sha256 CHAR(64)`、`deleted_at` 逻辑删除 |
| 任务 | `tasks`, `task_receipts` | 状态机、`version` 乐观锁、复合外键同租户 |
| 事件 | `sys_event_outbox`, `sys_event_inbox`, `sys_webhook_inbox` | Outbox/Inbox 幂等唯一、Webhook 外部事件去重 |
| 通知 | `notifications` | `(tenant_id, user_id, source_event_id)` 唯一去重 |
| 用户扩展 | `user_mfa`, `user_mfa_challenge_jtis`, `external_identity_providers`, `user_external_identities` | TOTP 密文、恢复码摘要、已用挑战 jti、provider 目录、`credential_ref` |

一个代表性的完整语句（`users`，合并 0001 + 0016 + 0018 的最终态，节选）：

```sql
CREATE TABLE IF NOT EXISTS users (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    username TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at TIMESTAMPTZ,
    display_name TEXT NOT NULL DEFAULT '',
    email TEXT NOT NULL DEFAULT '',
    phone TEXT NOT NULL DEFAULT '',
    locale TEXT NOT NULL DEFAULT 'zh-CN',
    timezone TEXT NOT NULL DEFAULT 'UTC',
    notes TEXT NOT NULL DEFAULT '',
    last_login_at TIMESTAMPTZ,
    password_changed_at TIMESTAMPTZ,
    must_change_password BOOLEAN NOT NULL DEFAULT false,
    failed_login_attempts INTEGER NOT NULL DEFAULT 0,
    locked_until TIMESTAMPTZ,
    subject_type TEXT NOT NULL DEFAULT 'platform',
    parent_user_id UUID,
    external_ref TEXT NOT NULL DEFAULT '',
    profile JSONB NOT NULL DEFAULT '{}'::jsonb,
    CONSTRAINT users_status_check CHECK (status IN ('active', 'pending', 'frozen', 'disabled', 'closing', 'closed', 'locked'))
);
```

**领域约定（`users.subject_type`）**：「用户 / 管理员 / 财务 / 营运 / 操作员」只是**平台用户的角色**（`admin` / `finance` / `operations` / `operator` 在 `roles` 表里）；「代理 / 客户 / 下游」是**其它类型的用户**，与平台用户一样统统归 `users` 管理，共用同一套认证授权链路。区分维度只有 `subject_type`，不新建账号表、不建租户、不建独立登录体系。角色只描述「能做什么」，主体类型描述「是谁」。

> `02_创建表结构.sql` 还用 `COMMENT ON TABLE / COLUMN` 把这套约定写进数据库字典，DBA 直接 `\d+ users` 即可看到。

---

## 7. 索引（48 个）

`04_创建索引.sql` 中的 48 条语句**逐字取自迁移**，按迁移顺序排列。分类与设计口径：

| 类型 | 例子 | 解决问题 |
| --- | --- | --- |
| 唯一部分索引 | `users_tenant_username_uniq`、`registration_pending_uniq` | 同租户用户名唯一、同租户只允许一条待审批申请，软删除行不参与 |
| 键集分页复合索引 | `tasks_tenant_created_idx` = `(tenant_id, created_at DESC, id DESC)` | 严格 `<` 游标分页，避免 OFFSET 漂移与漏数 |
| 状态过滤部分索引 | `files_deleted_at_idx`、`sys_event_outbox_claim_idx`、`user_mfa_tenant_enabled_idx` | 只索引待清理/可领取/已启用的行，避免索引膨胀 |
| 表达式索引 | `tenants_slug_uniq` 用 `lower(slug)`，`users_tenant_email_idx` 用 `lower(email)` | 大小写不敏感唯一与检索 |
| JSONB GIN | `users_profile_gin_idx` | 主体类型扩展属性的任意键检索 |
| 授权查询索引 | `casbin_rule_p_tenant_subject_idx`、`casbin_rule_g_tenant_user_idx` | p 规则按 `(v1, ptype, v0)`、g 规则按 `(v2, ptype, v0)` |

```sql
CREATE UNIQUE INDEX IF NOT EXISTS users_tenant_username_uniq
    ON users (tenant_id, username)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS users_profile_gin_idx
    ON users USING GIN (profile);
```

---

## 8. 约束

约束分两处：`02_创建表结构.sql` 放表内主键 / 唯一 / CHECK，`03_创建约束.sql` 放迁移中以 `ALTER TABLE ... ADD CONSTRAINT` 追加的 **24 个具名约束**与跨表外键。

| 类别 | 代表语句 |
| --- | --- |
| 枚举 CHECK | `CHECK (status IN ('active','pending','frozen','disabled','closing','closed','locked'))`、`CHECK (subject_type IN ('platform','agent','customer','downstream'))` |
| 长度/格式 CHECK | `CHECK (char_length(sha256) = 64)`、`CHECK (username ~ '^[a-z0-9._-]{3,128}$')` |
| JSONB CHECK | `CHECK (jsonb_typeof(profile) = 'object' AND octet_length(profile::text) <= 65536)` |
| 审计快照 CHECK | `CHECK (octet_length(before_data::text) <= 65536)` |
| 跨表外键 | `task_receipts_task_fk (tenant_id, task_id) → tasks (tenant_id, id) ON DELETE CASCADE` |
| 自引用外键 | `users_parent_user_fk (parent_user_id) → users(id) ON DELETE SET NULL` |
| provider 外键 | `user_external_provider_fk → external_identity_providers(name) ON DELETE RESTRICT`，杜绝幽灵平台绑定 |
| 策略列约定 | `casbin_rule_domain_check`：p 规则租户在 `v1`，g 规则租户在 `v2` |

**关于 `NOT VALID`**：迁移对部分约束使用 `NOT VALID`，只是为兼容已有历史数据。本基线面向全新空库，没有历史行，因此 `03_创建约束.sql` 直接建立**完全生效**的约束（`pg_constraint.convalidated = true`），`verify.sql` 会断言不存在未校验约束。两者对新写入的约束语义相同。

**刻意不新增的约束**：不给 `tenant_id` 加指向 `tenants` 的外键（迁移中没有），租户隔离由应用层查询条件强制；不启用 RLS、不加分区、不加迁移中不存在的列。这是保持"同一套结构"的底线。

---

## 9. 事件：触发器、DDL 事件与定时任务

用户常说的「事件」在 PostgreSQL 里有三种完全不同的东西，本基线逐一说明并给出可执行的 SQL。

### 9.1 实际启用：11 个 DML 事件（`BEFORE UPDATE`）

`05_创建函数与触发器.sql` 建立唯一函数并挂载到 11 张带 `updated_at` 的表：

```sql
CREATE OR REPLACE FUNCTION aggrelay_set_updated_at()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    NEW.updated_at := now();
    RETURN NEW;
END;
$$;

DO $$
DECLARE
    target TEXT;
BEGIN
    FOREACH target IN ARRAY ARRAY[
        'users', 'tenants', 'registration_requests', 'tasks',
        'upload_sessions', 'roles', 'permission_catalog', 'casbin_rule',
        'user_mfa', 'external_identity_providers', 'user_external_identities'
    ] LOOP
        IF to_regclass('public.' || target) IS NOT NULL THEN
            EXECUTE format('DROP TRIGGER IF EXISTS %I ON public.%I',
                'trg_' || target || '_updated_at', target);
            EXECUTE format(
                'CREATE TRIGGER %I BEFORE UPDATE ON public.%I '
                || 'FOR EACH ROW EXECUTE FUNCTION aggrelay_set_updated_at()',
                'trg_' || target || '_updated_at', target);
        END IF;
    END LOOP;
END;
$$;
```

在 0016 之前全库 0 个触发器，`updated_at` 完全依赖各应用层 `UPDATE` 手写，容易漂移；现在由数据库事件统一保证。没有 `updated_at` 列的表（`files`、`audit_logs`、`notifications`、`sys_*`、`upload_parts`、`task_receipts`）不挂载。

### 9.2 DDL 事件触发器：模板，母版默认不启用

PostgreSQL 支持 `CREATE EVENT TRIGGER` 监听 `ddl_command_start` / `ddl_command_end`，可把「谁改了表结构」写入审计表。母版迁移里没有这套对象，因此 `05_创建函数与触发器.sql` 文末给出的是**注释模板**（`ddl_audit` 表 + `aggrelay_log_ddl()` + `CREATE EVENT TRIGGER`），派生平台启用前必须另开迁移、另建审计表并重跑门禁。

### 9.3 定时任务：PostgreSQL 没有 MySQL 的 `CREATE EVENT`

内核没有等价物，需要 `pg_cron` 扩展或外部调度器。母版**不用数据库定时任务**，清理与保留期逻辑放在应用层后台 Worker：

| Worker | 职责 |
| --- | --- |
| `internal/idempotency/middleware.go` | 幂等键过期清理 |
| `internal/audit/security.go` | 安全事件保留期清理 |
| `internal/event/cleanup.go` | Outbox / Inbox 终态清理 |
| `internal/fileretention/retention.go` | 文件逻辑删除保留期与对象清理 |
| `internal/upload/cleanup.go` | 过期上传会话清理 |

`05_创建函数与触发器.sql` 也给出 `pg_cron` 注释模板，并明确警告：启用会造成与 Worker 的「双写清理」，必须先停用对应 Worker。大表按月建分区的定时事件同理，模板见 `deploy/migrations/0015_partitioning_template.sql.example`（`.sql.example` 不会被迁移执行器扫描）。

### 9.4 业务事件表

`sys_event_outbox` / `sys_event_inbox` / `sys_webhook_inbox` 是**数据**，不是 DDL 事件：业务变更与待投递事件写入同一事务，消费方按 `(consumer_name, event_id)` 唯一去重，外部回调按 `(tenant_id, provider, external_event_id)` 唯一去重，抵御供应商重试与重放。

---

## 10. 只读脱敏视图（6 个）

`06_创建脱敏视图.sql` 逐字取自 0016 / 0018：

| 视图 | 用途 | 脱敏要点 |
| --- | --- | --- |
| `v_user_settings` | 用户设置与角色聚合 | 不输出 `password_hash`；角色以 JSON 文本输出，避免 `text[]` 扫描差异 |
| `v_roles_catalog` | 角色元数据 + 权限数/用户数 | 从 `casbin_rule` 聚合，不复制授权事实 |
| `v_permission_catalog` | 功能点 + `in_use` 标记 | 只反映是否已有策略，不替代服务端 `permitted()` |
| `v_user_extensions` | 主体类型 / 上级 / 扩展属性 / MFA 开关 | 不输出密文 |
| `v_user_mfa_status` | MFA 状态 | 只输出 `has_secret` / `has_pending` 布尔派生列；绝不输出 `totp_secret_enc`、`pending_secret_enc`、`last_challenge_jti`、`recovery_codes` |
| `v_user_external_identities` | 第三方账号绑定 | 只输出 `has_credential_ref` 布尔标记，不输出 `credential_ref` 明文 |

```sql
CREATE OR REPLACE VIEW v_user_mfa_status AS
SELECT
    user_id::text AS user_id,
    tenant_id::text AS tenant_id,
    enabled,
    (COALESCE(totp_secret_enc, ''::bytea) <> ''::bytea
     OR COALESCE(pending_secret_enc, ''::bytea) <> ''::bytea) AS has_secret,
    confirmed_at,
    last_verified_at,
    (pending_secret_enc IS NOT NULL) AS has_pending,
    failed_attempts,
    jsonb_array_length(recovery_codes) AS recovery_codes_remaining
FROM user_mfa;
```

`has_secret` 是阶段 9 浏览器回归发现的真实缺陷修复：关闭 MFA 只停用、不删除密钥，前端必须据此允许重新开启，而不能从 `confirmed_at` 推断。

---

## 11. 初始化数据

`07_初始化数据.sql` 用 psql 变量注入首个租户，随后所有 INSERT 语句逐字取自迁移：

```sql
\if :{?tenant_id}
\else
  \set tenant_id '00000000-0000-0000-0000-000000000001'
\endif

INSERT INTO tenants (id, slug, name)
VALUES (:'tenant_id'::uuid, :'tenant_slug', '默认组织')
ON CONFLICT DO NOTHING;
```

| 数据 | 条数 | 来源 | 说明 |
| --- | --- | --- | --- |
| 租户 | 1（可覆盖） | 基线补齐 | 迁移路径空库不会自动生成 |
| 角色元数据 | 7 / 租户 | 0024 定稿：admin=超级管理员、manager、finance、operations、operator、agent、customer | 代理/客户是角色；主体类型仍用 subject_type |
| 功能点清单 | 44 | 0016（30）+ 0018（10）+ 0023（1）+ 0024（3 user-security） | 与 `app.go permitted()`、前端 `permission-catalog.js`、bootstrap 四处同源 |
| provider 目录 | 6 | 0018 | 端点使用 `example.com` 保留示例域，真实地址由配置注入 |
| p 策略 | ≥80 / 租户 | 0014/0017/0019/0023/0024 合并基线 | admin 含 user-security；manager/业务/下游分档 |

策略插入保持迁移原文的 `FROM tenants t CROSS JOIN (VALUES ...)` 形态，因此新增租户后重跑 `07_初始化数据.sql` 即可补齐基线，且 `ON CONFLICT DO NOTHING` 不覆盖管理员在权限矩阵里的自定义调整：

```sql
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, v.obj, v.act
FROM tenants t
CROSS JOIN (VALUES
    ('/api/v1/user-extensions', 'GET'),
    ('/api/v1/user-mfa',        'POST')
) AS v(obj, act)
ON CONFLICT DO NOTHING;
```

**绝不内置任何账号**：不插入 `users`、不写密码哈希、不写 `g` 规则。首个管理员由 `aggrelay-bootstrap` 创建。`verify.sql` 会断言 `users` 为 0 行。

---

## 12. 迁移版本台账与 SHA-256（关键）

`08_迁移版本台账.sql` 由脚本按 `deploy/migrations/*.sql` 的真实内容生成：

```sql
INSERT INTO schema_migrations (version, checksum) VALUES
    ('0001_users', '<64 位 SHA-256>'),
    ...
    ('0019_user_extension_policy_baseline', '<64 位 SHA-256>')
ON CONFLICT (version) DO UPDATE
SET checksum = EXCLUDED.checksum
WHERE schema_migrations.checksum <> EXCLUDED.checksum;
```

**为什么必须回填**：`internal/migrate/migrate.go` 以 `schema_migrations.version + checksum` 判断迁移是否已应用。若用基线建库却不回填，后续执行 `aggrelay-migrate` 会重放全部 21 个迁移；虽然都是幂等语句，但会掩盖真实升级路径，且一旦迁移文件被改动会触发「已应用但文件内容已变化」错误。

**怎么保证不过期**：G17 门禁实时计算 `deploy/migrations/*.sql` 的 SHA-256，与 `08_迁移版本台账.sql` 中的每一条比对；任何迁移文件改动（包括新加 0022）都会让门禁失败，必须重新生成台账并重跑验证。生成器为一次性脚本，不入库；重新生成时只需按同样的规则写入 `sql/08_迁移版本台账.sql`。

---

## 13. 验收方法与 SQL

`verify.sql` 用 4 组断言，全部通过才输出 `VERIFY_OK`：

1. **对象存在性**：28 张表（`to_regclass`）、50 个索引（`pg_indexes`）、6 个视图（`pg_class.relkind='v'`）、12 个触发器（`pg_trigger`）、追加约束（`pg_constraint`）、1 个函数（`to_regprocedure`）。
2. **初始化数据**：`tenants >= 1`、`roles >= 6 × 租户数`、`permission_catalog = 41`、`external_identity_providers = 6`、`schema_migrations = 22`、`users = 0`、`p 策略 >= 67 × 租户数`，且 checksum 均为 64 位小写十六进制。
3. **脱敏与约束生效**：所有视图输出列名不含 `password_hash|secret_enc|recovery_codes|challenge_jti|access_token|refresh_token|client_secret`；不存在 `convalidated = false` 的约束。
4. **留证输出**：对象数量汇总、触发器清单、迁移版本台账。

手工抽查示例（任选）：

```sql
-- 表与字段
SELECT table_name, count(*) AS columns
FROM information_schema.columns
WHERE table_schema = 'public'
GROUP BY table_name ORDER BY table_name;

-- 索引与定义
SELECT indexname, indexdef FROM pg_indexes
WHERE schemaname = 'public' ORDER BY indexname;

-- 约束是否生效
SELECT conname, contype, convalidated
FROM pg_constraint c JOIN pg_class r ON r.oid = c.conrelid
JOIN pg_namespace n ON n.oid = r.relnamespace
WHERE n.nspname = 'public' ORDER BY conname;

-- 触发器事件
SELECT r.relname, t.tgname
FROM pg_trigger t JOIN pg_class r ON r.oid = t.tgrelid
JOIN pg_namespace n ON n.oid = r.relnamespace
WHERE n.nspname = 'public' AND NOT t.tgisinternal ORDER BY r.relname;
```

DDL 执行成功不等于上线成功。完整上线验证还须：`node --test tests/gates/*.test.mjs`、`go build/vet/test ./...`、`npm run build:secure`、真实登录 API 综合测试（含 401 / 403 / MFA 二步 / 设置端点 / 审计查询）、浏览器回归、远端结构与审计复核。证据统一记录到 `docs/reports/verification/`。

---

## 14. 升级、回滚与多实例边界

| 场景 | 做法 |
| --- | --- |
| 全新安装 | `install.sql` → `verify.sql` → `aggrelay-bootstrap` |
| 已有库升级 | **只**用 `aggrelay-migrate -dir deploy/migrations`；新增基线另开纯 additive 迁移，已应用迁移的 SHA-256 不可改写 |
| 演练库回滚 | 确认无业务连接后 `DROP DATABASE <演练库>;`，不要逐表 DROP |
| 基线安装失败 | 修复报错文件后直接重跑 `install.sql`：全部语句幂等（`IF NOT EXISTS` / `ON CONFLICT DO NOTHING` / `DROP CONSTRAINT IF EXISTS` 后重建 / `CREATE OR REPLACE`） |
| 新增租户 | 插入 `tenants` 后重跑 `07_初始化数据.sql` 补齐角色与策略 |
| 进程外写 `casbin_rule` | 迁移 / bootstrap / 手工 SQL 都不会同步运行中 API 的内存策略：**迁移 → 重启 API → 再验证**；多实例策略同步仍未实现 |
| 大表分区 | 只提供模板 `0015_partitioning_template.sql.example`，未在真实 PG18.7 上执行，启用前需完整回放与压测 |

---

## 15. 安全与合规

- **不内置账号与口令**：`users` 初始 0 行；口令只经 psql 变量 / 环境变量 / stdin 传递。
- **最小权限**：应用角色无 `SUPERUSER/CREATEDB/CREATEROLE`；`PUBLIC` 的库连接权限被回收。
- **密钥脱敏**：TOTP 密钥以 AES-256-GCM 密文存 `BYTEA`，恢复码只存 SHA-256 摘要，第三方令牌只存 `credential_ref`；视图、审计快照与接口响应均不暴露。
- **示例域**：provider 端点全部为 `https://*.example.com`（RFC 2606），真实地址由派生平台注入；仓库禁止固化真实 IP、域名、口令与私钥。
- **审计**：所有设置变更在应用层 `BeginTx` + 同事务写 `audit_logs.before_data/after_data` + `Commit`，失败整体回滚；`audit_logs_*` 索引支撑按租户/目标/动作/操作人追溯。
- **授权事实源唯一**：`casbin_rule` 是唯一权威；`roles` / `permission_catalog` 只存元数据，`enabled` 不是授权开关，服务端 `permitted()` 始终强制，前端隐藏不能替代授权。
- **传输**：同机回环可用 `SSLMode: disable`；跨机必须 `require` / `verify-full`，并在 `pg_hba.conf` 与连接池两侧一致配置。

---

## 16. 常见问题

| 现象 | 原因 | 处理 |
| --- | --- | --- |
| `CREATE DATABASE cannot run inside a transaction block` | 把 `01_创建数据库.sql` 包进了事务或用图形客户端整体执行 | 该文件必须单独 `psql -f`，且不加 `BEGIN` |
| `invalid locale name: "C.UTF-8"` | 目标系统无该 locale（Windows 10/11 常见） | Windows 执行 `psql ... -v db_locale=C -f sql/01_创建数据库.sql`；Linux 可改用 `en_US.UTF-8` |
| `permission denied to create extension` | 误以为需要 `pgcrypto` | PG13+ 内置 `gen_random_uuid()`，无需扩展 |
| `aggrelay-migrate` 报「已应用但文件内容已变化」 | 迁移文件被改动，或台账 checksum 过期 | 恢复迁移文件；若确需改迁移则另开新版本并重新生成 `08_迁移版本台账.sql`，G17 会拦截漂移 |
| 新装后登录 `/auth/me` 角色为空 / 新端点 403 | 进程外写 `casbin_rule` 未同步运行中 API | 重启 API 后重测（见 §14） |
| `verify.sql` 报「存在 NOT VALID 约束」 | 库由增量迁移升级而来，不是基线安装 | 对历史数据校验后执行 `ALTER TABLE ... VALIDATE CONSTRAINT ...`，或只在基线安装库上验收 |
| `\ir: could not open file` | 用非 psql 客户端执行 `install.sql`；或 **Windows 版 psql 无法解析 `\ir` 的中文文件名**（文件实际存在） | 必须用 `psql -f`；Ubuntu 用 `install.sql`；Windows 按 §2 顺序逐个 `psql -f sql/0X_*.sql` 执行，`-f` 直接给中文路径可用 |
| `COMMENT ON COLUMN <table>.CHECK` 报错 | 生成器把 CHECK 约束关键字误当成列名 | 由 G17-12 门禁锁定：列注释必须指向真实列 |

---

## 17. 事实源、门禁与证据边界

| 事实源 | 位置 |
| --- | --- |
| 结构最终态 | `deploy/migrations/0001~0024`（`0015` 为 `.sql.example` 模板，不执行） |
| 迁移台账规则 | `internal/migrate/migrate.go` 的 `createTableSQL` / `Checksum` / `Run` |
| 连接参数 | `configs/aggrelay-api.yaml.example` 的 `Database` 段 |
| 部署口径 | `docs/deployment/生产部署指南.md` §4.4 |
| 权限清单四处同源 | `internal/app/app.go` `permitted()` / `web/src/config/permission-catalog.js` / 0016+0018 回填 / 0014+0017+0019 基线 + `internal/bootstrap/bootstrap.go` |

**G17 门禁**（`tests/gates/sql-baseline.test.mjs`）锁死：

1. `sql/` 文件齐备且全部为严格 UTF-8；
2. `08_迁移版本台账.sql` 的版本集合与 SHA-256 与真实迁移文件逐条一致；
3. `02/03/04/05/06` 中的表 / 索引 / 视图 / 触发器 / 具名约束集合覆盖迁移中的同名对象，且不引入迁移中不存在的业务表或索引；
4. `07_初始化数据.sql` 的功能点条目与 `app.go`、前端清单、bootstrap 同源；
5. `verify.sql` 的清单项数与迁移一致，且 `README.md` 含完整创建方法、SQL 语句与验收命令；
6. `sql/` 不含真实 IP、真实域名、口令或私钥。

**证据边界**：G17 只做静态比对，不连接数据库、不执行 SQL、不证明 SQL 在 PostgreSQL 18.7 上执行成功。真实实跑证据由 `verify.sql` 在独立临时库执行并留档；二维码图片、真实 OAuth2 授权码交换与令牌轮换、角色继承 / SoD / 动态菜单 / 数据级权限仍未实现；`go test -race`、真实并发压测、真机 RTL / 屏幕阅读器回归未执行。
