# -*- coding: utf-8 -*-
"""补查 nginx conf 路径 + redis 密码 + apt 剩余"""
import paramiko

c = paramiko.SSHClient()
c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect('43.159.228.15', 22, 'ubuntu', '`Z84K.75QseHW{c', timeout=30)

CMDS = [
    ("nginx conf 搜索", "sudo grep -R 'client_max_body_size' /etc/nginx/ 2>/dev/null"),
    ("nginx sites-enabled", "sudo ls -l /etc/nginx/sites-enabled/; echo ---; sudo cat /etc/nginx/sites-enabled/*.conf 2>/dev/null | grep -n -B1 -A1 'client_max_body' | head -30"),
    ("redis 密码配置", "sudo grep -E '^requirepass|^masterauth' /etc/redis/redis.conf | head -5; echo ---; sudo grep -i redis /data/Aggrelay/aggrelay.env 2>/dev/null; echo ---; curl -sS -m 5 http://127.0.0.1:18080/readyz -i | head -1"),
    ("apt 剩余 7 个包", "apt list --upgradable 2>/dev/null | head -10"),
]

for name, cmd in CMDS:
    _, so, se = c.exec_command(cmd, timeout=30)
    try: out = so.read().decode(errors='replace').strip()
    except: out = '[TIMEOUT]'
    print(f'\n== {name} =='); print(out[:2000])
    if se.channel.recv_exit_status() != 0:
        try: print('[err]', se.read().decode(errors='replace').strip()[:300])
        except: pass

c.close()
