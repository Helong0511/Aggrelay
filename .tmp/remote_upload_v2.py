import paramiko, sys, os, time

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:140]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2000:])
    if err: print("[stderr]", err[-400:])
    print(f"exit={ec}")
    return ec

def upload_pipe(c, local_path, remote_path):
    size = os.path.getsize(local_path)
    print(f"\nUploading {os.path.basename(local_path)} ({size/1024/1024:.1f} MiB)...", flush=True)
    t0 = time.time()
    stdin, stdout, stderr = c.exec_command(f"cat > {remote_path}", timeout=120)
    sent = 0
    with open(local_path, "rb") as f:
        while True:
            data = f.read(64 * 1024)
            if not data: break
            stdin.write(data)
            sent += len(data)
            if sent % (1024*1024) < 65536:
                sys.stdout.write(f"\r  {sent*100//size}%")
                sys.stdout.flush()
    stdin.channel.shutdown_write()
    stdout.channel.recv_exit_status()
    print(f" Done in {time.time()-t0:.1f}s", flush=True)

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Upload v2 (no ldflags)
upload_pipe(c, r"E:\Aggrelay\.tmp\aggrelay-api-v2", "/data/Aggrelay/bin/aggrelay-api-v2")
run(c, "chmod 0755 /data/Aggrelay/bin/aggrelay-api-v2 && ls -lh /data/Aggrelay/bin/aggrelay-api-v2", timeout=5)

# Test run v2
run(c, "export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; cd /data/Aggrelay && timeout 5 /data/Aggrelay/bin/aggrelay-api-v2 -config /etc/aggrelay/config.yaml 2>&1; echo exit=$?", timeout=15)

c.close()
print("\n=== DONE ===", flush=True)
