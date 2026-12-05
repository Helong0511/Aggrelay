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

# Fix /etc/aggrelay directory - needs aggrelay group to traverse
run(c, "systemctl stop aggrelay-go.service 2>&1; sleep 1", timeout=5)
run(c, "chown root:aggrelay /etc/aggrelay && chmod 0750 /etc/aggrelay && ls -la /etc/ | grep aggrelay", timeout=5)
run(c, "ls -la /etc/aggrelay/", timeout=5)

# Verify aggrelay can read
run(c, "sudo -u aggrelay bash -c 'cat /etc/aggrelay/aggrelay.env && echo READ_OK'", timeout=5)

# Start
run(c, "systemctl start aggrelay-go.service 2>&1; sleep 5; systemctl is-active aggrelay-go.service", timeout=15)
run(c, "curl -fsS http://127.0.0.1:18080/healthz 2>&1; echo hz=$?", timeout=5)
run(c, "curl -fsS http://127.0.0.1:18080/readyz 2>&1; echo rz=$?", timeout=5)

c.close()
print("\n=== DONE ===", flush=True)
