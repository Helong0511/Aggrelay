import paramiko, sys, time

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=300):
    print(f"\n>>> {cmd[:150]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-1800:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# PGDG repo for jammy
run(c, "curl -fsSL https://www.postgresql.org/media/keys/ACCC4CF8.asc | sudo gpg --dearmor --yes -o /etc/apt/trusted.gpg.d/pgdg.gpg && echo 'deb http://apt.postgresql.org/pub/repos/apt jammy-pgdg main' | sudo tee /etc/apt/sources.list.d/pgdg.list", timeout=60)
run(c, "sudo apt-get update -o Acquire::Retries=3 2>&1 | tail -3", timeout=300)
run(c, "sudo DEBIAN_FRONTEND=noninteractive apt-get install -y postgresql-16 redis-server nginx certbot python3-certbot-nginx 2>&1 | tail -6", timeout=600)

# Verify versions
run(c, "/usr/lib/postgresql/16/bin/postgres --version; redis-server --version; nginx -v 2>&1", timeout=15)

# Go 1.27.4
run(c, "curl -fsSL -o /tmp/go1.27.4.tar.gz https://go.dev/dl/go1.27.4.linux-amd64.tar.gz && ls -lh /tmp/go1.27.4.tar.gz", timeout=300)
run(c, "sudo rm -rf /usr/local/go && sudo tar -C /usr/local -xzf /tmp/go1.27.4.tar.gz && /usr/local/go/bin/go version", timeout=120)

c.close()
print("\n=== DEPS DONE ===", flush=True)
