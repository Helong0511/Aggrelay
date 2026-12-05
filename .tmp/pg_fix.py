# -*- coding: utf-8 -*-
"""PG 诊断 + 尝试修复"""
import paramiko

c = paramiko.SSHClient()
c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect('43.159.228.15', 22, 'ubuntu', '`Z84K.75QseHW{c', timeout=30)

CMDS = [
    ("systemctl status PG", "sudo systemctl status postgresql@16-main.service --no-pager -l | head -30"),
    ("PG journal", "sudo journalctl -u postgresql@16-main.service -n 30 --no-pager -x 2>&1 | tail -40"),
    ("pg log 文件 tail", "sudo tail -30 /var/log/postgresql/postgresql-16-main.log 2>/dev/null"),
    ("postgresql.conf tail", "sudo tail -15 /etc/postgresql/16/main/postgresql.conf"),
    ("恢复备份", "sudo diff /etc/postgresql/16/main/postgresql.conf.bak-20261204 /etc/postgresql/16/main/postgresql.conf | tail -30"),
    ("尝试 PG 启动", "sudo systemctl start postgresql@16-main.service 2>&1; sleep 4; systemctl is-active postgresql@16-main.service; curl -sS http://127.0.0.1:18080/readyz"),
]

for name, cmd in CMDS:
    _, so, se = c.exec_command(cmd, timeout=60)
    try: out = so.read().decode(errors='replace').strip()
    except: out = '[TIMEOUT]'
    try: err = se.read().decode(errors='replace').strip()
    except: err = ''
    print(f'\n{name}\n' + '-'*50)
    print(out[:2500])
    if err and len(err) < 600: print('[stderr]', err[:600])

c.close()
