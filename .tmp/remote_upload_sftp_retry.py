import paramiko, sys, os, time, base64

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"
CHUNK_B64 = 64 * 1024  # 64KB binary per chunk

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

def upload_sftp_retry(local_path, remote_path, max_retries=5):
    """Upload via SFTP with retry on connection reset"""
    size = os.path.getsize(local_path)
    print(f"\nUploading {os.path.basename(local_path)} ({size/1024/1024:.1f} MiB)...", flush=True)
    
    for attempt in range(max_retries):
        try:
            t0 = time.time()
            c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
            c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)
            sftp = c.open_sftp()
            
            def progress(transferred, total):
                if transferred % (1024*1024) < 65536:  # every ~1MB
                    pct = transferred * 100 // total
                    elapsed = time.time() - t0
                    rate = transferred / 1024 / 1024 / elapsed if elapsed > 0 else 0
                    sys.stdout.write(f"\r  attempt {attempt+1} {pct}% ({transferred/1024/1024:.0f}/{total/1024/1024:.0f} MiB) {rate:.1f} MiB/s")
                    sys.stdout.flush()
            
            sftp.put(local_path, remote_path, callback=progress)
            elapsed = time.time() - t0
            print(f"\n  Done in {elapsed:.1f}s", flush=True)
            sftp.close()
            c.close()
            return True
        except Exception as e:
            print(f"\n  attempt {attempt+1} failed: {e}", flush=True)
            try:
                sftp.close(); c.close()
            except: pass
            time.sleep(2)
    
    return False

binaries = [
    (r"E:\Aggrelay\.tmp\aggrelay-api", "/data/Aggrelay/bin/aggrelay-api"),
    (r"E:\Aggrelay\.tmp\aggrelay-migrate", "/data/Aggrelay/bin/aggrelay-migrate"),
    (r"E:\Aggrelay\.tmp\aggrelay-bootstrap", "/data/Aggrelay/bin/aggrelay-bootstrap"),
]

for local_path, remote_path in binaries:
    if not upload_sftp_retry(local_path, remote_path):
        print(f"FAILED {local_path}")
        sys.exit(1)
    
    # Set perms via fresh connection
    c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)
    run(c, f"chmod 0755 {remote_path} && ls -lh {remote_path}", timeout=10)
    c.close()

# Final verify
c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)
run(c, "systemd-analyze verify /etc/systemd/system/aggrelay-go.service 2>&1; echo exit=$?", timeout=10)
c.close()
print("\n=== ALL DONE ===", flush=True)
