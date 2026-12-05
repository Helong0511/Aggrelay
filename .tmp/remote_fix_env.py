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

# Check aggrelay.env for Windows line endings
run(c, "cat -A /etc/aggrelay/aggrelay.env 2>&1", timeout=5)
run(c, "hexdump -C /etc/aggrelay/aggrelay.env | head -10 2>&1", timeout=5)

# Fix: remove \r and ensure proper format
run(c, "sed -i 's/\\r$//' /etc/aggrelay/aggrelay.env && cat -A /etc/aggrelay/aggrelay.env", timeout=5)

# Run with explicit export
run(c, "export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; /data/Aggrelay/bin/aggrelay-migrate -config /etc/aggrelay/config.yaml 2>&1", timeout=120)

# Verify tables
run(c, "PGPASSWORD='REPLACE_WITH_PROD_PASSWORD' /usr/pgsql-16/bin/psql -h 127.0.0.1 -U aggrelay -d aggrelay -c '\\dt' 2>&1", timeout=10)

c.close()
print("\n=== DONE ===", flush=True)
