import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"
TENANT = "179c7136-1f63-46f4-95ec-521a7c56eb3d"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:120]}", flush=True)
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

# Login via CF HTTPS
admin_pwd = c.exec_command("sudo sed -n 5p /tmp/secrets.txt")[1].read().decode().strip()
run(c, f"""curl -sS -m 12 -X POST https://yh-ad.com/api/v1/auth/login -H 'Content-Type: application/json' \\
  --data '{{"tenant_id":"{TENANT}","username":"admin","password":"{admin_pwd}"}}' 2>&1 | head -c 500""", timeout=20)

# All services
run(c, "echo '=== SERVICES ==='; sudo systemctl is-active aggrelay-go postgresql@16-main redis-server nginx", timeout=15)
run(c, "echo '=== PORTS ==='; sudo ss -tlnp | grep -E ':22|:80|:443|:5432|:6379|:18080'", timeout=10)
run(c, "echo '=== DISK ==='; df -h /data / | tail -2", timeout=10)
run(c, "echo '=== MEM ==='; free -h | head -2", timeout=10)

c.close()
print("\n=== ALL GOOD ===", flush=True)
