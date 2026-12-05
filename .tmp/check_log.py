# -*- coding: utf-8 -*-
"""日志机制专项检查"""
import paramiko

c = paramiko.SSHClient()
c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect('43.159.228.15', 22, 'ubuntu', '`Z84K.75QseHW{c', timeout=30)

CHECKS = [
    ("unit 文件内容", "systemctl cat aggrelay-go --no-pager | head -40"),
    ("unit 实际生效的 StandardOutput/err", "systemctl show aggrelay-go -p StandardOutput,StandardError,StandardOutputText,StandardErrorText --no-pager | cut -c1-200"),
    ("进程实际 stderr 指向", "timeout 10 sudo ls -l /proc/$(systemctl show aggrelay-go -p MainPID --value)/fd/2 2>/dev/null || echo FAIL"),
    ("进程实际 stdout 指向", "timeout 10 sudo ls -l /proc/$(systemctl show aggrelay-go -p MainPID --value)/fd/1 2>/dev/null || echo FAIL"),
    ("logx 是否配置文件输出(env)", "timeout 10 sudo grep -iE 'log|LOG_' /data/Aggrelay/aggrelay.env 2>/dev/null | grep -vi password | head -10"),
    ("配置文件日志段", "timeout 10 sudo bash -c 'cat /data/Aggrelay/config/*.yaml 2>/dev/null | grep -iA6 \"^Log\\|logx\" | head -30' || echo NOCONF"),
    ("日志目录权限", "timeout 10 sudo ls -ld /data/Aggrelay/logs && timeout 10 sudo -u aggrelay test -w /data/Aggrelay/logs && echo WRITABLE || echo NOT_WRITABLE"),
]

for name, cmd in CHECKS:
    _, so, se = c.exec_command(cmd, timeout=25)
    try:
        out = so.read().decode(errors='replace').strip()
    except Exception:
        out = '[TIMEOUT]'
    print(f'===== {name} =====')
    print(out[:1600] if out else '(empty)')
    print()

c.close()
print('=== LOG CHECK DONE ===')
