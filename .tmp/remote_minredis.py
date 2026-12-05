import paramiko, sys

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:160]}")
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

# Compile minimal Redis test
run(c, "cd /tmp && cat > test_redis.go << 'EOF'\npackage main\n\nimport (\n\t\"context\"\n\t\"fmt\"\n\t\"os\"\n\t\"time\"\n\n\t\"github.com/redis/go-redis/v9\"\n)\n\nfunc main() {\n\tfmt.Println(\"Starting...\")\n\tclient := redis.NewClient(&redis.Options{\n\t\tAddr:     \"127.0.0.1:6379\",\n\t\tUsername: \"aggrelay\",\n\t\tPassword: \"REPLACE_WITH_REDIS_PASSWORD\",\n\t})\n\tctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)\n\tdefer cancel()\n\tresult := client.Ping(ctx)\n\tfmt.Printf(\"Ping: %v err: %v\\n\", result.Val(), result.Err())\n\tfmt.Println(\"Done!\")\n\tos.Exit(0)\n}\nEOF\n", timeout=5)
run(c, "cd /tmp && GOMAXPROCS=1 go build -o test_redis test_redis.go 2>&1", timeout=300)
run(c, "ls -lh /tmp/test_redis && timeout 5 /tmp/test_redis 2>&1; echo exit=$?", timeout=10)

# Also test aggrelay-api with NO Redis by temporarily removing cache code path
# First check if there's a simpler issue - maybe ldflags strip things?
run(c, "cd /tmp/Aggrelay && GOMAXPROCS=1 CGO_ENABLED=0 go build -o /tmp/api_not_stripped ./cmd/aggrelay-api 2>&1; ls -lh /tmp/api_not_stripped", timeout=600)

c.close()
print("\n=== DONE ===", flush=True)
