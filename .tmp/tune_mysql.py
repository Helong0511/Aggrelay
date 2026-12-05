# -*- coding: utf-8 -*-
"""MySQL 调优：写 /etc/mysql/conf.d/z_aggrelay.cnf + 重启 + 验证"""
import paramiko

c = paramiko.SSHClient()
c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect('43.159.228.15', 22, 'ubuntu', '`Z84K.75QseHW{c', timeout=30)

def run(cmd, timeout=120):
    _, so, se = c.exec_command(cmd, timeout=timeout)
    try: out = so.read().decode(errors='replace').strip()
    except: out = '[TIMEOUT]'
    try: err = se.read().decode(errors='replace').strip()
    except: err = ''
    return so.channel.recv_exit_status(), out, err

STEPS = [
    {"name": "PRE: MySQL 仍 up", "cmd": "systemctl is-active mysql"},
    {"name": "备份现有 mysqld.cnf", "cmd": "sudo cp /etc/mysql/mysql.conf.d/mysqld.cnf /etc/mysql/mysql.conf.d/mysqld.cnf.bak-20261204"},
    {"name": "写入 /etc/mysql/conf.d/z_aggrelay.cnf", "cmd": (
     "sudo bash -c \"cat > /etc/mysql/conf.d/z_aggrelay.cnf <<'EOF'\n"
     "# Aggrelay MySQL tune for 3.6GB RAM + 4 vCPU\n"
     "[mysqld]\n"
     "innodb_buffer_pool_size = 768M\n"
     "innodb_buffer_pool_instances = 4\n"
     "innodb_log_buffer_size = 32M\n"
     "innodb_redo_log_capacity = 256M\n"
     "innodb_flush_log_at_trx_commit = 1\n"
     "innodb_flush_method = O_DIRECT\n"
     "sync_binlog = 1\n"
     "max_connections = 100\n"
     "max_connect_errors = 10\n"
     "table_open_cache = 4000\n"
     "thread_cache_size = 16\n"
     "open_files_limit = 65535\n"
     "slow_query_log = ON\n"
     "long_query_time = 2\n"
     "log_queries_not_using_indexes = ON\n"
     "mysqlx = OFF\n"
     "character_set_server = utf8mb4\n"
     "collation_server = utf8mb4_0900_ai_ci\n"
     "EOF\n"
     "sudo cat /etc/mysql/conf.d/z_aggrelay.cnf\""
    ), "expect": 0},
    {"name": "mysqld --validate-config 检查", "cmd": "sudo mysqld --defaults-file=/etc/mysql/my.cnf --validate-config 2>&1 | head -10"},
    {"name": "重启 mysql", "cmd": "sudo systemctl restart mysql && sleep 5 && systemctl is-active mysql", "expect": 0},
    {"name": "参数生效", "cmd": "sudo mysql -N -B -e \"SHOW VARIABLES WHERE Variable_name IN ('innodb_buffer_pool_size','innodb_redo_log_capacity','innodb_flush_method','max_connections','thread_cache_size','mysqlx','slow_query_log','open_files_limit');\""},
    {"name": "redo LSN 警告计数", "cmd": "sudo grep -c 'unable to reserve space' /var/log/mysql/error.log 2>/dev/null; echo occurrences"},
    {"name": "readyz + login smoke", "cmd": "curl -sS -m 10 http://127.0.0.1:18080/readyz; echo ---; curl -sS -m 10 -o /dev/null -w 'login=%{http_code}\\n' https://yh-ad.com/login"},
    {"name": "端口检查", "cmd": "ss -tlnp | grep 3306; echo ---; ss -tlnp | grep 33060 || echo X_Plugin_disabled"},
]

all_ok = True
for item in STEPS:
    name = item['name']
    cmd = item['cmd']
    expect = item.get('expect')
    print(f'\n▶ {name}')
    print(f'  {cmd[:80]}')
    code, out, err = run(cmd, timeout=300)
    print(f'  exit={code}')
    print(f'  {out[:1000]}')
    if err and len(err) < 600: print(f'  [stderr] {err[:600]}')
    if expect is not None and code != expect:
        print(f'  ✗ FAILED 期望 exit={expect}')
        all_ok = False
        print('\n!! STOP !!'); break
    print('  ✓')

c.close()
print(f'\n{"ALL DONE" if all_ok else "PARTIAL FAIL"}')
