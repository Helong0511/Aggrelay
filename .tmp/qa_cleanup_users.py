import paramiko

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"
TENANT = "179c7136-1f63-46f4-95ec-521a7c56eb3d"
UIDS = ["a452ce0c-e651-41c2-a196-7a2127dd0f27", "d69700d5-d8f8-4594-8663-68a34f3bf978"]
NAMES = ["uiqamember95785", "uiqaviewer95785"]

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

sql = "DELETE FROM casbin_rule WHERE ptype='g' AND v0 IN ('%s');\n" % "','".join(UIDS)
sql += "DELETE FROM users WHERE tenant_id='%s' AND username IN ('%s');" % (TENANT, "','".join(NAMES))

sftp = c.open_sftp()
with sftp.open("/tmp/ui_qa_cleanup.sql", "w") as f:
    f.write(sql)
sftp.close()

cmd = ("sudo bash -c 'set -a; source /etc/aggrelay/aggrelay.env; set +a; "
       "PGPASSWORD=$AGGRELAY_DB_PASSWORD /usr/lib/postgresql/16/bin/psql -h 127.0.0.1 -U aggrelay_api -d aggrelay -f /tmp/ui_qa_cleanup.sql'")
_, so, se = c.exec_command(cmd, timeout=60)
print(so.read().decode(errors="replace").strip())
print(se.read().decode(errors="replace").strip())

_, so, _ = c.exec_command("sudo systemctl restart aggrelay-go && sleep 4 && sudo systemctl is-active aggrelay-go", timeout=60)
print("service:", so.read().decode(errors="replace").strip())
c.close()
