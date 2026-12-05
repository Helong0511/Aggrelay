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

TENANT = "179c7136-1f63-46f4-95ec-521a7c56eb3d"

# 1. Check current Casbin policies
run(c, f"""sudo bash -c 'set -a; source /etc/aggrelay/aggrelay.env; set +a
PGPASSWORD=$AGGRELAY_DB_PASSWORD /usr/lib/postgresql/16/bin/psql -h 127.0.0.1 -U aggrelay_api -d aggrelay -c "SELECT * FROM casbin_rule;"'""", timeout=15)

# 2. Grant full permissions to admin role (文件/任务/通知全部 CRUD)
# Admin user_id from /auth/me: 483d9f0c-8844-46bb-8c69-ae292c4f77f0
ADMIN_UID = "483d9f0c-8844-46bb-8c69-ae292c4f77f0"
run(c, f"""sudo bash -c 'set -a; source /etc/aggrelay/aggrelay.env; set +a
PGPASSWORD=$AGGRELAY_DB_PASSWORD /usr/lib/postgresql/16/bin/psql -h 127.0.0.1 -U aggrelay_api -d aggrelay <<SQL
-- 角色绑定（如果还没有）
INSERT INTO casbin_rule (p_type, v0, v1, v2, v3) VALUES
('g', "{ADMIN_UID}", "admin", "{TENANT}")
ON CONFLICT DO NOTHING;

-- 文件中心全权限
INSERT INTO casbin_rule (p_type, v0, v1, v2, v3) VALUES
("p", "admin", "{TENANT}", "/api/v1/files", "GET"),
("p", "admin", "{TENANT}", "/api/v1/files", "POST"),
("p", "admin", "{TENANT}", "/api/v1/files", "PUT"),
("p", "admin", "{TENANT}", "/api/v1/files", "DELETE")
ON CONFLICT DO NOTHING;

-- 任务中心全权限
INSERT INTO casbin_rule (p_type, v0, v1, v2, v3) VALUES
("p", "admin", "{TENANT}", "/api/v1/tasks", "GET"),
("p", "admin", "{TENANT}", "/api/v1/tasks", "POST"),
("p", "admin", "{TENANT}", "/api/v1/tasks", "PUT"),
("p", "admin", "{TENANT}", "/api/v1/tasks", "DELETE")
ON CONFLICT DO NOTHING;

-- 通知中心读取
INSERT INTO casbin_rule (p_type, v0, v1, v2, v3) VALUES
("p", "admin", "{TENANT}", "/api/v1/notifications", "GET")
ON CONFLICT DO NOTHING;

-- 事件中心
INSERT INTO casbin_rule (p_type, v0, v1, v2, v3) VALUES
("p", "admin", "{TENANT}", "/api/v1/events", "GET"),
("p", "admin", "{TENANT}", "/api/v1/events", "POST")
ON CONFLICT DO NOTHING;

SELECT "p_type", v0, v1, v2, v3 FROM casbin_rule ORDER BY v1, v2;
SQL
'""", timeout=15)

# 3. Need to reload Casbin (restart api, or trigger reload)
run(c, "sudo systemctl restart aggrelay-go && sleep 4 && sudo systemctl is-active aggrelay-go", timeout=15)

# 4. Test again
_, out = run(c, f"""curl -sS -X POST http://127.0.0.1/api/v1/auth/login -H 'Content-Type: application/json' \\
  --data '{{"tenant_id":"{TENANT}","username":"admin","password":"qQ0aZorkFaYCfYiNTSiS"}}' """, timeout=10)
import json
token = json.loads(out)["token"]

run(c, f"curl -sS -H 'Authorization: Bearer {token}' http://127.0.0.1/api/v1/files", timeout=10)
run(c, f"curl -sS -H 'Authorization: Bearer {token}' http://127.0.0.1/api/v1/tasks", timeout=10)
run(c, f"curl -sS -H 'Authorization: Bearer {token}' http://127.0.0.1/api/v1/notifications", timeout=10)

c.close()
print("\n=== PERMS DONE ===", flush=True)
