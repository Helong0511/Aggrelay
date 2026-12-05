import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=120):
    print(f"\n>>> {cmd[:160]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2000:])
    if err: print("[stderr]", err[-400:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

run(c, "sudo tail -20 /var/log/redis/redis-server.log 2>&1", timeout=15)
run(c, "sudo redis-server --test-memory 2 2>&1 | tail -2; sudo -u redis redis-server /etc/redis/redis.conf --daemonize no 2>&1 | head -10 & sleep 2; sudo pkill -f 'redis-server 127' 2>/dev/null; echo probe_done", timeout=30)

c.close()
print("\n=== DONE ===", flush=True)
