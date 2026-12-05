import paramiko, json

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

def sh(cmd, timeout=20):
    _, so, se = c.exec_command(cmd, timeout=timeout)
    return so.read().decode(errors="replace").strip(), se.read().decode(errors="replace").strip()

out, _ = sh("""curl -sS -m 10 -X POST http://127.0.0.1:18080/api/v1/auth/login -H 'Content-Type: application/json' \
  --data '{"username":"admin","password":"qQ0aZorkFaYCfYiNTSiS"}'""")
token = json.loads(out)["token"]
print("roles:", sh(f"curl -sS -m 10 -H 'Authorization: Bearer {token}' http://127.0.0.1:18080/api/v1/authz/roles")[0])
print("users:", sh(f"curl -sS -m 10 -H 'Authorization: Bearer {token}' 'http://127.0.0.1:18080/api/v1/users?limit=200'")[0])
c.close()
