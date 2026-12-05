# -*- coding: utf-8 -*-
"""PG 修复：恢复备份 → 正确 tune → 重启"""
import paramiko

c = paramiko.SSHClient()
c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect('43.159.228.15', 22, 'ubuntu', '`Z84K.75QseHW{c', timeout=30)

CMDS = [
    ("恢复备份", "sudo cp /etc/postgresql/16/main/postgresql.conf.bak-20261204 /etc/postgresql/16/main/postgresql.conf && echo RESTORED"),
    ("验证备份可解析", "sudo -u postgres /usr/lib/postgresql/16/bin/pg_ctl -D /var/lib/postgresql/16-main configtest 2>&1 | head -5"),
    ("追加正确 tune （整数单位）",
     "sudo bash -c \"cat >> /etc/postgresql/16/main/postgresql.conf <<'EOF'\n\n# --- Aggrelay 2026-12-04 tune (3.6GB RAM) ---\nshared_buffers = 768MB\neffective_cache_size = 2400MB\nmax_connections = 100\nwork_mem = 8MB\nmaintenance_work_mem = 128MB\nwal_buffers = 16MB\ncheckpoint_completion_target = 0.9\nrandom_page_cost = 1.1\nEOF\n\""),
    ("验证新配置可解析", "sudo -u postgres /usr/lib/postgresql/16/bin/pg_ctl -D /var/lib/postgresql/16-main configtest 2>&1"),
    ("启动 PG", "sudo systemctl start postgresql@16-main.service && sleep 6 && systemctl is-active postgresql@16-main.service"),
    ("readyz 验证", "curl -sS -m 10 http://127.0.0.1:18080/readyz"),
    ("登录验证", "curl -sS -m 10 -o /dev/null -w 'login=%{http_code}\\n' https://yh-ad.com/login"),
    ("PG 参数生效", "sudo -u postgres psql -Atc \"SELECT name, setting, unit FROM pg_settings WHERE name IN ('shared_buffers','effective_cache_size','max_connections','work_mem','wal_buffers');\" 2>/dev/null"),
]

for name, cmd in CMDS:
    _, so, se = c.exec_command(cmd, timeout=60)
    try: out = so.read().decode(errors='replace').strip()
    except: out = '[TIMEOUT]'
    try: err = se.read().decode(errors='replace').strip()
    except: err = ''
    print(f'\n▶ {name}')
    print(f'  exit={so.channel.recv_exit_status()}')
    print(f'  {out[:800]}')
    if err and len(err) < 500: print(f'  [stderr] {err[:500]}')

c.close()
