import paramiko, sys, time

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"
TENANT = "179c7136-1f63-46f4-95ec-521a7c56eb3d"

def run(c, cmd, timeout=300):
    print(f"\n>>> {cmd[:160]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2500:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Bootstrap admin with env sourced
run(c, f"""sudo bash -c '
set -a; source /etc/aggrelay/aggrelay.env; set +a
ADMINPWD=$(sed -n 5p /tmp/secrets.txt)
echo "$ADMINPWD" | /data/Aggrelay/bin/aggrelay-bootstrap -config /etc/aggrelay/config.yaml -tenant {TENANT} -username admin -password-stdin
echo bootstrap_exit=$?'""", timeout=60)

# Local chain: nginx 80 -> api 18080
run(c, "curl -fsS -m 5 -H 'Host: yh-ad.com' http://127.0.0.1/healthz 2>&1; echo via_nginx=$?", timeout=20)
run(c, "curl -fsS -m 5 http://127.0.0.1:18080/healthz 2>&1; echo direct=$?", timeout=20)

# Login test through local chain
run(c, """curl -sS -m 8 -X POST -H 'Host: yh-ad.com' -H 'Content-Type: application/json' \\
  --data '{"tenant_id":"%s","username":"admin","password":"'"$(sudo sed -n 5p /tmp/secrets.txt)"'"}' \\
  http://127.0.0.1/api/v1/auth/login 2>&1 | head -c 300; echo login_exit=$?""" % TENANT, timeout=30)

# Secrets summary for the user (server-side only values)
run(c, """sudo bash -c '
echo "--- ADMIN PASSWORD ---"; sed -n 5p /tmp/secrets.txt
echo "--- SECRET FILE LOCATIONS ---"
ls -l /etc/aggrelay/aggrelay.env /etc/redis/aggrelay-users.acl /tmp/secrets.txt'""", timeout=15)

c.close()
print("\n=== BOOTSTRAP DONE ===", flush=True)
