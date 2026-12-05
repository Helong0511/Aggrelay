import paramiko, sys

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:160]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2000:])
    if err: print("[stderr]", err[-300:])
    print(f"exit={ec}")
    return ec

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# strace the api
run(c, "cd /data/Aggrelay && export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; strace -o /tmp/strace.log -f -e trace=memory,openat,mmap,mprotect,munmap timeout 3 /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml 2>&1; echo strace_exit=$?", timeout=15)
run(c, "tail -30 /tmp/strace.log 2>&1", timeout=5)
run(c, "wc -l /tmp/strace.log; grep -c 'SIGSEGV\\|sigaction\\|kill\\|tgkill' /tmp/strace.log", timeout=5)

# Also try: compile aggrelay-api with -gcflags=all=-l to disable inlining
run(c, "cd /tmp/Aggrelay && GOGC=5 GOMAXPROCS=1 CGO_ENABLED=0 go build -gcflags='all=-l' -o /tmp/api_noinline ./cmd/aggrelay-api 2>&1; ls -lh /tmp/api_noinline 2>&1", timeout=600)

c.close()
print("\n=== DONE ===", flush=True)
