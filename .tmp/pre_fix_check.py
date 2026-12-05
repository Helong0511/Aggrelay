# -*- coding: utf-8 -*-
"""修复前二次确认：系统服务/Postgres/Redis/ufw 状态"""
import paramiko

c = paramiko.SSHClient()
c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect('43.159.228.15', 22, 'ubuntu', '`Z84K.75QseHW{c', timeout=30)

CHECKS = [
    ("ufw 状态", "sudo ufw status verbose 2>&1 | head -8"),
    ("MySQL 服务", "systemctl status mysql --no-pager | head -10; echo ---; ss -tlnp | grep -E ':3306|:33060'"),
    ("snap/lxd", "systemctl is-enabled snapd snapd.socket lxd 2>&1; snap list 2>&1 | head -10"),
    ("ModemManager/multipathd", "systemctl is-enabled ModemManager multipathd 2>&1"),
    ("packagekit/getty", "systemctl is-enabled packagekit getty@tty1.service 2>&1"),
    ("Postgres shared_buffers 生效", "sudo -u postgres psql -Atc \"SHOW shared_buffers_bytes; SHOW work_mem_bytes; SHOW max_connections;\" 2>/dev/null"),
    ("Redis 内存/持久化", "redis-cli -h 127.0.0.1 -p 6379 INFO memory persistence server 2>/dev/null | grep -E 'redis_version|used_memory_human|maxmemory_human|maxmemory_policy|rdb|aof|append|loading|os' | head -15"),
    ("SSH 当前根登录/密码", "sudo sshd -T 2>/dev/null | grep -E 'permitrootlogin|passwordauthentication|pubkeyauthentication' | head -5"),
    ("已有 sudoers 用户", "sudo awk -F: '$3==0 || $4==0' /etc/passwd | cut -d: -f1,3; echo ---; groups ubuntu; id"),
    ("aggrelay.env 备份与否", "sudo ls -la /etc/aggrelay/; echo ---; sudo ls -la /data/Aggrelay/bin/aggrelay-api; sudo md5sum /data/Aggrelay/bin/aggrelay-api"),
]

for name, cmd in CHECKS:
    _, so, se = c.exec_command(cmd, timeout=25)
    try:
        out = so.read().decode(errors='replace').strip()
    except Exception:
        out = '[TIMEOUT]'
    try:
        err = se.read().decode(errors='replace').strip()
    except Exception:
        err = ''
    print(f'\n{name}')
    print('-' * 50)
    if out:
        print(out[:2000])
    if err and len(err) < 400:
        print('[stderr]', err[:400])

c.close()
print('\n=== PRE-FIX CHECK DONE ===')
