import paramiko, sys

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:160]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2000:])
    if err: print("[stderr]", err[-300:])
    print(f"exit={ec}")
    return ec

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Stop and check
run(c, "systemctl stop aggrelay-go.service; systemctl is-active aggrelay-go.service", timeout=10)

# Check aggrelay user groups
run(c, "id aggrelay; getent group aggrelay", timeout=5)

# Fix: add aggrelay user to aggrelay group
run(c, "usermod -aG aggrelay aggrelay 2>&1; id aggrelay", timeout=5)

# Also fix /etc/aggrelay directory permissions - aggrelay needs to traverse
run(c, "chmod 0750 /etc/aggrelay && ls -la /etc/ | grep aggrelay", timeout=5)

# Try again
run(c, "sudo -u aggrelay bash -c 'cat /etc/aggrelay/aggrelay.env && echo READ_OK'", timeout=5)

# systemd verify and start
run(c, "systemd-analyze verify /etc/systemd/system/aggrelay-go.service 2>&1; echo verify=$?", timeout=5)
run(c, "systemctl start aggrelay-go.service 2>&1; sleep 5; systemctl is-active aggrelay-go.service", timeout=15)
run(c, "curl -fsS http://127.0.0.1:18080/healthz 2>&1; echo hz=$?", timeout=5)
run(c, "curl -fsS http://127.0.0.1:18080/readyz 2>&1; echo rz=$?", timeout=5)
run(c, "journalctl -u aggrelay-go.service --no-pager -n 15 2>&1", timeout=5)

c.close()
print("\n=== DONE ===", flush=True)
