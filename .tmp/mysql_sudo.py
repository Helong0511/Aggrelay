# -*- coding: utf-8 -*-
"""MySQL 参数直查：sudo mysql + 完整 mysqld.cnf + 现状修复建议"""
import paramiko

c = paramiko.SSHClient()
c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect('43.159.228.15', 22, 'ubuntu', '`Z84K.75QseHW{c', timeout=30)

def run(cmd, timeout=60):
    _, so, se = c.exec_command(cmd, timeout=timeout)
    try: out = so.read().decode(errors='replace').strip()
    except: out = '[TIMEOUT]'
    try: err = se.read().decode(errors='replace').strip()
    except: err = ''
    return so.channel.recv_exit_status(), out, err

KEY_VARS = [
    'innodb_buffer_pool_size','innodb_buffer_pool_instances',
    'innodb_redo_log_capacity','innodb_log_file_size','innodb_log_buffer_size',
    'innodb_flush_log_at_trx_commit','innodb_flush_method','innodb_file_per_table',
    'innodb_read_io_threads','innodb_write_io_threads','innodb_io_capacity','innodb_io_capacity_max',
    'innodb_purge_threads','innodb_open_files',
    'max_connections','max_connect_errors','wait_timeout','interactive_timeout',
    'max_allowed_packet','back_log','thread_cache_size','table_open_cache',
    'open_files_limit','bind_address','port','mysqlx',
    'slow_query_log','long_query_time','slow_query_log_file',
    'character_set_server','collation_server','transaction_isolation',
    'tmp_table_size','max_heap_table_size','sort_buffer_size','join_buffer_size',
    'query_cache_type','sync_binlog','log_bin','binlog_format',
    'log_error','pid_file','datadir'
]

print('===== sudo mysql SHOW VARIABLES =====')
for k in KEY_VARS:
    code, out, err = run(f"sudo mysql -N -B -e \"SHOW VARIABLES LIKE '{k}';\" 2>&1")
    if out and 'ERROR' not in out:
        print(f"  {out}")

print('\n===== sudo mysql SHOW STATUS =====')
KEY_STATUS = ['Innodb_buffer_pool_reads','Innodb_buffer_pool_read_requests',
              'Innodb_buffer_pool_pages_total','Innodb_buffer_pool_pages_free',
              'Connections','Threads_connected','Threads_running','Max_used_connections',
              'Created_tmp_disk_tables','Slow_queries','Queries','Uptime',
              'Open_files','Open_tables','Table_open_cache_hits','Table_open_cache_misses',
              'Innodb_row_lock_waits']
for k in KEY_STATUS:
    code, out, err = run(f"sudo mysql -N -B -e \"SHOW GLOBAL STATUS LIKE '{k}';\"")
    if out: print(f"  {out}")

print('\n===== sudo mysql DB INFO =====')
code, out, err = run("sudo mysql -N -B -e \"SELECT @@innodb_buffer_pool_size/1024/1024 AS ibp_mb; SELECT table_schema, COUNT(*) AS n, ROUND(SUM(data_length+index_length)/1024/1024,1) AS size_mb FROM information_schema.tables GROUP BY table_schema;\"")
print(out)

print('\n===== sudo mysql USERS =====')
code, out, err = run("sudo mysql -N -B -e \"SELECT user, host, plugin FROM mysql.user;\"")
print(out)

print('\n===== mysqld.cnf 完整 =====')
code, out, err = run("sudo cat /etc/mysql/mysql.conf.d/mysqld.cnf")
print(out)

print('\n===== systemd unit =====')
code, out, err = run("systemctl cat mysql --no-pager")
print(out)

print('\n===== reboot 后错误日志 =====')
code, out, err = run("sudo grep -A1 -B1 'redo\\|fatal\\|error\\|denied' /var/log/mysql/error.log 2>/dev/null | tail -30")
print(out)

print('\n===== 进程 =====')
code, out, err = run("ps -C mysqld -o pid,rss,vsz,%mem,%cpu,etime --no-headers 2>/dev/null; echo ---; systemctl show mysql -p MemoryCurrent,MemoryPeak,MainPID")
print(out)

c.close()
print('\n=== DONE ===')
