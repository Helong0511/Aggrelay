import paramiko, sys, json

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:180]}", flush=True)
    stdin, stdout, stderr = c.exec_command(cmd, timeout=timeout)
    out = stdout.read().decode(errors="replace")
    err = stderr.read().decode(errors="replace")
    rc = stdout.channel.recv_exit_status()
    if out.strip(): print("OUT:", out.strip()[-1800:])
    if err.strip(): print("ERR:", err.strip()[-400:])
    print(f"RC={rc}", flush=True)
    return out.strip(), err.strip()

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

TENANT = "179c7136-1f63-46f4-95ec-521a7c56eb3d"

# Login
out, _ = run(c, f"""curl -sS -X POST http://127.0.0.1/api/v1/auth/login -H 'Content-Type: application/json' -d '{{"tenant_id":"{TENANT}","username":"admin","password":"qQ0aZorkFaYCfYiNTSiS"}}'""", timeout=10)
token = json.loads(out)["token"]
print(f"TOKEN OK len={len(token)}")

# Test authz/permissions POST
print("\n=== authz/permissions POST ===")
out, _ = run(c, f"""curl -sS -m 8 -X POST http://127.0.0.1/api/v1/authz/permissions -H "Authorization: Bearer {token}" -H 'Content-Type: application/json' -d '{{"role":"admin","tenant_id":"{TENANT}","resource":"/api/v1/files","action":"GET"}}' -w '\\nHTTP_CODE=%{{http_code}}'""", timeout=10)

# Test with Casbin-style fields
print("\n=== authz/permissions POST v2 ===")
out, _ = run(c, f"""curl -sS -m 8 -X POST http://127.0.0.1/api/v1/authz/permissions -H "Authorization: Bearer {token}" -H 'Content-Type: application/json' -d '{{"ptype":"p","v0":"admin","v1":"{TENANT}","v2":"/api/v1/files","v3":"GET"}}' -w '\\nHTTP_CODE=%{{http_code}}'""", timeout=10)

# Test authz/roles POST
print("\n=== authz/roles POST ===")
out, _ = run(c, f"""curl -sS -m 8 -X POST http://127.0.0.1/api/v1/authz/roles -H "Authorization: Bearer {token}" -H 'Content-Type: application/json' -d '{{"role":"admin","user_id":"483d9f0c-8844-46bb-8c69-ae292c4f77f0","tenant_id":"{TENANT}"}}' -w '\\nHTTP_CODE=%{{http_code}}'""", timeout=10)

# Look at openapi
print("\n=== openapi authz schemas ===")
out, _ = run(c, "cat /opt/Aggrelay/Aggrelay/docs/api/openapi.json | python3 -c \"import sys,json; s=json.load(sys.stdin); [print(m.upper(), p, ':', json.dumps(d.get('requestBody',{}).get('content',{}).get('application/json',{}).get('schema',{}), indent=2)) for p,ms in s['paths'].items() for m,d in ms.items() if 'authz' in p and m.lower()=='post']\"", timeout=10)

c.close()
