import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:140]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-1500:])
    if err: print("[stderr]", err[-300:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Get all routes from the binary by checking openapi.json in docs
run(c, "cat /opt/Aggrelay/Aggrelay/docs/api/openapi.json 2>&1 | head -200", timeout=10)

# Test key APIs with the admin user
TENANT = "179c7136-1f63-46f4-95ec-521a7c56eb3d"
ADMIN = c.exec_command("sudo sed -n 5p /tmp/secrets.txt")[1].read().decode().strip()

# Login and get token
_, out = run(c, f"""curl -sS -X POST http://127.0.0.1/api/v1/auth/login -H 'Content-Type: application/json' \\
  --data '{{"tenant_id":"{TENANT}","username":"admin","password":"{ADMIN}"}}' """, timeout=10)

import json
token = json.loads(out)["token"]
print(f"\n*** TOKEN LENGTH: {len(token)} ***\n")

# Test /auth/me
run(c, f"curl -sS -H 'Authorization: Bearer {token}' http://127.0.0.1/api/v1/auth/me", timeout=10)

# Test files list (empty)
run(c, f"curl -sS -H 'Authorization: Bearer {token}' http://127.0.0.1/api/v1/files", timeout=10)

# Test tasks list (empty)
run(c, f"curl -sS -H 'Authorization: Bearer {token}' http://127.0.0.1/api/v1/tasks", timeout=10)

# Test notifications list (empty)
run(c, f"curl -sS -H 'Authorization: Bearer {token}' http://127.0.0.1/api/v1/notifications", timeout=10)

c.close()
print("\n=== API PROBE DONE ===", flush=True)
