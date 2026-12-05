# -*- coding: utf-8 -*-
"""部署后日志复查"""
import paramiko

c = paramiko.SSHClient()
c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect('43.159.228.15', 22, 'ubuntu', '`Z84K.75QseHW{c', timeout=30)

CHECKS = [
    ("部署后请求日志样例", "timeout 10 sudo tail -6 /var/log/aggrelay/aggrelay.log | cut -c1-180"),
    ("ERROR 统计(全量)", "timeout 10 sudo grep -c '\"level\":\"error\"\\|ERROR' /var/log/aggrelay/aggrelay.log || echo 0"),
    ("错误日志大小", "timeout 10 sudo ls -lh /var/log/aggrelay/ | tail -3"),
    ("服务状态", "systemctl is-active aggrelay-go"),
    ("logrotate 生效配置", "sudo cat /etc/logrotate.d/aggrelay | head -4"),
]

for name, cmd in CHECKS:
    _, so, se = c.exec_command(cmd, timeout=25)
    try:
        out = so.read().decode(errors='replace').strip()
    except Exception:
        out = '[TIMEOUT]'
    print(f'===== {name} =====')
    print(out[:900] if out else '(empty)')
    print()

c.close()
print('=== POST-DEPLOY CHECK DONE ===')
