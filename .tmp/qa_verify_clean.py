import paramiko, json

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

def api(method, path, token=None, data=None):
    hdr = ""
    if token: hdr += f" -H 'Authorization: Bearer {token}'"
    if data is not None:
        hdr += " -H 'Content-Type: application/json'"
        hdr += f" --data '{json.dumps(data)}'"
    cmd = f"curl -sS -m 15 -X {method} http://127.0.0.1:18080{path}{hdr}"
    _, so, _ = c.exec_command(cmd, timeout=30)
    return so.read().decode(errors="replace").strip()

tok = json.loads(api("POST", "/api/v1/auth/login", data={"username": "admin", "password": "qQ0aZorkFaYCfYiNTSiS"}))["token"]
roles = json.loads(api("GET", "/api/v1/authz/roles", tok))["items"]
print("bindings:", [(r.get("username"), r.get("role")) for r in roles])
me = json.loads(api("GET", "/api/v1/auth/me", tok))
print("admin roles:", me.get("roles"), "perm_count:", len(me.get("permissions") or []))
c.close()
