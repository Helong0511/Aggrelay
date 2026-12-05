import paramiko, sys, json, uuid

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:180]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    rc = so.channel.recv_exit_status()
    if out: print("OUT:", out[-1500:])
    if err: print("ERR:", err[-300:])
    print(f"RC={rc}", flush=True)
    return out, err

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

TENANT = "179c7136-1f63-46f4-95ec-521a7c56eb3d"

# Login
out, _ = run(c, f"""curl -sS -X POST http://127.0.0.1/api/v1/auth/login -H 'Content-Type: application/json' -d '{{"tenant_id":"{TENANT}","username":"admin","password":"qQ0aZorkFaYCfYiNTSiS"}}'""", timeout=10)
token = json.loads(out)["token"]

IK = uuid.uuid4().hex  # Idempotency-Key

# Test authz/permissions POST with Idempotency-Key
run(c, f"""curl -sS -m 8 -X POST http://127.0.0.1/api/v1/authz/permissions \\
  -H "Authorization: Bearer {token}" \\
  -H "Content-Type: application/json" \\
  -H "Idempotency-Key: {IK}" \\
  -d '{{"role":"admin","tenant_id":"{TENANT}","resource":"/api/v1/files","action":"GET"}}' \\
  -w '\\nHTTP=%{{http_code}}'""", timeout=10)

# Try alternative body shapes
for body in [
    '{"role":"admin","resource":"/api/v1/files","action":"GET"}',
    '{"role":"admin","obj":"/api/v1/files","act":"GET"}',
    '{"v0":"admin","v1":"'+TENANT+'","v2":"/api/v1/files","v3":"GET"}',
]:
    ik = uuid.uuid4().hex
    run(c, f"""curl -sS -m 8 -X POST http://127.0.0.1/api/v1/authz/permissions \\
      -H "Authorization: Bearer {token}" -H "Content-Type: application/json" -H "Idempotency-Key: {ik}" \\
      -d '{body}' -w '\\nHTTP=%{{http_code}}'""", timeout=10)

# authz/roles POST with Idempotency-Key
ik = uuid.uuid4().hex
run(c, f"""curl -sS -m 8 -X POST http://127.0.0.1/api/v1/authz/roles \\
  -H "Authorization: Bearer {token}" -H "Content-Type: application/json" -H "Idempotency-Key: {ik}" \\
  -d '{{"role":"admin","user_id":"483d9f0c-8844-46bb-8c69-ae292c4f77f0","tenant_id":"{TENANT}"}}' \\
  -w '\\nHTTP=%{{http_code}}'""", timeout=10)

# users POST with Idempotency-Key
ik = uuid.uuid4().hex
run(c, f"""curl -sS -m 8 -X POST http://127.0.0.1/api/v1/users \\
  -H "Authorization: Bearer {token}" -H "Content-Type: application/json" -H "Idempotency-Key: {ik}" \\
  -d '{{"tenant_id":"{TENANT}","username":"testuser","password":"Test@123456"}}' \\
  -w '\\nHTTP=%{{http_code}}'""", timeout=10)

# openapi schemas detail
run(c, """python3 -c "
import json
with open('/opt/Aggrelay/Aggrelay/docs/api/openapi.json') as f:
    s = json.load(f)
for name, schema in s.get('components',{}).get('schemas',{}).items():
    if 'Permission' in name or 'Role' in name or 'User' in name:
        print(f'\\n=== {name} ===')
        print(json.dumps(schema, indent=2)[:500])
" """, timeout=10)

c.close()
