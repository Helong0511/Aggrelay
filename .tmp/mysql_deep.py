# -*- coding: utf-8 -*-
"""MySQL 完整参数与配置文件直读"""
import paramiko

c = paramiko.SSHClient()
c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect('43.159.228.15', 22, 'ubuntu', '`Z84K.75QseHW{c', timeout=30)

def run(cmd):
    _, so, se = c.exec_command(cmd, timeout=60)
    try: out = so.read().decode(errors='replace').strip()
    except: out = '[TIMEOUT]'
    try: err = se.read().decode(errors='replace').strip()
    except: err = ''
    return so.channel.recv_exit_status(), out, err

# 1. 所有配置文件
for path in ['/etc/mysql/my.cnf', '/etc/mysql/mysql.conf.d/mysqld.cnf', '/etc/mysql/mysql.conf.d/mysqld-auto.cnf',
             '/etc/mysql/conf.d/utf8mb4.cnf', '/etc/mysql/conf.d/z_aggrelay.cnf']:
    code, out, err = run(f"sudo cat {path} 2>/dev/null || echo NOT_EXISTS")
    print(f"\n===== {path} =====")
    print(out[:2000])

# 2. 核心参数 SHOW VARIABLES（逐个查避免多语句兼容问题）
keys = ['innodb_buffer_pool_size', 'innodb_buffer_pool_instances', 'innodb_redo_log_capacity',
        'innodb_log_file_size', 'innodb_log_buffer_size', 'innodb_flush_log_at_trx_commit',
        'innodb_flush_method', 'innodb_file_per_table', 'innodb_read_io_threads',
        'innodb_write_io_threads', 'innodb_io_capacity', 'innodb_io_capacity_max',
        'innodb_open_files', 'innodb_purge_threads', 'max_connections', 'max_connect_errors',
        'wait_timeout', 'interactive_timeout', 'max_allowed_packet', 'back_log',
        'thread_cache_size', 'table_open_cache', 'open_files_limit', 'slow_query_log',
        'long_query_time', 'slow_query_log_file', 'bind_address', 'port',
        'character_set_server', 'collation_server', 'tmp_table_size', 'max_heap_table_size',
        'sort_buffer_size', 'join_buffer_size', 'read_buffer_size', 'read_rnd_buffer_size',
        'query_cache_type', 'transaction_isolation', 'sync_binlog',
        'log_bin', 'log_error', 'pid_file']
print("\n===== SELECTED VARIABLES =====")
for k in keys:
    code, out, err = run(f"mysql -N -B -e \"SHOW VARIABLES LIKE '{k}';\"")
    if out: print(f"  {out}")

# 3. 关键运行状态
print("\n===== KEY STATUS =====")
status_keys = ['Innodb_buffer_pool_reads','Innodb_buffer_pool_read_requests',
               'Innodb_buffer_pool_pages_total','Innodb_buffer_pool_pages_free',
               'Innodb_buffer_pool_pages_dirty','Connections','Threads_connected',
               'Threads_running','Max_used_connections','Created_tmp_disk_tables',
               'Created_tmp_tables','Slow_queries','Queries','Uptime']
for k in status_keys:
    code, out, err = run(f"mysql -N -B -e \"SHOW GLOBAL STATUS LIKE '{k}';\"")
    if out: print(f"  {out}")

# 4. redo log 最近警告
print("\n===== redo log 警告 =====")
code, out, err = run("sudo grep -c 'unable to reserve space in redo log' /var/log/mysql/error.log 2>/dev/null; echo occurrences; sudo grep 'unable to reserve space' /var/log/mysql/error.log 2>/dev/null | tail -3; echo ---; sudo grep 'redo_log_capacity' /var/log/mysql/error.log 2>/dev/null | head -2")
print(out[:1000])

# 5. 库表 & 数据量
print("\n===== DB INFO =====")
code, out, err = run("mysql -N -B -e \"SELECT @@innodb_buffer_pool_size/1024/1024 AS innodb_buffer_pool_size_mb; SELECT table_schema, COUNT(*) FROM information_schema.tables GROUP BY table_schema; SELECT table_schema, ROUND(SUM(data_length+index_length)/1024/1024,2) AS size_mb FROM information_schema.tables GROUP BY table_schema;\"")
print(out[:1500])

# 6. 安全：root host + 监听
print("\n===== SECURITY =====")
code, out, err = run("mysql -N -B -e \"SELECT user, host, plugin FROM mysql.user;\" 2>/dev/null; echo ---; ss -tlnp | grep 3306; echo ---; sudo grep -i 'bind-address\\|skip-networking\\|mysqlx-bind-address' /etc/mysql/mysql.conf.d/*.cnf 2>/dev/null")
print(out[:1000])

c.close()
print("\n=== DONE ===")
