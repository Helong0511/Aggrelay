import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=60):
    print(f"\n>>> {cmd[:150]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-1500:])
    if err: print("[stderr]", err[-300:])
    print(f"exit={ec}")
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

run(c, "uname -a; cat /etc/os-release | head -2", timeout=10)
run(c, "nproc; free -h; df -h / | tail -1; swapon --show", timeout=10)
run(c, "echo 'Z84K.75QseHW{c' | sudo -S -p '' whoami 2>&1; echo sudo_test_done", timeout=10)
run(c, "ss -tlnp 2>/dev/null | head -20 || netstat -tlnp 2>/dev/null | head -20", timeout=10)
run(c, "echo 'Z84K.75QseHW{c' | sudo -S -p '' systemctl list-units --type=service --state=running --no-pager 2>&1 | grep -v systemd | head -25", timeout=15)
run(c, "which docker psql redis-server nginx go python3 2>&1; go version 2>&1", timeout=10)
run(c, "dig +short yh-ad.com @8.8.8.8 2>/dev/null || nslookup yh-ad.com 8.8.8.8 2>&1 | tail -5", timeout=15)
run(c, "curl -sI -m 8 http://127.0.0.1:80 2>&1 | head -3 || echo no_local_80", timeout=15)

c.close()
print("\n=== INVENTORY DONE ===", flush=True)
