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

# Check what paths are embedded in the binary - is it WSL or server compiled?
run(c, "strings /data/Aggrelay/bin/aggrelay-api | grep -E '/mnt/e|/root/go|/tmp/Aggrelay' | sort -u | head -20", timeout=10)

# Also check build info
run(c, "/data/Aggrelay/bin/aggrelay-api -h 2>&1 || true; /data/Aggrelay/bin/aggrelay-api --version 2>&1 || true", timeout=5)
run(c, "strings /data/Aggrelay/bin/aggrelay-api | grep -E 'runtime/go1|go1\\.2[0-9]' | head -5", timeout=10)

c.close()
print("\n=== DONE ===", flush=True)
