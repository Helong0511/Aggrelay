import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:140]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    if out: print(out[-1000:])
    if err: print("[stderr]", err[-200:])

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Verify nginx conf
run(c, "sudo cat /etc/nginx/sites-available/aggrelay", timeout=10)
# Test healthz directly
run(c, "curl -sS -H 'Host: yh-ad.com' http://127.0.0.1/healthz && echo ''", timeout=10)
run(c, "curl -sS -H 'Host: yh-ad.com' http://127.0.0.1/api/v1/auth/login -X POST -H 'Content-Type: application/json' -d '{\"tenant_id\":\"179c7136-1f63-46f4-95ec-521a7c56eb3d\",\"username\":\"admin\",\"password\":\"qQ0aZorkFaYCfYiNTSiS\"}'", timeout=10)

c.close()
