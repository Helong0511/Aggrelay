import paramiko

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

sql = """\\pset border 2
SELECT g.v0 AS user_id, g.v1 AS role, g.v2 AS tenant,
       COALESCE(u.username, '(no user row)') AS username,
       COALESCE(u.status, '-') AS status,
       (u.deleted_at IS NOT NULL) AS deleted
FROM casbin_rule g LEFT JOIN users u ON u.id::text = g.v0
WHERE g.ptype = 'g' ORDER BY g.v0;

SELECT id::text, username, status, deleted_at IS NOT NULL AS deleted, created_at
FROM users WHERE tenant_id = '179c7136-1f63-46f4-95ec-521a7c56eb3d' ORDER BY created_at;
"""

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)
sftp = c.open_sftp()
with sftp.open("/tmp/rolecheck.sql", "w") as f:
    f.write(sql)
sftp.close()
cmd = ("sudo bash -c 'set -a; source /etc/aggrelay/aggrelay.env; set +a; "
       "PGPASSWORD=$AGGRELAY_DB_PASSWORD /usr/lib/postgresql/16/bin/psql -h 127.0.0.1 -U aggrelay_api -d aggrelay "
       "-f /tmp/rolecheck.sql'")
_, so, se = c.exec_command(cmd, timeout=30)
print(so.read().decode(errors="replace"))
print(se.read().decode(errors="replace"))
c.close()
