# -*- coding: utf-8 -*-
"""补修 nginx + redis；内核升级不动（需重启）"""
import paramiko

c = paramiko.SSHClient()
c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect('43.159.228.15', 22, 'ubuntu', '`Z84K.75QseHW{c', timeout=30)

def run(cmd, timeout=60):
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors='replace').strip()
    err = se.read().decode(errors='replace').strip()
    return so.channel.recv_exit_status(), out, err

STEPS = [
    ("备份 nginx conf", "sudo cp /etc/nginx/sites-available/aggrelay /etc/nginx/sites-available/aggrelay.bak-20261204"),
    ("nginx sed 200m→100m", "sudo sed -i 's/client_max_body_size\\s*200m;/client_max_body_size 100m;/g' /etc/nginx/sites-available/aggrelay && sudo grep client_max_body /etc/nginx/sites-available/aggrelay"),
    ("nginx -t 验证", "sudo nginx -t"),
    ("nginx reload", "sudo systemctl reload nginx && systemctl is-active nginx"),
    ("redis-cli CONFIG GET (不带 -a)", "redis-cli CONFIG GET maxmemory 2>&1; redis-cli CONFIG GET appendonly 2>&1; redis-cli CONFIG GET requirepass 2>&1"),
    ("redis.conf appendonly 再确认", "sudo grep -E '^(maxmemory|maxmemory-policy|appendonly|requirepass|protected-mode)' /etc/redis/redis.conf | tail -10"),
    ("redis-systemctl status", "systemctl is-active redis-server; redis-cli INFO persistence 2>&1 | head -6"),
    ("readyz + 登录 smoke", "curl -sS -m 10 http://127.0.0.1:18080/readyz; echo; curl -sS -m 10 -o /dev/null -w 'login=%{http_code}\\n' https://yh-ad.com/login"),
]

for name, cmd in STEPS:
    code, out, err = run(cmd, timeout=120)
    print(f'\n▶ {name}')
    print(f'  exit={code}')
    print(f'  {out[:800]}')
    if err and len(err) < 500: print(f'  [stderr] {err[:500]}')

c.close()
print('\n=== PATCH DONE ===')
