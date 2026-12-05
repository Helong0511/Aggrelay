import paramiko, sys

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=60):
    print(f"\n>>> {cmd[:200]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-3000:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={ec}")
    return ec

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Bootstrap - first with longer timeout
run(c, "echo 'Admin@123456' | /data/Aggrelay/bin/aggrelay-bootstrap -config /etc/aggrelay/config.yaml -tenant 00000000-0000-0000-0000-000000000001 -username admin -password-stdin 2>&1; echo exit=$?", timeout=30)

# If that fails, try auto-generate tenant
run(c, "echo 'Admin@123456' | /data/Aggrelay/bin/aggrelay-bootstrap -config /etc/aggrelay/config.yaml -username admin -password-stdin 2>&1; echo exit2=$?", timeout=30)

# If need to create tenant first, check aggrelay-api has REST endpoints
run(c, "curl -s http://127.0.0.1:18080/ 2>&1 | head -5; echo root_exit=$?", timeout=5)
run(c, "curl -s http://127.0.0.1:18080/swagger 2>&1 | head -5; echo swagger_exit=$?", timeout=5)

# Test login endpoint
run(c, "curl -s -X POST http://127.0.0.1:18080/api/v1/auth/login -H 'Content-Type: application/json' -d '{\"username\":\"admin\",\"password\":\"Admin@123456\"}' 2>&1; echo login_exit=$?", timeout=5)

c.close()
print("\n=== DONE ===", flush=True)
