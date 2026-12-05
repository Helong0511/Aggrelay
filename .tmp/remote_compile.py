import paramiko, sys, os, time

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=120):
    print(f"\n>>> {cmd[:160]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2000:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={ec}")
    return ec

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Step 1: Extract source
run(c, "cd /tmp && rm -rf /tmp/Aggrelay && tar xzf aggrelay-src.tar.gz && ls /tmp/Aggrelay/cmd/ && cat /tmp/Aggrelay/go.mod | head -5", timeout=15)

# Step 2: Compile (Go 1.26 might auto-download 1.27.4 toolchain)
run(c, "cd /tmp/Aggrelay && go env GOPROXY GOTOOLCHAIN", timeout=10)
run(c, "cd /tmp/Aggrelay && CGO_ENABLED=0 go build -o /data/Aggrelay/bin/aggrelay-api -ldflags='-s -w' ./cmd/aggrelay-api 2>&1", timeout=300)
run(c, "cd /tmp/Aggrelay && CGO_ENABLED=0 go build -o /data/Aggrelay/bin/aggrelay-migrate -ldflags='-s -w' ./cmd/aggrelay-migrate 2>&1", timeout=300)
run(c, "cd /tmp/Aggrelay && CGO_ENABLED=0 go build -o /data/Aggrelay/bin/aggrelay-bootstrap -ldflags='-s -w' ./cmd/aggrelay-bootstrap 2>&1", timeout=300)

# Step 3: Set perms and verify
run(c, "chmod 0755 /data/Aggrelay/bin/aggrelay-* && ls -lh /data/Aggrelay/bin/aggrelay-*", timeout=5)
run(c, "file /data/Aggrelay/bin/aggrelay-*", timeout=5)

c.close()
print("\n=== COMPILE DONE ===", flush=True)
