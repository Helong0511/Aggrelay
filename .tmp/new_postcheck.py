import paramiko, json

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=60, quiet=False):
    if not quiet: print(f"\n>>> {cmd[:150]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out and not quiet: print(out[-2000:])
    if err and not quiet: print("[stderr]", err[-400:])
    if not quiet: print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

_, out = run(c, """curl -sS -m 10 -X POST http://127.0.0.1:18080/api/v1/auth/login -H 'Content-Type: application/json' \
  --data '{"username":"admin","password":"qQ0aZorkFaYCfYiNTSiS"}'""", timeout=20, quiet=True)
token = json.loads(out)["token"]

run(c, f"curl -sS -m 10 -H 'Authorization: Bearer {token}' http://127.0.0.1:18080/api/v1/auth/me; echo", timeout=20)
run(c, "sudo bash -c 'set -a; source /etc/aggrelay/aggrelay.env; set +a; "
       "PGPASSWORD=$AGGRELAY_DB_PASSWORD /usr/lib/postgresql/16/bin/psql -h 127.0.0.1 -U aggrelay_api -d aggrelay -c "
       "\"SELECT action, actor_id IS NOT NULL AS has_actor, created_at FROM audit_logs WHERE action LIKE "
       "'user.register.%' ORDER BY created_at DESC LIMIT 5;\"'", timeout=30)
run(c, "sudo bash -c 'set -a; source /etc/aggrelay/aggrelay.env; set +a; "
       "PGPASSWORD=$AGGRELAY_DB_PASSWORD /usr/lib/postgresql/16/bin/psql -h 127.0.0.1 -U aggrelay_api -d aggrelay -c "
       "\"SELECT slug, name, status FROM tenants;\"'", timeout=30)

c.close()
print("\n=== POSTCHECK DONE ===", flush=True)
