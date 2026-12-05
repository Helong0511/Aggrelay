import paramiko, sys

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:160]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2000:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={ec}")
    return ec

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Find go-redis commands.go and show lines around 786
run(c, "sed -n '780,820p' /root/go/pkg/mod/github.com/redis/go-redis/v9@v9.24.0/commands.go 2>&1", timeout=5)

# Also check go.mod for exact versions
run(c, "cd /tmp/Aggrelay && grep -E 'redis|go-redis|zeromicro' go.mod go.sum | head -20", timeout=5)

# Search for who calls ShutdownSave
run(c, "grep -rn 'ShutdownSave\\|Shutdown(' /root/go/pkg/mod/github.com/redis/go-redis/v9@v9.24.0/*.go 2>&1 | head -20", timeout=5)

# Check if there's an init() in go-zero that calls redis
run(c, "grep -rn 'func init()' /root/go/pkg/mod/github.com/zeromicro/go-zero@*/core/stores/redis/ 2>&1 | head -10", timeout=5)
run(c, "find /root/go/pkg/mod/github.com/zeromicro/go-zero@*/ -name '*.go' -exec grep -l 'redis.*init\\|init.*redis' {} \\; 2>&1 | head -5", timeout=10)

# Most importantly - let's check if there's a go-zero redis store being used somewhere
run(c, "grep -rn 'stores/redis\\|redis.New' /tmp/Aggrelay --include='*.go' 2>&1 | head -10", timeout=5)

c.close()
print("\n=== DONE ===", flush=True)
