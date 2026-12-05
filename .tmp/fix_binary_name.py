# -*- coding: utf-8 -*-
import paramiko, json

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"
c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

def sh(cmd, t=120):
    _, so, se = c.exec_command(cmd, timeout=t)
    return so.read().decode(errors="replace").strip(), se.read().decode(errors="replace").strip()

out, err = sh("sudo systemctl stop aggrelay-go && "
              "sudo cp /tmp/aggrelay-go-new /data/Aggrelay/bin/aggrelay-api && "
              "sudo chown root:aggrelay /data/Aggrelay/bin/aggrelay-api && "
              "sudo chmod 0755 /data/Aggrelay/bin/aggrelay-api && "
              "sudo systemctl start aggrelay-go && sleep 4 && sudo systemctl is-active aggrelay-go")
print("restart:", out, err[:200])

tok = json.loads(sh("curl -sS -m 10 http://127.0.0.1:18080/api/v1/auth/login "
                    "-H 'Content-Type: application/json' "
                    "--data '{\"username\":\"admin\",\"password\":\"qQ0aZorkFaYCfYiNTSiS\"}'")[0])["token"]

tests = [
    ("files bad status(400)", "curl -sS -m 10 -H 'Authorization: Bearer %s' 'http://127.0.0.1:18080/api/v1/files?status=bogus' -w '|%%{http_code}'" % tok),
    ("files deleted(200)", "curl -sS -m 10 -H 'Authorization: Bearer %s' 'http://127.0.0.1:18080/api/v1/files?status=deleted&limit=3' -w '|%%{http_code}'" % tok),
    ("tasks long q(400)", "curl -sS -m 10 -H 'Authorization: Bearer %s' 'http://127.0.0.1:18080/api/v1/tasks?q=%s' -w '|%%{http_code}'" % (tok, "x"*201)),
    ("tasks q(200)", "curl -sS -m 10 -H 'Authorization: Bearer %s' 'http://127.0.0.1:18080/api/v1/tasks?q=deploy' -w '|%%{http_code}'" % tok),
    ("users q(200)", "curl -sS -m 10 -H 'Authorization: Bearer %s' 'http://127.0.0.1:18080/api/v1/users?q=admin&limit=3' -w '|%%{http_code}'" % tok),
    ("regs cursor(200)", "curl -sS -m 10 -H 'Authorization: Bearer %s' 'http://127.0.0.1:18080/api/v1/registrations?status=pending&limit=2' -w '|%%{http_code}'" % tok),
    ("notifs unread(200)", "curl -sS -m 10 -H 'Authorization: Bearer %s' 'http://127.0.0.1:18080/api/v1/notifications?status=unread&limit=3' -w '|%%{http_code}'" % tok),
]
for name, cmd in tests:
    out, err = sh(cmd)
    print(f"{name}: {out[:200]}")
c.close()
