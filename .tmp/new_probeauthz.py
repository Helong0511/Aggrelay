import paramiko, sys, json

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:160]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    if out: print(out[-1500:])
    if err: print("[stderr]", err[-300:])
    return out, err

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

TENANT = "179c7136-1f63-46f4-95ec-521a7c56eb3d"

# Login
_, out = run(c, f"""curl -sS -X POST http://127.0.0.1/api/v1/auth/login -H 'Content-Type: application/json' \\
  --data '{{"tenant_id":"{TENANT}","username":"admin","password":"qQ0aZorkFaYCfYiNTSiS"}}' """, timeout=10)
token = json.loads(out)["token"]

# Probe authz endpoints with various body shapes
print("\n=== authz/permissions POST ===")
for body in [
    '{"ptype":"p","v0":"admin","v1":"'+TENANT+'","v2":"/api/v1/files","v3":"GET"}',
    '{"role":"admin","resource":"/api/v1/files","action":"GET"}',
    '{"role":"admin","tenant_id":"'+TENANT+'","resource":"/api/v1/files","action":"GET"}',
]:
    run(c, f"""curl -sS -m 8 -X POST http://127.0.0.1/api/v1/authz/permissions \\
      -H 'Authorization: Bearer {token}' -H 'Content-Type: application/json' \\
      --data '{body}' -w '\\nHTTP=%{{http_code}}\\n'""", timeout=10)

print("\n=== authz/roles POST ===")
for body in [
    '{"role":"admin","user_id":"483d9f0c-8844-46bb-8c69-ae292c4f77f0","tenant_id":"'+TENANT+'"}',
    '{"role":"admin","subject":"483d9f0c-8844-46bb-8c69-ae292c4f77f0"}',
]:
    run(c, f"""curl -sS -m 8 -X POST http://127.0.0.1/api/v1/authz/roles \\
      -H 'Authorization: Bearer {token}' -H 'Content-Type: application/json' \\
      --data '{body}' -w '\\nHTTP=%{{http_code}}\\n'""", timeout=10)

print("\n=== users POST (create) ===")
for body in [
    '{"tenant_id":"'+TENANT+'","username":"testuser","password":"Test@123456"}',
    '{"username":"testuser2","password":"Test@123456","email":"t@t.com"}',
]:
    run(c, f"""curl -sS -m 8 -X POST http://127.0.0.1/api/v1/users \\
      -H 'Authorization: Bearer {token}' -H 'Content-Type: application/json' \\
      --data '{body}' -w '\\nHTTP=%{{http_code}}\\n'""", timeout=10)

# Also look at openapi.json schemas for these endpoints
print("\n=== openapi schemas ===")
run(c, """python3 -c "
import json
with open('/opt/Aggrelay/Aggrelay/docs/api/openapi.json') as f:
    spec = json.load(f)
for path, methods in spec.get('paths', {}).items():
    if 'authz' in path or path == '/api/v1/users':
        for m, detail in methods.items():
            if m.lower() in ('post','put','delete'):
                rb = detail.get('requestBody',{})
                ref = None
                if rb:
                    ct = rb.get('content',{})
                    j = ct.get('application/json',{})
                    ref = j.get('schema',{}).get('\$ref','') or j.get('schema',{}).get('properties',{})
                print(f'{m.upper()} {path}: request={ref}')
" 2>&1 | head -30""", timeout=10)

c.close()
