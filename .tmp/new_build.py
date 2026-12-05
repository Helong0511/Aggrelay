import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=600):
    print(f"\n>>> {cmd[:150]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2000:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

run(c, "ls /opt/Aggrelay/Aggrelay; echo ---; ls /opt/Aggrelay/Aggrelay/cmd; echo ---; ls /opt/Aggrelay/Aggrelay/deploy/migrations 2>&1 | wc -l", timeout=15)

# Build all three binaries (memory is plenty here)
run(c, "cd /opt/Aggrelay/Aggrelay && export PATH=/usr/local/go/bin:$PATH && CGO_ENABLED=0 go build -o /tmp/aggrelay-migrate -ldflags='-s -w' ./cmd/aggrelay-migrate && echo migrate_ok && ls -lh /tmp/aggrelay-migrate", timeout=600)
run(c, "cd /opt/Aggrelay/Aggrelay && export PATH=/usr/local/go/bin:$PATH && CGO_ENABLED=0 go build -o /tmp/aggrelay-bootstrap -ldflags='-s -w' ./cmd/aggrelay-bootstrap && echo bootstrap_ok && ls -lh /tmp/aggrelay-bootstrap", timeout=600)
run(c, "cd /opt/Aggrelay/Aggrelay && export PATH=/usr/local/go/bin:$PATH && CGO_ENABLED=0 go build -gcflags=all=-l -o /tmp/aggrelay-api -ldflags='-s -w' ./cmd/aggrelay-api && echo api_ok && ls -lh /tmp/aggrelay-api", timeout=600)

# Install
run(c, "sudo install -m 0755 -o aggrelay -g aggrelay /tmp/aggrelay-migrate /tmp/aggrelay-bootstrap /tmp/aggrelay-api /data/Aggrelay/bin/ && ls -lh /data/Aggrelay/bin/", timeout=30)

c.close()
print("\n=== BUILD DONE ===", flush=True)
