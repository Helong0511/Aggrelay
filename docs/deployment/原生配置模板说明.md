# 阶段 3：原生配置模板说明

更新时间：2026-12-02  
目标：Ubuntu 24.04 LTS，PostgreSQL 16.16、PgBouncer 1.26.1、Redis 7.4.12、Nginx、systemd  
状态：2026-12-02 已在 WSL2 Ubuntu 24.04 完成 systemd 单元校验与临时 HTTPS 入口验证；真实独立服务器、域名与证书仍未提供，完整 G3 仍受阻。

## 1. 模板与安装位置

| 仓库模板 | 目标位置 | 说明 |
|---|---|---|
| [PostgreSQL 配置片段](../../deploy/postgresql/postgresql.conf.template) | `/etc/postgresql/16/main/conf.d/aggrelay.conf` | 合并到 Ubuntu 原生配置，不覆盖整个主配置 |
| [PgBouncer 配置](../../deploy/pgbouncer/pgbouncer.ini.template) | `/etc/pgbouncer/pgbouncer.ini` | transaction pooling，仅回环地址 |
| [PgBouncer 用户示例](../../deploy/pgbouncer/userlist.txt.example) | `/etc/pgbouncer/userlist.txt` | 替换三个独立 SCRAM verifier，权限 0600 |
| [Redis 配置](../../deploy/redis/aggrelay-redis.conf.template) | `/etc/redis/aggrelay-redis.conf` | 缓存模式，RDB/AOF 初始关闭 |
| [Redis ACL 示例](../../deploy/redis/aggrelay-users.acl.example) | `/etc/redis/aggrelay-users.acl` | 替换应用密码，权限 0600 |
| [Go systemd 单元](../../deploy/systemd/aggrelay-go.service) | `/etc/systemd/system/aggrelay-go.service` | `WorkingDirectory` 与二进制位于 `/data/Aggrelay`，`EnvironmentFile` 注入数据库、Redis、JWT 与 Webhook 秘密 |
| [Redis systemd 单元](../../deploy/systemd/aggrelay-redis.service) | `/etc/systemd/system/aggrelay-redis.service` | 与发行版默认 Redis 服务区分，避免双重启动 |
| [PostgreSQL 资源覆盖](../../deploy/systemd/postgresql@16-main.service.d/30-aggrelay-resources.conf) | `/etc/systemd/system/postgresql@16-main.service.d/30-aggrelay-resources.conf` | 仅覆盖资源控制 |
| [PgBouncer 资源覆盖](../../deploy/systemd/pgbouncer.service.d/30-aggrelay-resources.conf) | `/etc/systemd/system/pgbouncer.service.d/30-aggrelay-resources.conf` | 仅覆盖资源控制 |
| [Nginx 资源覆盖](../../deploy/systemd/nginx.service.d/30-aggrelay-resources.conf) | `/etc/systemd/system/nginx.service.d/30-aggrelay-resources.conf` | 仅覆盖资源控制 |
| [Nginx 内网入口](../../deploy/nginx/nginx.conf.template) | `/etc/nginx/nginx.conf` | 仅监听 `127.0.0.1:8080`，转发到 `127.0.0.1:18080`，并 include `conf.d` |
| [Nginx 公网 HTTPS 入口](../../deploy/nginx/aggrelay-tls.conf.template) | `/etc/nginx/conf.d/aggrelay-tls.conf` | 80 跳转 443，TLS 1.2/1.3，上传上限 100 MiB，安全响应头 |

所有数值以 [resource-budget.json](../../configs/resource-budget.json) 为准。禁止在目标机直接覆盖已有配置；先盘点、备份并评估差异。

## 2. 生产安装顺序

### 2.1 用户、目录与权限

```bash
sudo groupadd --system aggrelay 2>/dev/null || true
sudo useradd --system --gid aggrelay --home /data/Aggrelay --shell /usr/sbin/nologin aggrelay 2>/dev/null || true
sudo install -d -o root -g root -m 0755 /data/Aggrelay /data/Aggrelay/bin /etc/aggrelay
sudo install -d -o aggrelay -g aggrelay -m 0750 /data/Aggrelay/files /data/Aggrelay/backups /var/log/aggrelay
```

二进制与配置文件只允许 root 写入：

```bash
sudo install -o root -g root -m 0755 aggrelay-api aggrelay-migrate /data/Aggrelay/bin/
sudo install -o root -g aggrelay -m 0640 config.yaml /etc/aggrelay/config.yaml
```

### 2.1.1 生产目录约定

| 目录 | 属主/权限 | 用途 |
|---|---|---|
| `/data/Aggrelay` | `root:root 0755` | 部署根目录，systemd `WorkingDirectory` |
| `/data/Aggrelay/bin` | `root:root 0755` | `aggrelay-api`、`aggrelay-migrate`、`aggrelay-bootstrap` |
| `/data/Aggrelay/files` | `aggrelay:aggrelay 0750` | `FileStorage.RootDir`：正式对象、分片与 staging |
| `/data/Aggrelay/backups` | `aggrelay:aggrelay 0750` | 本机逻辑备份与恢复演练 |
| `/etc/aggrelay` | `root:root 0755` | 配置、`aggrelay.env` 秘密与 TLS 证书 |
| `/var/log/aggrelay` | `aggrelay:aggrelay 0750` | systemd `LogsDirectory` 与备份日志 |

`/data` 必须是独立数据盘挂载点；文件中心对象与分片只写入 `/data/Aggrelay/files`，不得回退到 `/opt` 或 `/var/lib`。生产配置中的 `FileStorage.RootDir` 必须设为 `/data/Aggrelay/files`。由于二进制从 `/data/Aggrelay/bin` 直接执行，`/data` 挂载不得使用 `noexec`，否则 systemd 无法启动服务。

配置中的 `Database.PasswordEnv`、`Redis.PasswordEnv`、`Auth.JWTSecretEnv`、`Webhook.SecretEnv` 默认分别为 `AGGRELAY_DB_PASSWORD`、`AGGRELAY_REDIS_PASSWORD`、`AGGRELAY_JWT_SECRET`、`AGGRELAY_WEBHOOK_SECRET`；进程只从环境变量读取秘密，不读取配置内明文。

### 2.2 受控秘密文件

```bash
sudo install -o root -g root -m 0600 /dev/null /etc/aggrelay/aggrelay.env
sudo tee /etc/aggrelay/aggrelay.env >/dev/null <<'EOF'
AGGRELAY_DB_PASSWORD=REPLACE_WITH_DB_PASSWORD
AGGRELAY_REDIS_PASSWORD=REPLACE_WITH_REDIS_PASSWORD
AGGRELAY_JWT_SECRET=REPLACE_WITH_LONG_RANDOM_SECRET
AGGRELAY_WEBHOOK_SECRET=REPLACE_WITH_WEBHOOK_SECRET
EOF
sudo chmod 0600 /etc/aggrelay/aggrelay.env
```

- 文件必须为 `0600`、属主 `root`，不得进入 Git、镜像或日志。
- systemd `EnvironmentFile` 不解析 shell 引号与变量展开，值中不要使用空格或引号包裹。
- 缺失任一秘密时服务启动失败并记录原因，不会以空密钥运行。

### 2.3 HTTPS 证书与域名

1. 通过受控渠道取得证书，放置为 `/etc/aggrelay/tls/fullchain.pem` 与 `/etc/aggrelay/tls/privkey.pem`；私钥权限 `0600`、属主 `root`。
2. 复制 `deploy/nginx/aggrelay-tls.conf.template` 到 `/etc/nginx/conf.d/aggrelay-tls.conf`，替换全部 `REPLACE_WITH_PUBLIC_HOSTNAME`。
3. 安装前确认发行版默认站点不再占用 80 端口，例如移除 `/etc/nginx/sites-enabled/default`。
4. 执行 `sudo nginx -t && sudo systemctl reload nginx`。

仓库内不存在任何真实域名、证书或私钥；占位配置不能直接用于生产。

## 3. 安全边界

- PostgreSQL、PgBouncer、Redis 和 Nginx 内网入口仅绑定回环地址，不应对公网开放 5432、6379、6432 或 8080。
- 公网只开放 80 与 443；80 仅返回 301 跳转。
- PgBouncer 管理和统计账号独立，管理入口不得暴露公网。
- Redis 默认用户关闭，应用只拥有 `aggrelay:*` 键域和受限命令。
- 所有示例与模板只含占位符；真实秘密与证书由受控部署流程注入，不进入 Git。
- 同机 Redis RDB/AOF 关闭不表示数据无需持久化；当前 Redis 只用于可重建缓存。
- Nginx 访问日志不记录查询字符串；TLS 入口附加 HSTS、`nosniff`、`DENY` 与 `no-referrer` 响应头。

## 4. 本地静态门禁

```powershell
node --test tests/gates/config-templates.test.mjs
```

该测试检查必要参数、预算一致性、回环监听、秘密占位、API 上游端口、上传上限、TLS 入口结构与禁用容器入口，不验证软件实际语法、证书链、账号权限或启动结果。

## 5. 2026-12-02 WSL2 验证结果

- 将 Go 单元以生产权限（`0644`）复制到临时路径后，`systemd-analyze verify` 退出码为 0；WSL 内尚未安装 `/data/Aggrelay/bin/aggrelay-api`，因此会出现该可执行文件缺失的预期提示。直接从 `/mnt/e` 校验还会提示可执行位和全局可写，这是 Windows 挂载属性，不代表仓库模板本身权限。
- 使用临时自签证书与独立 Nginx 主配置加载 TLS 模板，`nginx -t` 通过；`https://127.0.0.1:18443/healthz` 与 `/readyz` 均返回 200，80 端口等价测试返回 301 且 `Location` 指向 HTTPS，安全响应头存在。
- 按生产布局完成冒烟部署：将 `aggrelay-api` 构建到 `/data/Aggrelay/bin`，使用仓库 systemd 单元以临时实例名启动，进程以 `aggrelay` 用户运行，`WorkingDirectory=/data/Aggrelay`、`ReadWritePaths=/data/Aggrelay /var/log/aggrelay` 生效；18081 端口 `/healthz`、`/readyz` 均返回 200，`/data/Aggrelay/files` 可由 `aggrelay` 写入。验证后已停止临时实例、恢复原配置并删除临时目录，现有验证实例未受影响。
- 以上验证运行在 WSL2，证书为临时自签，端口为临时高位端口；不能替代真实服务器、真实域名证书、跨机访问与公网链路验证。

## 6. Ubuntu 目标机待执行验证

以下是目标机验收清单，尚未在真实独立服务器执行：

```bash
sudo systemd-analyze verify /etc/systemd/system/aggrelay-redis.service /etc/systemd/system/aggrelay-go.service
sudo nginx -t -c /etc/nginx/nginx.conf
systemctl is-active postgresql@16-main pgbouncer aggrelay-redis aggrelay-go nginx
pg_isready -h 127.0.0.1 -p 5432
redis-cli -h 127.0.0.1 -p 6379 --no-auth-warning PING
curl -fsS http://127.0.0.1:8080/healthz
curl -fsS http://127.0.0.1:8080/readyz
curl -fsS http://127.0.0.1:8080/metrics >/dev/null
curl -fsS https://REPLACE_WITH_PUBLIC_HOSTNAME/healthz
curl -fsS https://REPLACE_WITH_PUBLIC_HOSTNAME/readyz
systemctl show postgresql@16-main pgbouncer aggrelay-redis aggrelay-go nginx -p MemoryHigh -p MemoryMax -p CPUWeight -p IOWeight -p TasksMax -p LimitNOFILE
sudo ss -lntup
```

Redis PING 必须结合 ACL 认证方式调整，示例命令不携带密码；若默认无认证 PING 被拒绝，应记录为认证生效证据，而不是关闭 ACL。

PgBouncer 使用独立管理/统计账号通过受控本机连接执行 `SHOW POOLS`、`SHOW STATS`、`SHOW DATABASES`、`SHOW CONFIG`。PostgreSQL/PgBouncer 需完成 session 状态、协议级 prepared statements、并发事务交错、连接取消、断开与恢复测试。

完成真实安装后，还需检查软件实际版本、配置加载来源、文件权限、服务重启、开机自启、cgroup v2、RSS、CPU、IO、fd、日志轮转和磁盘/inode。任何失败必须修复后重测，不能通过关闭 ACL、监听公网或删除测试绕过。

## 7. 数据库迁移

迁移由 `cmd/aggrelay-migrate` 执行，按文件名字典序幂等应用 `deploy/migrations/*.sql`，并在 `schema_migrations` 记录版本、SHA-256 校验和与写入时间。首次部署与升级使用同一命令：

```bash
/data/Aggrelay/bin/aggrelay-migrate -config /etc/aggrelay/config.yaml -dry-run
/data/Aggrelay/bin/aggrelay-migrate -config /etc/aggrelay/config.yaml
```

- 已应用的迁移文件禁止修改；校验和不一致会直接失败，避免生产库与仓库脚本不一致。
- 每个迁移文件自带 `BEGIN/COMMIT`，失败由数据库回滚；版本记录在迁移成功后单独写入，因此迁移脚本必须保持可重复执行（使用 `IF NOT EXISTS` 或先 `DROP ... IF EXISTS`）。
- 迁移必须在 API 进程启动前完成；本机已在全新 PostgreSQL 15.17 库上验证首次应用 12 个、重复执行 0 个。
- 目标 PostgreSQL 16 与 PgBouncer 事务池下的执行未验证；建议迁移直连 PostgreSQL，不经过 PgBouncer。

## 8. 备份恢复与 RPO/RTO

当前提供逻辑备份（`pg_dump` 自定义格式）与异库恢复（`pg_restore`），适合小规模部署与迁移演练；不包含 WAL 归档，因此 RPO 取决于备份间隔，不能承诺接近 0。

```bash
# 备份：原子落盘、pg_restore --list 校验、按保留天数清理旧文件
bash scripts/linux/backup.sh

# 环境变量（脚本默认备份目录已为 /data/Aggrelay/backups）
# AGGRELAY_BACKUP_DIR=/data/Aggrelay/backups
# AGGRELAY_BACKUP_RETENTION_DAYS=14
# PGHOST=127.0.0.1 PGPORT=5432 PGUSER=aggrelay PGDATABASE=aggrelay

# cron 示例：每天 02:30 执行，密码通过 ~/.pgpass 或受控环境注入，不写进命令行
30 2 * * * aggrelay PGDATABASE=aggrelay AGGRELAY_BACKUP_DIR=/data/Aggrelay/backups AGGRELAY_BACKUP_RETENTION_DAYS=14 bash /data/Aggrelay/scripts/linux/backup.sh >> /var/log/aggrelay/backup.log 2>&1

# 恢复：先创建空库，再执行；脚本会拒绝非空目标库
createdb -h 127.0.0.1 -p 5432 -U aggrelay aggrelay_restore
bash scripts/linux/restore.sh /data/Aggrelay/backups/xxx.dump aggrelay_restore
```

恢复后至少核对表数量、`schema_migrations` 版本数、关键表行数、索引与约束数量，再切换应用连接。

本机演练（PostgreSQL 15.17，临时库 `aggrelay_test`，数据量较小）：备份 0.635s、54,401 字节；恢复到全新库 0.633s；恢复前后均为 15 张表、45 个索引、197 个约束（含 `schema_migrations`），`users=7`、`tasks=5`、`notifications=6` 行一致。

目标 PostgreSQL 16、真实数据量、跨机恢复与 cron/systemd 定时触发未验证；备份脚本已在本机通过 Git Bash + PostgreSQL 15.17 实测，保留策略与非空库拒绝恢复均已验证。RPO/RTO 需在目标环境按实际数据量重新测量。若需更低 RPO，应改用物理备份 + WAL 归档（如 pgBackRest/WAL-G），当前仓库未提供该配置。

## 9. 当前阻断与后续

缺少真实独立 Ubuntu 24.04 服务器、域名与受信任证书、生产秘密注入授权，完整 G3 保持受阻。systemd 秘密注入与 HTTPS 入口模板已在本机 WSL2 完成静态与临时端到端验证，但真实公网链路、证书链、跨机部署、跨机备份恢复与目标机故障演练均未执行；在这些条件满足前，不宣称配置可上线。
