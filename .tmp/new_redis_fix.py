import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=120):
    print(f"\n>>> {cmd[:160]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-1500:])
    if err: print("[stderr]", err[-400:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Move ACL file to /etc/redis (readable by redis user)
run(c, """sudo bash -c '
mv /etc/aggrelay/redis-users.acl /etc/redis/aggrelay-users.acl
chown root:redis /etc/redis/aggrelay-users.acl
chmod 0640 /etc/redis/aggrelay-users.acl
sed -i "s|^aclfile.*|aclfile /etc/redis/aggrelay-users.acl|" /etc/redis/redis.conf
grep "^aclfile" /etc/redis/redis.conf
sysctl -w vm.overcommit_memory=1
grep -q "^vm.overcommit_memory" /etc/sysctl.conf && sed -i "s/^vm.overcommit_memory.*/vm.overcommit_memory=1/" /etc/sysctl.conf || echo "vm.overcommit_memory=1" >> /etc/sysctl.conf
echo acl_moved'""", timeout=15)

run(c, "sudo systemctl restart redis-server && sleep 1 && sudo systemctl is-active redis-server", timeout=60)

# Verify ACL auth works
run(c, """sudo bash -c 'RDS=$(grep AGGRELAY_REDIS_PASSWORD /etc/aggrelay/aggrelay.env | cut -d= -f2)
redis-cli --user aggrelay -a "$RDS" --no-auth-warning ping
redis-cli --user aggrelay -a "$RDS" --no-auth-warning set aggrelay:test ok
redis-cli --user aggrelay -a "$RDS" --no-auth-warning get aggrelay:test
redis-cli --user aggrelay -a "$RDS" --no-auth-warning del aggrelay:test
redis-cli ping 2>&1 | head -1'""", timeout=30)

c.close()
print("\n=== REDIS OK ===", flush=True)
