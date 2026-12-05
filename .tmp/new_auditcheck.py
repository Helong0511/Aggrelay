import paramiko

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)
cmd = ("sudo bash -c 'set -a; source /etc/aggrelay/aggrelay.env; set +a; "
       "PGPASSWORD=$AGGRELAY_DB_PASSWORD /usr/lib/postgresql/16/bin/psql -h 127.0.0.1 -U aggrelay_api -d aggrelay -A -F\"|\" -c "
       "\"SELECT action, COALESCE(user_id::text, chr(45)), COALESCE(host(client_ip), chr(45)), created_at FROM audit_logs ORDER BY created_at DESC LIMIT 40;\"'")
_, so, se = c.exec_command(cmd, timeout=30)
rows = so.read().decode(errors="replace").strip().splitlines()
print(se.read().decode(errors="replace"))
for r in rows:
    if "user.register" in r:
        print(r)
c.close()
