# -*- coding: utf-8 -*-
"""MySQL 专项审计（配置/运行/日志/资源/安全/与硬件匹配度）"""
import paramiko

c = paramiko.SSHClient()
c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect('43.159.228.15', 22, 'ubuntu', '`Z84K.75QseHW{c', timeout=30)

CMDS = [
    ("== 基本信息 ==", 
     "systemctl status mysql --no-pager | head -18; echo ---; mysql --version 2>/dev/null; echo ---; mysqld --version 2>/dev/null; echo ---; hostnamectl --no-pager | grep -E 'Machine|Virtual'"),

    ("== 硬件基线 ==", 
     "free -h | head -2; echo ---; nproc; echo cores; echo ---; df -hT /var/lib/mysql 2>/dev/null || df -hT /; echo ---; df -i /"),

    ("== 配置文件全貌 ==",
     "echo --- 搜索配置文件 ---; sudo ls -la /etc/mysql/ /etc/mysql/mysql.conf.d/ /etc/mysql/conf.d/ 2>/dev/null; echo --- my.cnf 主配置 ---; sudo cat /etc/mysql/my.cnf 2>/dev/null; echo --- mysqld.cnf ---; sudo cat /etc/mysql/mysql.conf.d/mysqld.cnf 2>/dev/null; echo --- conf.d 其他 ---; sudo for f in /etc/mysql/conf.d/*.cnf; do echo \"## $f\"; sudo cat $f; done 2>/dev/null"),

    ("== 核心参数 SHOW VARIABLES ==",
     "mysql -N -B -e \"SELECT @@version AS ver; SHOW VARIABLES WHERE Variable_name IN ('innodb_buffer_pool_size','innodb_log_file_size','innodb_log_buffer_size','innodb_flush_log_at_trx_commit','innodb_flush_method','innodb_file_per_table','innodb_read_io_threads','innodb_write_io_threads','innodb_io_capacity','innodb_io_capacity_max','innodb_open_files','innodb_purge_threads','max_connections','max_connect_errors','wait_timeout','interactive_timeout','net_buffer_length','max_allowed_packet','back_log','thread_cache_size','table_open_cache','open_files_limit','slow_query_log','long_query_time','slow_query_log_file','log_error','bind_address','port','character_set_server','collation_server','tmp_table_size','max_heap_table_size','query_cache_type','query_cache_size','sort_buffer_size','join_buffer_size','read_buffer_size','read_rnd_buffer_size');\" 2>/dev/null || sudo mysql -N -B -e \"SELECT @@version AS ver; SHOW VARIABLES WHERE Variable_name IN ('innodb_buffer_pool_size','innodb_log_file_size','innodb_flush_log_at_trx_commit','innodb_flush_method','innodb_file_per_table','max_connections','max_connect_errors','wait_timeout','max_allowed_packet','bind_address','port','slow_query_log','long_query_time','character_set_server','collation_server');\""),

    ("== 运行状态 SHOW STATUS ==",
     "mysql -N -B -e \"SHOW GLOBAL STATUS WHERE Variable_name IN ('Innodb_buffer_pool_reads','Innodb_buffer_pool_read_requests','Innodb_buffer_pool_pages_total','Innodb_buffer_pool_pages_free','Innodb_buffer_pool_pages_dirty','Innodb_row_lock_current_waits','Innodb_row_lock_waits','Connections','Threads_connected','Threads_running','Max_used_connections','Created_tmp_disk_tables','Created_tmp_tables','Slow_queries','Queries','Uptime','Open_files','Open_tables','Table_open_cache_misses','Table_open_cache_hits');\" 2>/dev/null | column -t || sudo mysql -N -B -e \"SHOW GLOBAL STATUS WHERE Variable_name IN ('Innodb_buffer_pool_reads','Innodb_buffer_pool_read_requests','Innodb_buffer_pool_pages_total','Innodb_buffer_pool_pages_free','Max_used_connections','Threads_connected','Created_tmp_disk_tables','Slow_queries','Queries');\""),

    ("== 当前连接/进程 ==",
     "mysql -N -B -e \"SHOW PROCESSLIST;\" 2>/dev/null; echo ---; mysql -N -B -e \"SELECT COUNT(*) FROM information_schema.processlist;\" 2>/dev/null; echo total_connections_now"),

    ("== 日志 ==",
     "echo --- error log ---; sudo tail -20 /var/log/mysql/error.log 2>/dev/null; echo --- slow log ---; sudo tail -5 /var/log/mysql/slow.log 2>/dev/null || echo NO_SLOW_LOG; echo --- 最近 err 数量 ---; sudo grep -ci 'error\\|warn\\|fatal' /var/log/mysql/error.log 2>/dev/null"),

    ("== 数据 ==",
     "sudo du -sh /var/lib/mysql 2>/dev/null; echo --- databases ---; mysql -N -B -e \"SHOW DATABASES; SELECT table_schema, COUNT(*) AS tables FROM information_schema.tables GROUP BY table_schema;\" 2>/dev/null; echo --- tables size ---; mysql -N -B -e \"SELECT table_schema, SUM(data_length+index_length)/1024/1024 AS size_mb FROM information_schema.tables GROUP BY table_schema;\" 2>/dev/null"),

    ("== 安全配置 ==",
     "echo --- 监听 ---; ss -tlnp | grep 3306; echo --- users ---; mysql -N -B -e \"SELECT user, host FROM mysql.user;\" 2>/dev/null; echo --- 外部 root? ---; mysql -N -B -e \"SELECT user, host FROM mysql.user WHERE user='root';\" 2>/dev/null"),

    ("== 资源占用 ==",
     "systemctl show mysql -p MainPID,MemoryCurrent,MemoryPeak,TasksCurrent; echo ---; ps -C mysqld -o pid,rss,vsz,%mem,%cpu --no-headers 2>/dev/null"),

    ("== reboot 后服务状态 ==",
     "systemctl is-active mysql postgresql@16-main redis-server nginx aggrelay-go 2>&1; echo ---; curl -sS -m 10 http://127.0.0.1:18080/readyz 2>/dev/null"),
]

for block in CMDS:
    name, cmd = block[0], block[1]
    _, so, se = c.exec_command(cmd, timeout=90)
    try: out = so.read().decode(errors='replace').strip()
    except: out = '[TIMEOUT]'
    try: err = se.read().decode(errors='replace').strip()
    except: err = ''
    print(f'\n{name}')
    print('-' * 60)
    print(out[:2500] if out else '(empty)')
    if err and len(err) < 500: print('[stderr]', err[:500])

c.close()
print('\n=== MYSQL AUDIT DONE ===')
