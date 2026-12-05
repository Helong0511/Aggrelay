# -*- coding: utf-8 -*-
"""服务器全景巡检：硬件/软件/系统/服务/配置"""
import paramiko

c = paramiko.SSHClient()
c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect('43.159.228.15', 22, 'ubuntu', '`Z84K.75QseHW{c', timeout=30)

CHECKS = [
    ("== 系统版本/内核 ==", "echo '--- /etc/os-release ---'; cat /etc/os-release | sed -E 's/(PRETTY_NAME|VERSION|ID|VERSION_ID|LTS)=/\n  \\1=/' | head -20; echo '--- kernel ---'; uname -a; echo '--- hostname ---'; hostnamectl 2>/dev/null | sed 's/^/  /'"),
    ("== CPU/硬件 ==", "echo '--- lscpu ---'; lscpu; echo '--- virt (cloud-init) ---'; dmidecode -s system-manufacturer 2>/dev/null; dmidecode -s system-product-name 2>/dev/null; echo '--- public IP ---'; hostname -I 2>/dev/null; curl -sS --max-time 4 icanhazip.com || echo ''"),
    ("== 内存详情 ==", "echo '--- free -h ---'; free -h; echo '--- swaps ---'; swapon --show; echo '--- vm overcommit ---'; cat /proc/sys/vm/overcommit_memory /proc/sys/vm/swappiness; echo '--- hugepages ---'; cat /proc/meminfo | grep -i huge"),
    ("== 磁盘详情 ==", "echo '--- df -hT ---'; df -hT; echo '--- disk sizes ---'; lsblk -o NAME,SIZE,TYPE,FSTYPE,MOUNTPOINT,UUID; echo '--- inode ---'; df -i / /data; echo '--- ext4 opts ---'; sudo tune2fs -l /dev/vda2 2>/dev/null | grep -E 'Block count|Block size|Reserved|Filesystem OS' | head -8"),
    ("== 已安装软件 (dpkg/apt) ==", "echo '--- nginx ---'; nginx -v 2>&1; nginx -V 2>&1 | grep -o 'nginx/[0-9.]*\\|openssl/[0-9a-z.]*' | head -2; echo '--- go ---'; /usr/local/go/bin/go version; echo '--- postgres ---'; psql --version 2>/dev/null; postgres --version 2>/dev/null; pg_config --version 2>/dev/null; echo '--- redis ---'; redis-server --version 2>/dev/null; echo '--- node/npm ---'; node --version 2>/dev/null; npm --version 2>/dev/null; echo '--- systemd ---'; systemd --version 2>/dev/null | head -1; echo '--- openssl ---'; openssl version; echo '--- curl ---'; curl --version | head -1; echo '--- python3 ---'; python3 --version 2>/dev/null; echo '--- git ---'; git --version 2>/dev/null"),
    ("== apt 包统计 ==", "echo '--- 包总数 ---'; dpkg -l | tail -n +6 | wc -l; echo '--- 可升级 ---'; apt list --upgradable 2>/dev/null | wc -l; echo '--- 关键包清单 ---'; dpkg -l | grep -E 'ii\\s+(nginx|postgresql|redis|redis-server|python3|git|build-essential|gcc|make|jq|certbot|ufw)\\s' | awk '{print $2, $3}' | sort"),
    ("== 运行中服务 ==", "systemctl list-units --type=service --state=running --no-pager | head -25"),
    ("== 关键服务配置 ==", "echo '--- systemd unit aggrelay-go ---'; systemctl cat aggrelay-go --no-pager; echo '--- nginx conf files ---'; sudo ls -la /etc/nginx/ /etc/nginx/conf.d/ /etc/nginx/sites-enabled/ 2>/dev/null | head -20; echo '--- nginx -T grep关键 ---'; sudo nginx -T 2>/dev/null | grep -E 'listen|server_name|client_max_body|ssl_protocols|upload|proxy_read_timeout|server_tokens' | head -25"),
    ("== PostgreSQL 配置 ==", "echo '--- 版本 ---'; pg_lsclusters; echo '--- shared_buffers/work_mem ---'; sudo -u postgres psql -Atc \"SHOW shared_buffers; SHOW work_mem; SHOW max_connections; SHOW effective_cache_size; SHOW maintenance_work_mem; SHOW wal_buffers; SHOW checkpoint_completion_target;\" 2>/dev/null; echo '--- 数据目录大小 ---'; sudo du -sh /var/lib/postgresql 2>/dev/null; echo '--- 表数/库大小 ---'; sudo -u postgres psql -Atc \"SELECT datname, pg_size_pretty(pg_database_size(datname)) FROM pg_database WHERE datistemplate=false;\" 2>/dev/null"),
    ("== Redis 配置 ==", "echo '--- redis version ---'; redis-cli INFO server 2>/dev/null | grep -E 'redis_version|os|arch_bits|process_id'; echo '--- redis mem ---'; redis-cli INFO memory 2>/dev/null | grep -E 'used_memory_human|maxmemory_human|maxmemory_policy'; echo '--- redis db size ---'; redis-cli INFO keyspace 2>/dev/null | grep db; echo '--- redis.conf 关键 ---'; sudo grep -E '^maxmemory|^tcp-keepalive|^timeout|^save |^appendonly|^databases' /etc/redis/redis.conf 2>/dev/null || grep -E '^maxmemory|^tcp-keepalive|^timeout|^save |^appendonly|^databases' /etc/redis/redis.conf 2>/dev/null | head"),
    ("== 内核/OS 调优 ==", "echo '--- sysctl 关键 ---'; sysctl net.core.somaxconn net.ipv4.tcp_max_syn_backlog net.ipv4.tcp_syncookies net.ipv4.tcp_tw_reuse net.ipv4.ip_local_port_range net.ipv4.tcp_fin_timeout vm.swappiness vm.overcommit_memory 2>/dev/null; echo '--- ulimit soft ---'; ulimit -a; echo '--- fs.inotify ---'; sysctl fs.inotify.max_user_watches fs.inotify.max_user_instances 2>/dev/null; echo '--- systemd limits.conf ---'; cat /etc/systemd/system.conf 2>/dev/null | grep -i limit; cat /etc/security/limits.conf 2>/dev/null | grep -vE '^#|^$' | head -10"),
    ("== 安全与防火墙 ==", "echo '--- ufw ---'; sudo ufw status verbose 2>/dev/null; echo '--- iptables (first 8) ---'; sudo iptables -L -n 2>/dev/null | head -10; echo '--- failed login ---'; sudo tail -5 /var/log/auth.log 2>/dev/null; echo '--- sshd ---'; sudo grep -E '^PermitRoot|^Password|^Pubkey' /etc/ssh/sshd_config 2>/dev/null; echo '--- certbot ---'; sudo certbot certificates 2>/dev/null | head -12 || echo NO_CERTBOT"),
    ("== Docker/K8s (有无) ==", "which docker docker-compose kubectl k3s containerd 2>/dev/null; docker --version 2>/dev/null; echo '--- lxc/lxd ---'; which lxc lxd 2>/dev/null"),
    ("== 定时任务 ==", "echo '--- cron.d ---'; sudo ls /etc/cron.d/ 2>/dev/null; sudo for f in /etc/cron.d/*; do echo \"## $f\"; sudo cat $f; done 2>/dev/null; echo '--- systemd timers ---'; systemctl list-timers --all --no-pager 2>/dev/null | head -20"),
    ("== 网络 ==", "echo '--- IP 信息 ---'; ip -4 addr show scope global 2>/dev/null; echo '--- 路由 ---'; ip route 2>/dev/null | head -3; echo '--- DNS ---'; cat /etc/resolv.conf; echo '--- 监听端口 ---'; ss -tlnp 2>/dev/null | head -15"),
]

for name, cmd in CHECKS:
    _, so, se = c.exec_command(cmd, timeout=60)
    try:
        out = so.read().decode(errors='replace').strip()
    except Exception:
        out = '[TIMEOUT]'
    try:
        err = se.read().decode(errors='replace').strip()
    except Exception:
        err = ''
    print(f'\n{name}')
    print('-' * 60)
    if out:
        print(out[:4000])
    if err and len(err) < 500:
        print('[stderr]', err[:500])

c.close()
print('\n\n=== FULL AUDIT DONE ===')
