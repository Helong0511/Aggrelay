# -*- coding: utf-8 -*-
"""PHASE 1 完成后全景复查"""
import paramiko

c = paramiko.SSHClient()
c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect('43.159.228.15', 22, 'ubuntu', '`Z84K.75QseHW{c', timeout=30)

CMDS = [
    ("服务状态 (全)", "systemctl list-units --type=service --state=running --no-pager | awk '{print $4}' | sort; echo ---; systemctl is-active aggrelay-go postgresql@16-main redis-server mysql nginx ModemManager multipathd packagekit 2>&1"),
    ("冗余服务 enabled?", "systemctl is-enabled ModemManager multipathd packagekit getty@tty1 2>&1"),
    ("sysctl tune 生效", "sysctl vm.swappiness vm.overcommit_memory net.core.somaxconn net.ipv4.tcp_max_syn_backlog net.ipv4.tcp_tw_reuse 2>&1"),
    ("nginx client_max_body", "sudo nginx -T 2>/dev/null | grep client_max_body_size | head -5"),
    ("redis tune", "redis-cli -h 127.0.0.1 -p 6379 CONFIG GET maxmemory 2>&1; redis-cli -h 127.0.0.1 -p 6379 CONFIG GET maxmemory-policy 2>&1; redis-cli -h 127.0.0.1 -p 6379 CONFIG GET appendonly 2>&1; redis-cli -h 127.0.0.1 -p 6379 INFO persistence 2>&1 | head -8"),
    ("PG tune 生效", "sudo -u postgres psql -Atc \"SELECT name, pg_size_pretty(setting::bigint * unit_kb), unit FROM (SELECT name, setting, unit, 8192 as unit_kb FROM pg_settings WHERE name IN ('shared_buffers','effective_cache_size','wal_buffers') UNION ALL SELECT name, setting, unit, 1 FROM pg_settings WHERE name IN ('max_connections','work_mem')) q;\" 2>/dev/null; echo ---; sudo -u postgres psql -Atc \"SHOW maintenance_work_mem; checkpoint_completion_target; random_page_cost;\" 2>/dev/null"),
    ("apt 升级后", "apt list --upgradable 2>/dev/null | wc -l; echo packages still upgradable"),
    ("readyz smoke", "curl -sS -m 10 http://127.0.0.1:18080/readyz"),
    ("登录 smoke", "curl -sS -m 10 -o /dev/null -w 'login=%{http_code}\\n' https://yh-ad.com/login"),
    ("aggrelay 进程内存", "systemctl show aggrelay-go -p MainPID,MemoryCurrent,MemoryPeak --no-pager"),
    ("PG 进程内存", "ps -C postgres -o pid,rss,%mem,cmd --no-headers | head -8 | awk '{printf \"PID=%s MEM=%.1fMB %%MEM=%s CMD=%s\\n\", $1, $2/1024, $3, substr($0, index($0,$4))}'"),
    ("MySQL 状态 (保留不杀)", "systemctl is-active mysql 2>&1; ss -tlnp | grep -E ':3306|:33060'"),
]

for name, cmd in CMDS:
    _, so, se = c.exec_command(cmd, timeout=60)
    try: out = so.read().decode(errors='replace').strip()
    except: out = '[TIMEOUT]'
    try: err = se.read().decode(errors='replace').strip()
    except: err = ''
    print(f'\n== {name} ==')
    print('-' * 50)
    print(out[:2000] if out else '(empty)')
    if err and len(err) < 400: print('[stderr]', err[:400])

c.close()
print('\n=== POST-HARDEN AUDIT DONE ===')
