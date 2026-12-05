import paramiko, sys, os, time

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:120]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-1500:])
    if err: print("[stderr]", err[-200:])
    print(f"exit={ec}")
    return ec

def upload_stdin(c, local_path, remote_path):
    """Upload via SSH stdin pipe (cat > file)"""
    size = os.path.getsize(local_path)
    print(f"\nUploading {os.path.basename(local_path)} ({size/1024/1024:.1f} MiB)...", flush=True)
    t0 = time.time()
    
    stdin, stdout, stderr = c.exec_command(f"cat > {remote_path}", timeout=120)
    
    sent = 0
    with open(local_path, "rb") as f:
        while True:
            data = f.read(64 * 1024)
            if not data:
                break
            stdin.write(data)
            sent += len(data)
            if sent % (1024 * 1024) < 65536:
                elapsed = time.time() - t0
                pct = sent * 100 // size
                rate = sent / 1024 / 1024 / elapsed if elapsed > 0 else 0
                sys.stdout.write(f"\r  {pct}% ({sent/1024/1024:.0f}/{size/1024/1024:.0f} MiB) {rate:.1f} MiB/s")
                sys.stdout.flush()
    
    stdin.channel.shutdown_write()
    ec = stdout.channel.recv_exit_status()
    elapsed = time.time() - t0
    print(f"\n  Done in {elapsed:.1f}s exit={ec}", flush=True)
    return ec == 0

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Upload missing binaries
uploads = [
    (r"E:\Aggrelay\.tmp\aggrelay-migrate", "/data/Aggrelay/bin/aggrelay-migrate"),
    (r"E:\Aggrelay\.tmp\aggrelay-bootstrap", "/data/Aggrelay/bin/aggrelay-bootstrap"),
]

for local_path, remote_path in uploads:
    if not upload_stdin(c, local_path, remote_path):
        print(f"FAILED {remote_path}")
        c.close()
        sys.exit(1)
    run(c, f"chmod 0755 {remote_path} && ls -lh {remote_path}", timeout=5)

# Verify all binaries
run(c, "ls -lh /data/Aggrelay/bin/aggrelay-*", timeout=5)
run(c, "file /data/Aggrelay/bin/aggrelay-*", timeout=5)

c.close()
print("\n=== ALL BINARIES UPLOADED ===", flush=True)
