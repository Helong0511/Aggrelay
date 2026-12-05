# -*- coding: utf-8 -*-
import paramiko, json

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"
c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

def sh(cmd, t=60):
    _, so, se = c.exec_command(cmd, timeout=t)
    return so.read().decode(errors="replace").strip()

tok = json.loads(sh("curl -sS -m 10 http://127.0.0.1:18080/api/v1/auth/login "
                    "-H 'Content-Type: application/json' "
                    "--data '{\"username\":\"admin\",\"password\":\"qQ0aZorkFaYCfYiNTSiS\"}'"))["token"]
H = f"-H 'Authorization: Bearer {tok}'"

# users 游标翻页：两页合并应覆盖全部用户
b1 = json.loads(sh(f"curl -sS {H} 'http://127.0.0.1:18080/api/v1/users?limit=1'"))
p1 = [u["username"] for u in b1.get("items", [])]
nc = b1.get("next_cursor", "")
print("page1:", p1, "next:", bool(nc))
if nc:
    b2 = json.loads(sh(f"curl -sS {H} 'http://127.0.0.1:18080/api/v1/users?limit=1&cursor={nc}'"))
    p2 = [u["username"] for u in b2.get("items", [])]
    print("page2:", p2, "overlap:", set(p1) & set(p2))
else:
    print("only one page of users")

# registrations 游标
b = json.loads(sh(f"curl -sS {H} 'http://127.0.0.1:18080/api/v1/registrations?limit=1'"))
print("regs page1 next_cursor:", bool(b.get("next_cursor")), "limit:", b.get("limit"))

# tasks 游标（若有多条任务）
b = json.loads(sh(f"curl -sS {H} 'http://127.0.0.1:18080/api/v1/tasks?limit=1'"))
nc = b.get("next_cursor", "")
print("tasks page1 next:", bool(nc))
if nc:
    b2 = json.loads(sh(f"curl -sS {H} 'http://127.0.0.1:18080/api/v1/tasks?limit=1&cursor={nc}'"))
    print("tasks page2 status:", b2.get("limit"), "items:", len(b2.get("items", [])))
c.close()
