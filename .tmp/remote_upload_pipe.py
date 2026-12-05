import paramiko, sys, os, time

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"
CHUNK = 1024 * 1024  # 1 MiB per chunk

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

def upload_via_stdin(c, local_path, remote_path):
    """Upload file via exec_command pipe stdin -> cat > remote_path"""
    size = os.path.getsize(local_path)
    print(f"\nUploading {os.path.basename(local_path)} ({size/1024/1024:.1f} MiB)...", flush=True)
    t0 = time.time()
    
    cmd = f"cat > {remote_path}"
    _, so, se = c.exec_command(cmd)
    with open(local_path, "rb") as f:
        sent = 0
        while True:
            data = f.read(CHUNK)
            if not data:
                break
            so.channel.sendall(data)
            sent += len(data)
            pct = sent * 100 // size
            sys.stdout.write(f"\r  {pct}% ({sent/1024/1024:.0f}/{size/1024/1024:.0f} MiB)")
            sys.stdout.flush()
    so.channel.shutdown_write()
    ec = so.channel.recv_exit_status()
    elapsed = time.time() - t0
    print(f"\n  Done in {elapsed:.1f}s ({size/1024/1024/elapsed:.1f} MiB/s) exit={ec}", flush=True)
    return ec

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

binaries = [
    (r"E:\Aggrelay\.tmp\aggrelay-api", "/data/Aggrelay/bin/aggrelay-api"),
    (r"E:\Aggrelay\.tmp\aggrelay-migrate", "/data/Aggrelay/bin/aggrelay-migrate"),
    (r"E:\Aggrelay\.tmp\aggrelay-bootstrap", "/data/Aggrelay/bin/aggrelay-bootstrap"),
]

for local_path, remote_path in binaries:
    upload_via_stdin(c, local_path, remote_path)
    run(c, f"chmod 0755 {remote_path} && ls -lh {remote_path}", timeout=10)

# Verify systemd-analyze
run(c, "systemd-analyze verify /etc/systemd/system/aggrelay-go.service 2>&1; echo exit=$?", timeout=10)

c.close()
print("\n=== ALL DONE ===", flush=True)
