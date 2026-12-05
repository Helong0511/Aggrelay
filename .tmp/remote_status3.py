import paramiko, sys

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"
c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

cmds = [
    "echo '=== Services ===' && for s in postgresql-16 redis pgbouncer nginx; do systemctl is-active $s.service; done",
    "echo '=== Ports ===' && ss -tlnp | grep -E '5432|6379|6432|8080|18080'",
    "echo '=== Binaries ===' && ls -lh /data/Aggrelay/bin/ 2>&1",
    "echo '=== Source ===' && ls -lh /tmp/aggrelay-src* 2>&1; ls /tmp/Aggrelay/cmd 2>&1",
    "echo '=== Go ===' && which go && go version",
    "echo '=== Config ===' && ls -la /etc/aggrelay/ && ls -la /etc/systemd/system/aggrelay-go.service",
    "echo '=== Disk ===' && df -h / /data 2>&1",
    "echo '=== Memory ===' && free -h",
]

for cmd in cmds:
    _, so, se = c.exec_command(cmd, timeout=10)
    print(so.read().decode(errors="replace").strip())

c.close()
print("\n=== DONE ===", flush=True)
