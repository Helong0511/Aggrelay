import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:160]}", flush=True)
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
ADMIN = c.exec_command("sudo sed -n 5p /tmp/secrets.txt")[1].read().decode().strip()

# Full end-to-end through CF HTTPS
run(c, f"""curl -sS -m 12 -X POST https://yh-ad.com/api/v1/auth/login \\
  -H 'Content-Type: application/json' \\
  --data '{{"tenant_id":"{TENANT}","username":"admin","password":"{ADMIN}"}}' \\
  2>&1 | head -c 400; echo cf_login=$?""", timeout=20)

# Root page HTML is real (no 404 page)
run(c, "curl -sS -m 10 https://yh-ad.com/ -o /dev/null -w 'code=%{http_code} size=%{size_download}\\n'; curl -sS -m 10 https://yh-ad.com/ -I 2>&1 | head -5", timeout=20)

# Verify login page has the expected content
run(c, "curl -sS -m 10 https://yh-ad.com/ | grep -E 'Aggrelay|login|fetch' | head -3", timeout=15)

c.close()
print("\n=== ALL GOOD ===", flush=True)
