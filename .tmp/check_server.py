# -*- coding: utf-8 -*-
"""服务器运行情况检查：服务状态、应用日志、journal、nginx 日志、资源"""
import paramiko

c = paramiko.SSHClient()
c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect('43.159.228.15', 22, 'ubuntu', '`Z84K.75QseHW{c', timeout=30)

CHECKS = [
    ("服务状态", "systemctl is-active aggrelay-go && systemctl show aggrelay-go -p ActiveEnterTimestamp,MainPID,MemoryCurrent | tr '\\n' ' '"),
    ("进程监听", "ss -ltnp 2>/dev/null | grep -E '18080|:443|:80' | head -5"),
    ("readyz", "curl -sS -m 5 http://127.0.0.1:18080/readyz | head -c 600"),
    ("journal 近期错误", "journalctl -u aggrelay-go --since '24 hours ago' --no-pager -p err 2>/dev/null | tail -15 || echo NO_ERR"),
    ("journal 最近10条", "journalctl -u aggrelay-go -n 10 --no-pager | tail -10"),
    ("应用日志目录", "sudo ls -la /data/Aggrelay/logs 2>/dev/null | tail -10 || echo NO_LOGS_DIR"),
    ("应用日志最新内容", "sudo bash -c 'ls -t /data/Aggrelay/logs/*.log* 2>/dev/null | head -3'"),
    ("应用日志ERROR", "sudo bash -c 'grep -h \"ERROR\\|ERRO\\|level=error\" $(ls -t /data/Aggrelay/logs/*.log* 2>/dev/null | head -2) 2>/dev/null | tail -15' || true"),
    ("nginx error.log", "sudo tail -8 /var/log/nginx/error.log 2>/dev/null || echo EMPTY"),
    ("磁盘", "df -h / /data 2>/dev/null | tail -3"),
    ("内存", "free -m | head -2"),
    ("前端版本", "curl -sS https://yh-ad.com/ | grep -o 'index-[A-Za-z0-9_-]*\\.js' | head -1"),
]

for name, cmd in CHECKS:
    _, so, se = c.exec_command(cmd, timeout=30)
    out = so.read().decode(errors='replace').strip()
    err = se.read().decode(errors='replace').strip()
    print(f'===== {name} =====')
    if out:
        print(out[:1500])
    if err and 'NO_' not in err and len(err) < 200:
        print('[stderr]', err[:200])
    print()

c.close()
print('=== SERVER CHECK DONE ===')
