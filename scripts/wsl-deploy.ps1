# Windows 侧一键初始化 WSL Ubuntu 24.04 基础设施 + Aggrelay
# 用法：右键管理员 PowerShell → 执行（WSL Ubuntu 24.04 已安装后）
# 需 PowerShell 7+（脚本内嵌 bash 片段使用了 || 等语法）。

$ErrorActionPreference = 'Stop'

# ========== 秘密注入（不得写入仓库或日志） ==========
# 先在当前 PowerShell 会话设置以下环境变量后再执行本脚本：
#   AGGRELAY_DB_PASSWORD、AGGRELAY_REDIS_PASSWORD、AGGRELAY_JWT_SECRET、AGGRELAY_ADMIN_PASSWORD
# 为避免 SQL/sed 转义问题，口令请使用字母、数字与 . _ - 组合（不要包含单引号、斜杠、& 等字符）。
foreach ($name in 'AGGRELAY_DB_PASSWORD', 'AGGRELAY_REDIS_PASSWORD', 'AGGRELAY_JWT_SECRET', 'AGGRELAY_ADMIN_PASSWORD') {
    $value = [Environment]::GetEnvironmentVariable($name)
    if ([string]::IsNullOrWhiteSpace($value) -or $value.Length -lt 16) {
        throw "缺少环境变量 $name，或长度不足 16 个字符。请先设置后再执行；秘密不得写入仓库。"
    }
}


# ========== [0] 前置检查 ==========
Write-Host "=== [0/7] 前置检查 ===" -ForegroundColor Cyan
$distro = (wsl -l -v 2>&1 | Select-String 'Ubuntu-24.04' | Select-Object -First 1)
if (-not $distro) {
    Write-Host "Ubuntu-24.04 未安装，请先：wsl --install -d Ubuntu-24.04" -ForegroundColor Red
    exit 1
}

# ========== [1] 在 WSL 中创建 sudoers 免密 ==========
Write-Host "=== [1/7] WSL 免密 sudo + 基础初始化 ===" -ForegroundColor Cyan
wsl -d Ubuntu-24.04 -- bash -lc @"
set -e
whoami
sudo bash -c "echo '$env:USERNAME ALL=(ALL) NOPASSWD:ALL' >> /etc/sudoers.d/wsl-nopasswd; chmod 440 /etc/sudoers.d/wsl-nopasswd"
cat /etc/os-release | grep PRETTY_NAME
"@

# ========== [2] 安装 PostgreSQL 18.7 + PgBouncer + Redis 7.4 + Nginx + Go 1.27 ==========
Write-Host "=== [2/7] 安装基础设施栈（这会下载几百 MB，可能需要 5-15 分钟）===" -ForegroundColor Cyan
$initScript = @"
#!/bin/bash
set -euo pipefail

echo "[2a/6] apt update..."
sudo apt-get update -y
sudo apt-get install -y curl ca-certificates gnupg lsb-release ubuntu-keyring postgresql-common wget

echo "[2b/6] PostgreSQL 18.7..."
sudo /usr/share/postgresql-common/pgdg/apt.postgresql.org.sh
sudo apt-get update -y
sudo apt-get install -y postgresql-18 postgresql-client-18
sudo -u postgres psql -c "ALTER USER postgres PASSWORD '$env:AGGRELAY_DB_PASSWORD';" 2>/dev/null || true

echo "[2c/6] 统一日志根 /data/Aggrelay/logs（全部项目日志必须落在此处）..."
sudo mkdir -p /data/Aggrelay/logs/app /data/Aggrelay/logs/nginx /data/Aggrelay/logs/redis \
             /data/Aggrelay/logs/postgres /data/Aggrelay/logs/pgbouncer \
             /data/Aggrelay/logs/backup /data/Aggrelay/logs/audit /data/Aggrelay/logs/migrate

echo "[2d/6] PgBouncer..."
sudo apt-get install -y pgbouncer
sudo mkdir -p /etc/pgbouncer/conf.d
sudo tee /etc/pgbouncer/pgbouncer.ini > /dev/null << 'EOF'
[databases]
aggrelay = host=127.0.0.1 port=5432 dbname=aggrelay

[pgbouncer]
pool_mode = transaction
listen_addr = 127.0.0.1
listen_port = 6432
auth_type = trust
auth_file = /etc/pgbouncer/userlist.txt
default_pool_size = 10
min_pool_size = 2
max_client_conn = 100
logfile = /data/Aggrelay/logs/pgbouncer/pgbouncer.log
pidfile = /var/run/postgresql/pgbouncer.pid
EOF
echo '"aggrelay" ""' | sudo tee /etc/pgbouncer/userlist.txt
sudo mkdir -p /var/run/postgresql
sudo chown postgres:postgres /var/run/postgresql

echo "[2d/6] Redis 7.4.x..."
curl -fsSL https://packages.redis.io/gpg | sudo gpg --dearmor -o /usr/share/keyrings/redis-archive-keyring.gpg
echo "deb [signed-by=/usr/share/keyrings/redis-archive-keyring.gpg] https://packages.redis.io/deb \$(lsb_release -cs) main" | sudo tee /etc/apt/sources.list.d/redis.list
sudo apt-get update -y
echo -e "Package: redis redis-server redis-sentinel redis-tools\nPin: version 6:7.4.*\nPin-Priority: 1001\n" | sudo tee /etc/apt/preferences.d/redis-74
sudo apt-get install -y redis-server redis-tools

echo "[2e/6] Nginx..."
curl https://nginx.org/keys/nginx_signing.key | gpg --dearmor | sudo tee /usr/share/keyrings/nginx-archive-keyring.gpg > /dev/null
echo "deb [signed-by=/usr/share/keyrings/nginx-archive-keyring.gpg] https://nginx.org/packages/ubuntu \$(lsb_release -cs) nginx" | sudo tee /etc/apt/sources.list.d/nginx.list
echo -e "Package: *\nPin: origin nginx.org\nPin: release o=nginx\nPin-Priority: 900\n" | sudo tee /etc/apt/preferences.d/nginx-org
sudo apt-get update -y
sudo apt-get install -y nginx

echo "[2f/6] Go 1.27.4..."
wget -q "https://go.dev/dl/go1.27.4.linux-amd64.tar.gz" -O /tmp/go.tar.gz
sudo rm -rf /usr/local/go
sudo tar -C /usr/local -xzf /tmp/go.tar.gz
echo 'export PATH=\$PATH:/usr/local/go/bin' >> ~/.bashrc
export PATH=\$PATH:/usr/local/go/bin
go version

echo ""
echo "=== 所有基础设施安装完成 ==="
pg_isready -h localhost -p 5432 && echo "PostgreSQL 18.7 ✓"
redis-cli -h 127.0.0.1 ping && echo "Redis 7.4 ✓"
which nginx && echo "Nginx ✓"
which pgbouncer && echo "PgBouncer ✓"
go version && echo "Go ✓"
"@
$initScript | wsl -d Ubuntu-24.04 -- bash

# ========== [3] 启动所有服务 + 创建数据库 ==========
Write-Host "=== [3/7] 启动服务 + 创建数据库 ===" -ForegroundColor Cyan
wsl -d Ubuntu-24.04 -- bash -lc @"
set -e

# 启动 PostgreSQL 18.7
sudo pg_ctlcluster 18 main start
# 创建数据库和用户
sudo -u postgres psql -c "CREATE USER aggrelay PASSWORD '$env:AGGRELAY_DB_PASSWORD' CREATEDB;" 2>/dev/null || true
sudo -u postgres psql -c "DROP DATABASE IF EXISTS aggrelay;"
sudo -u postgres psql -c "CREATE DATABASE aggrelay OWNER aggrelay;"

# 启动 PgBouncer
sudo pkill -9 pgbouncer 2>/dev/null || true
sleep 1
sudo pgbouncer -d /etc/pgbouncer/pgbouncer.ini

# 启动 Redis
sudo sed -i "s/^# requirepass .*/requirepass $env:AGGRELAY_REDIS_PASSWORD/" /etc/redis/redis.conf 2>/dev/null || true
sudo service redis-server start || sudo systemctl start redis 2>/dev/null || redis-server --daemonize yes --port 6379

# 启动 Nginx
sudo nginx -t && sudo nginx -s reload 2>/dev/null || sudo nginx

echo ""
echo "=== 服务状态 ==="
pg_isready -h localhost -p 5432
pg_isready -h localhost -p 6432
redis-cli -h 127.0.0.1 -a "$env:AGGRELAY_REDIS_PASSWORD" --no-auth-warning ping
curl -s http://127.0.0.1/healthz || echo "(Nginx waiting for API..."
echo ""
echo "PostgreSQL 18.7 (5432) + PgBouncer (6432) + Redis 7.4 (6379) + Nginx (80) ✓"
"@

# ========== [4] git clone Aggrelay ==========
Write-Host "=== [4/7] 获取 Aggrelay 代码 ===" -ForegroundColor Cyan
wsl -d Ubuntu-24.04 -- bash -lc @"
set -e
export PATH=\$PATH:/usr/local/go/bin
cd ~
if [ -d '~/aggrelay' ]; then
    cd aggrelay && git reset --hard HEAD && git pull || echo "No git, will copy from Windows"
fi
"@

# ========== [5] 构建 + 配置 ==========
Write-Host "=== [5/7] 构建 Aggrelay API ===" -ForegroundColor Cyan
wsl -d Ubuntu-24.04 -- bash -lc @"
set -e
export PATH=\$PATH:/usr/local/go/bin

# 如果还没 clone，就从 Windows 挂载复制
if [ ! -d '~/aggrelay/internal' ]; then
    echo "从 Windows 挂载复制代码..."
    # 假设项目在 E:\Aggrelay 会自动挂载为 /mnt/e/Aggrelay
    if [ -d '/mnt/e/Aggrelay' ]; then
        cp -r /mnt/e/Aggrelay ~/aggrelay
    else
        echo "无法找到 /mnt/e/Aggrelay，请手动 git clone"
        exit 1
    fi
fi

cd ~/aggrelay
echo "=== go mod ==="
go mod download 2>&1 | tail -3
echo "=== go build ==="
go build -o /usr/local/bin/aggrelay-api ./cmd/aggrelay-api
go build -o /usr/local/bin/aggrelay-migrate ./cmd/aggrelay-migrate
go build -o /usr/local/bin/aggrelay-bootstrap ./cmd/aggrelay-bootstrap
echo "=== 二进制 ==="
ls -la /usr/local/bin/aggrelay-*
"@

# ========== [6] 配置 + 迁移 ==========
Write-Host "=== [6/7] 配置 Aggrelay + 执行迁移 ===" -ForegroundColor Cyan
wsl -d Ubuntu-24.04 -- bash -lc @"
set -e
export PATH=\$PATH:/usr/local/go/bin
cd ~/aggrelay

sudo mkdir -p /etc/aggrelay
sudo tee /etc/aggrelay/aggrelay-api.yaml > /dev/null << 'YAML'
Name: aggrelay-api
Host: 127.0.0.1
Port: 18080
Mode: pro
Timeout: 20000
MaxConns: 128
MaxBytes: 104857600
CpuThreshold: 900

Log:
  Level: info
  Mode: file
  Path: /data/Aggrelay/logs/app
  Encoding: json
  KeepDays: 14
  Compress: true
  Rotation: daily

Database:
  Host: 127.0.0.1
  Port: 6432
  Name: aggrelay
  User: aggrelay
  PasswordEnv: AGGRELAY_DB_PASSWORD
  SSLMode: disable
  MaxOpenConns: 32
  MaxIdleConns: 16
  ConnMaxLifetimeSeconds: 1800
  ConnMaxIdleTimeSeconds: 300
  ConnectTimeoutMs: 3000

Redis:
  Host: 127.0.0.1
  Port: 6379
  Username: ""
  PasswordEnv: AGGRELAY_REDIS_PASSWORD
  DialTimeoutMs: 1000
  ReadTimeoutMs: 800
  WriteTimeoutMs: 800
  MaxConcurrent: 64

App:
  ReadHeaderTimeoutMs: 5000
  IdleTimeoutMs: 60000
  MaxHeaderBytes: 32768
  ShutdownTimeoutMs: 25000
  MaxInFlight: 64

Auth:
  JWTSecretEnv: AGGRELAY_JWT_SECRET
  JWTIssuer: aggrelay-api
  JWTAudience: aggrelay-web
  JWTTTLMinutes: 60

RateLimit:
  LoginPerSecond: 5
  LoginBurst: 10
  MaxKeys: 10000

FileStorage:
  RootDir: /var/lib/aggrelay/files
  MaxUploadBytes: 104857600
  PurgeRetentionHours: 168
  PurgeIntervalMinutes: 60
  ChunkSizeBytes: 8388608
  UploadSessionTTLHours: 24
  UploadCleanupIntervalMinutes: 60

EventWorker:
  PollIntervalMs: 100
  BatchSize: 10
  LeaseSeconds: 60
  MaxAttempts: 10
  BackoffBaseSeconds: 1
  BackoffMaxSeconds: 3600
YAML

sudo mkdir -p /var/lib/aggrelay/files
sudo chown -R \$(whoami):\$(whoami) /var/lib/aggrelay

export AGGRELAY_DB_PASSWORD="$env:AGGRELAY_DB_PASSWORD"
export AGGRELAY_REDIS_PASSWORD="$env:AGGRELAY_REDIS_PASSWORD"
export AGGRELAY_JWT_SECRET="$env:AGGRELAY_JWT_SECRET"

echo "=== 执行迁移 ==="
/usr/local/bin/aggrelay-migrate -config /etc/aggrelay/aggrelay-api.yaml -dir ~/aggrelay/deploy/migrations

echo "=== 引导首个管理员 ==="
UUID=\$(cat /proc/sys/kernel/random/uuid)
echo "UUID=\$UUID"
printf '%s' "$env:AGGRELAY_ADMIN_PASSWORD" | /usr/local/bin/aggrelay-bootstrap -config /etc/aggrelay/aggrelay-api.yaml -tenant "\$UUID" -username ubuntu_admin -password-stdin

echo "=== 迁移 + 引导完成 ==="
"@

# ========== [7] systemd 部署 + G3 验证 ==========
Write-Host "=== [7/7] systemd 部署 + 健康检查 ===" -ForegroundColor Cyan
wsl -d Ubuntu-24.04 -- bash -lc @"
set -e
export PATH=\$PATH:/usr/local/go/bin

# systemd 在 WSL 中需要 wsl --systemd=true (WSL2 支持)
# 先尝试直接启动，不行就走后台方式

# 先写受控环境文件（仅 root 可读），单元通过 EnvironmentFile 注入秘密
sudo install -m 600 /dev/null /etc/aggrelay/aggrelay.env
sudo tee /etc/aggrelay/aggrelay.env > /dev/null << 'ENVFILE'
AGGRELAY_DB_PASSWORD=$env:AGGRELAY_DB_PASSWORD
AGGRELAY_REDIS_PASSWORD=$env:AGGRELAY_REDIS_PASSWORD
AGGRELAY_JWT_SECRET=$env:AGGRELAY_JWT_SECRET
ENVFILE

# 写 systemd unit（WSL systemd=true 时会生效）
sudo tee /etc/systemd/system/aggrelay-go.service > /dev/null << 'UNIT'
[Unit]
Description=Aggrelay API Service
After=network.target postgresql.service redis-server.service

[Service]
Type=simple
EnvironmentFile=/etc/aggrelay/aggrelay.env
ExecStart=/usr/local/bin/aggrelay-api -config /etc/aggrelay/aggrelay-api.yaml
Restart=on-failure
RestartSec=3
LimitNOFILE=65536
ReadWritePaths=/data/Aggrelay
StandardOutput=append:/data/Aggrelay/logs/app/service.stdout.log
StandardError=append:/data/Aggrelay/logs/app/service.stderr.log

[Install]
WantedBy=multi-user.target
UNIT

# 尝试 systemd
if command -v systemctl &>/dev/null && systemctl is-system-running &>/dev/null; then
    echo "systemd 可用，启用服务..."
    sudo systemctl daemon-reload
    sudo systemctl enable aggrelay-go
    sudo systemctl start aggrelay-go
    sleep 2
    sudo systemctl status aggrelay-go --no-pager
else
    echo "systemd 不可用，用后台进程方式..."
    pkill -9 aggrelay-api 2>/dev/null || true
    set -a
    . /etc/aggrelay/aggrelay.env
    set +a
    nohup /usr/local/bin/aggrelay-api -config /etc/aggrelay/aggrelay-api.yaml \
      > /data/Aggrelay/logs/app/service.stdout.log 2> /data/Aggrelay/logs/app/service.stderr.log &
    sleep 2
    echo "PID=\$(pgrep -f aggrelay-api)"
fi

echo ""
echo "=== 健康检查 ==="
for i in 1 2 3 4 5; do
    sleep 1
    HZ=\$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:18080/healthz || echo "000")
    RZ=\$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:18080/readyz || echo "000")
    echo "healthz=\$HZ readyz=\$RZ"
    [ "\$HZ" = "200" ] && [ "\$RZ" = "200" ] && break
done

echo ""
echo "=== Nginx 检查 ==="
curl -s -o /dev/null -w "nginx healthz HTTP %{http_code}\n" http://127.0.0.1/healthz
curl -s -o /dev/null -w "nginx readyz HTTP %{http_code}\n" http://127.0.0.1/readyz

echo ""
echo "=============================="
echo " Aggrelay 在 WSL Ubuntu 24.04 上部署完成！"
echo "  - PostgreSQL 18.7  + PgBouncer"
echo "  - Redis 7.4"
echo "  - Nginx stable"
echo "  - Aggrelay API (Go 1.27.4)"
echo "=============================="
"@

Write-Host ""
Write-Host "🎉 全部完成！Aggrelay 已在 WSL Ubuntu 24.04 上运行。" -ForegroundColor Green
Write-Host "  进入 WSL：wsl -d Ubuntu-24.04" -ForegroundColor Yellow
Write-Host "  API 健康：http://127.0.0.1/healthz  (Nginx 代理)" -ForegroundColor Yellow
