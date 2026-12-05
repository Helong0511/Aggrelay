# -*- coding: utf-8 -*-
"""检查 /var/log/aggrelay 日志内容与 logrotate"""
import paramiko

c = paramiko.SSHClient()
c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect('43.159.228.15', 22, 'ubuntu', '`Z84K.75QseHW{c', timeout=30)

CHECKS = [
    ("日志文件清单", "timeout 10 sudo ls -lh /var/log/aggrelay/ | head -10"),
    ("主日志最新15条", "timeout 10 sudo tail -15 /var/log/aggrelay/aggrelay.log | cut -c1-200"),
    ("错误日志最新15条", "timeout 10 sudo tail -15 /var/log/aggrelay/aggrelay.err.log | cut -c1-200"),
    ("主日志ERROR统计(近2000行)", "timeout 10 sudo tail -2000 /var/log/aggrelay/aggrelay.log | grep -c ERROR || echo 0"),
    ("错误日志ERROR样例", "timeout 10 sudo grep ERROR /var/log/aggrelay/aggrelay.log 2>/dev/null | tail -8 | cut -c1-220 || echo NONE"),
    ("logrotate配置", "timeout 10 sudo ls /etc/logrotate.d/ | head -20; echo ---; timeout 10 sudo cat /etc/logrotate.d/aggrelay 2>/dev/null || echo NO_AGGRELAY_ROTATE"),
    ("审计/安全事件表验证提示", "echo skip"),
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
print('=== LOGCONTENT CHECK DONE ===')
