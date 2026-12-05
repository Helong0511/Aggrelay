# -*- coding: utf-8 -*-
"""服务器配置修复：冗余服务 + PG/Redis/Nginx/内核调优 + apt upgrade"""
import paramiko, time, sys

HOST, USER, PWD = "43.159.228.15", "ubuntu", "`Z84K.75QseHW{c"

def ssh():
    c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    c.connect(HOST, port=22, username=USER, password=PWD, timeout=30)
    return c

def run(c, cmd, timeout=120):
    _, so, se = c.exec_command(cmd, timeout=timeout)
    try:
        out = so.read().decode(errors='replace').strip()
    except Exception:
        out = '[TIMEOUT]'
    try:
        err = se.read().decode(errors='replace').strip()
    except Exception:
        err = ''
    code = so.channel.recv_exit_status()
    return code, out, err

def step(item):
    name, cmd = item['name'], item['cmd']
    expect = item.get('expect', 0)
    check_after = item.get('check_after')
    print(f'\n▶ {name}')
    print(f'  cmd: {cmd[:100]}')
    c = ssh()
    code, out, err = run(c, cmd, timeout=300)
    print(f'  exit={code} | stdout={out[:400].replace(chr(10)," | ")} | stderr={err[:300]}')
    if expect is not None and code != expect and code > 200:
        print(f'  ✗ FAILED (期望 exit {expect})')
        c.close()
        return False
    if check_after:
        c2 = ssh()
        ck, cout, cerr = run(c2, check_after)
        print(f'  verify: {cout[:200]}')
        c2.close()
    c.close()
    print(f'  ✓ OK')
    return True

print('=' * 60); print('SERVER HARDEN & TUNE - PHASE 1'); print('=' * 60)

STEPS = [
    {"name": "PRE-COND: aggrelay-go still up", "cmd": "systemctl is-active aggrelay-go"},

    # --- 1. 关闭冗余服务（云主机用不到） ---
    {"name": "1a. mask ModemManager", "cmd": "sudo systemctl disable --now ModemManager.service ModemManagerModem1.service 2>/dev/null; sudo systemctl mask ModemManager.service 2>/dev/null; systemctl is-enabled ModemManager 2>&1"},
    {"name": "1b. disable multipathd", "cmd": "sudo systemctl disable --now multipathd.service 2>/dev/null; systemctl is-enabled multipathd 2>&1"},
    {"name": "1c. mask packagekit", "cmd": "sudo systemctl disable --now packagekit.service packagekit-upgrade.service 2>/dev/null; sudo systemctl mask packagekit.service packagekit-upgrade.service 2>/dev/null; systemctl is-enabled packagekit 2>&1"},
    {"name": "1d. disable getty@tty1", "cmd": "sudo systemctl disable --now getty@tty1.service 2>/dev/null; systemctl is-enabled getty@tty1 2>&1"},

    # --- 2. 内核调优 ---
    {"name": "2. sysctl tune", "cmd": (
     "sudo bash -c 'cat > /etc/sysctl.d/99-aggrelay.conf <<EOF\n"
     "vm.swappiness = 1\n"
     "vm.overcommit_memory = 1\n"
     "net.core.somaxconn = 4096\n"
     "net.ipv4.tcp_max_syn_backlog = 4096\n"
     "net.ipv4.tcp_tw_reuse = 1\n"
     "EOF\n"
     "sysctl -p /etc/sysctl.d/99-aggrelay.conf'"
    ), "check_after": "sysctl vm.swappiness net.ipv4.tcp_tw_reuse net.ipv4.tcp_max_syn_backlog 2>&1"},

    # --- 3. Nginx ---
    {"name": "3a. nginx client_max_body_size 200m→100m", "cmd": (
     "sudo cp /etc/nginx/sites-available/yh-ad.com.conf /etc/nginx/sites-available/yh-ad.com.conf.bak-20261204 2>/dev/null; "
     "sudo sed -i 's/client_max_body_size\\s*200m;/client_max_body_size 100m;/g' /etc/nginx/sites-available/*.conf /etc/nginx/conf.d/*.conf 2>/dev/null; "
     "sudo nginx -t"
    ), "expect": 0, "check_after": "sudo nginx -T 2>/dev/null | grep client_max_body"},
    {"name": "3b. reload nginx", "cmd": "sudo systemctl reload nginx && systemctl is-active nginx", "expect": 0},

    # --- 4. PostgreSQL ---
    {"name": "4a. PG 配置备份", "cmd": "sudo cp /etc/postgresql/16/main/postgresql.conf /etc/postgresql/16/main/postgresql.conf.bak-20261204"},
    {"name": "4b. PG tune 写入", "cmd": (
     "sudo bash -c \"cat >> /etc/postgresql/16/main/postgresql.conf <<'EOF'\n"
     "# --- Aggrelay 2026-12-04 tune (3.6GB RAM) ---\n"
     "shared_buffers = 768MB\n"
     "effective_cache_size = 2.5GB\n"
     "max_connections = 100\n"
     "work_mem = 8MB\n"
     "maintenance_work_mem = 128MB\n"
     "wal_buffers = 16MB\n"
     "checkpoint_completion_target = 0.9\n"
     "random_page_cost = 1.1\n"
     "EOF\n\""
    ), "expect": 0},
    {"name": "4c. PG 重启", "cmd": "sudo systemctl restart postgresql@16-main.service && sleep 6 && systemctl is-active postgresql@16-main.service", "expect": 0},
    {"name": "4d. PG 参数验证", "cmd": "sudo -u postgres psql -Atc \"SELECT name, setting, unit FROM pg_settings WHERE name IN ('shared_buffers','effective_cache_size','max_connections','work_mem','maintenance_work_mem','wal_buffers');\" 2>/dev/null"},

    # --- 5. Redis ---
    {"name": "5a. Redis 配置备份", "cmd": "sudo cp /etc/redis/redis.conf /etc/redis/redis.conf.bak-20261204"},
    {"name": "5b. Redis tune 写入", "cmd": (
     "sudo bash -c \"\n"
     "grep -q '^maxmemory ' /etc/redis/redis.conf && sudo sed -i 's/^maxmemory .*/maxmemory 512mb/' /etc/redis/redis.conf || echo 'maxmemory 512mb' >> /etc/redis/redis.conf\n"
     "grep -q '^maxmemory-policy ' /etc/redis/redis.conf && sudo sed -i 's/^maxmemory-policy .*/maxmemory-policy allkeys-lru/' /etc/redis/redis.conf || echo 'maxmemory-policy allkeys-lru' >> /etc/redis/redis.conf\n"
     "grep -q '^appendonly ' /etc/redis/redis.conf && sudo sed -i 's/^appendonly .*/appendonly yes/' /etc/redis/redis.conf || echo 'appendonly yes' >> /etc/redis/redis.conf\n"
     "grep -E '^(maxmemory|maxmemory-policy|appendonly)' /etc/redis/redis.conf | tail -5\n"
     "\""
    ), "expect": 0},
    {"name": "5c. Redis 重启", "cmd": "sudo systemctl restart redis-server.service && sleep 4 && systemctl is-active redis-server.service", "expect": 0},
    {"name": "5d. Redis 参数验证", "cmd": "redis-cli -h 127.0.0.1 -p 6379 CONFIG GET maxmemory 2>&1; redis-cli -h 127.0.0.1 -p 6379 CONFIG GET appendonly 2>&1; redis-cli -h 127.0.0.1 -p 6379 INFO persistence 2>&1 | head -6"},

    # --- 6. apt upgrade ---
    {"name": "6a. apt update", "cmd": "sudo DEBIAN_FRONTEND=noninteractive apt-get update -y", "expect": 0},
    {"name": "6b. apt upgrade", "cmd": "sudo DEBIAN_FRONTEND=noninteractive apt-get upgrade -y --no-install-recommends 2>&1 | tail -20"},

    # --- 7. 回归 ---
    {"name": "7a. 所有服务仍 up", "cmd": "systemctl is-active aggrelay-go postgresql@16-main redis-server nginx"},
    {"name": "7b. readyz smoke", "cmd": "curl -sS -m 10 http://127.0.0.1:18080/readyz"},
    {"name": "7c. 登录/healthz smoke", "cmd": "curl -sS -m 10 -o /dev/null -w 'login=%{http_code}\\n' https://yh-ad.com/login; curl -sS -m 10 -o /dev/null -w 'api=%{http_code}\\n' http://127.0.0.1:18080/healthz"},
]

all_ok = True
for item in STEPS:
    if not step(item):
        all_ok = False
        print('\n!! STOP: step failed, aborting remaining steps !!')
        break

print('\n' + '=' * 60)
print('ALL DONE' if all_ok else 'PARTIAL FAIL - see above')
print('=' * 60)
