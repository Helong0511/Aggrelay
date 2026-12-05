# -*- coding: utf-8 -*-
"""服务器检查续：nginx 日志、资源、日志机制（带超时保护）"""
import paramiko

c = paramiko.SSHClient()
c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect('43.159.228.15', 22, 'ubuntu', '`Z84K.75QseHW{c', timeout=30)

CHECKS = [
    ("nginx error.log", "timeout 10 sudo tail -8 /var/log/nginx/error.log 2>/dev/null || echo EMPTY"),
    ("nginx access 最近", "timeout 10 sudo tail -3 /var/log/nginx/access.log 2>/dev/null | cut -c1-120"),
    ("磁盘", "df -h / /data 2>/dev/null | tail -3"),
    ("内存", "free -m | head -2"),
    ("应用日志文件搜索", "timeout 10 sudo find /data/Aggrelay -name '*.log*' 2>/dev/null | head -5; echo ---"),
    ("应用日志输出配置(systemd)", "systemctl show aggrelay-go -p StandardOutput,StandardError,WorkingDirectory"),
    ("应用自身日志样例(journal)", "timeout 10 journalctl -u aggrelay-go -n 200 --no-pager | grep -vE 'systemd\\[1\\]|Stopping|Stopped|Started|Deactivated|Consumed' | tail -12"),
    ("前端版本", "timeout 10 curl -sS https://yh-ad.com/ 2>/dev/null | grep -o 'index-[A-Za-z0-9_-]*\\.js' | head -1"),
]

for name, cmd in CHECKS:
    _, so, se = c.exec_command(cmd, timeout=20)
    try:
        out = so.read().decode(errors='replace').strip()
    except Exception:
        out = '[TIMEOUT/SKIP]'
    print(f'===== {name} =====')
    print(out[:1200] if out else '(empty)')
    print()

c.close()
print('=== SERVER CHECK2 DONE ===')
