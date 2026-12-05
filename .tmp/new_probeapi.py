import paramiko, sys, json

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=30):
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

TENANT = "179c7136-1f63-46f4-95ec-521a7c56eb3d"
ADMIN = "qQ0aZorkFaYCfYiNTSiS"

# Login for token
_, out = run(c, f"""curl -sS -X POST http://127.0.0.1/api/v1/auth/login -H 'Content-Type: application/json' \\
  --data '{{"tenant_id":"{TENANT}","username":"admin","password":"{ADMIN}"}}' """, timeout=10)
token = json.loads(out)["token"]

# Probe all user-related endpoints with OPTIONS and various methods
endpoints = [
    "/api/v1/users",
    "/api/v1/users/me",
    "/api/v1/users/current",
    "/api/v1/auth/me",
    "/api/v1/tenants",
    "/api/v1/permissions",
    "/api/v1/permissions/policies",
    "/api/v1/permissions/groups",
]

for ep in endpoints:
    run(c, f"""for m in GET POST PUT DELETE OPTIONS; do
  code=$(curl -sS -m 5 -o /dev/null -w '%{{http_code}}' -X $m -H 'Authorization: Bearer {token}' http://127.0.0.1{ep})
  echo "$m {ep} => $code"
done""", timeout=20)

# Also check openapi.json for user paths
run(c, "grep -A2 '\"/api/v1/users' /opt/Aggrelay/Aggrelay/docs/api/openapi.json 2>&1 | head -60", timeout=10)

# And auth paths
run(c, "grep -A2 '\"/api/v1/auth' /opt/Aggrelay/Aggrelay/docs/api/openapi.json 2>&1 | head -40", timeout=10)

c.close()
print("\n=== PROBE DONE ===", flush=True)
