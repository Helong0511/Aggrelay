# -*- coding: utf-8 -*-
import paramiko, json

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"
c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

def sh(cmd):
    _, so, se = c.exec_command(cmd, timeout=30)
    return so.read().decode(errors="replace").strip(), se.read().decode(errors="replace").strip()

out, _ = sh("sudo md5sum /data/Aggrelay/bin/aggrelay-go /tmp/aggrelay-go-new 2>/dev/null; "
            "sudo systemctl show aggrelay-go -p ExecMainStartTimestamp -p ExecMainStartPID")
print(out)

tok = json.loads(sh("curl -sS -m 10 http://127.0.0.1:18080/api/v1/auth/login "
                    "-H 'Content-Type: application/json' "
                    "--data '{\"username\":\"admin\",\"password\":\"qQ0aZorkFaYCfYiNTSiS\"}'")[0])["token"]

tests = [
    ("files bad status", "curl -sS -m 10 -H 'Authorization: Bearer %s' 'http://127.0.0.1:18080/api/v1/files?status=bogus' -w '|%%{http_code}'" % tok),
    ("tasks long q", "curl -sS -m 10 -H 'Authorization: Bearer %s' 'http://127.0.0.1:18080/api/v1/tasks?q=%s' -w '|%%{http_code}'" % (tok, "x"*201)),
    ("registrations page", "curl -sS -m 10 -H 'Authorization: Bearer %s' 'http://127.0.0.1:18080/api/v1/registrations?status=pending&limit=2' -w '|%%{http_code}'" % tok),
    ("notifications unread", "curl -sS -m 10 -H 'Authorization: Bearer %s' 'http://127.0.0.1:18080/api/v1/notifications?status=unread&limit=3' -w '|%%{http_code}'" % tok),
    ("users cursor", "curl -sS -m 10 -H 'Authorization: Bearer %s' 'http://127.0.0.1:18080/api/v1/users?limit=1' -w '|%%{http_code}'" % tok),
]
for name, cmd in tests:
    out, err = sh(cmd)
    print(f"{name}: {out[:160]}{' ERR:'+err[:80] if err else ''}")
c.close()
