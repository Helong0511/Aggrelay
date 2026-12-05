import paramiko, sys, os, time, base64

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"
CHUNK_B64 = 64 * 1024  # 64KB binary per chunk

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:140]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2000:])
    if err: print("[stderr]", err[-300:])
    print(f"exit={ec}")
    return ec

def upload_file(c, local_path, remote_path):
    """Reliable file upload via base64 chunks with reconnect"""
    size = os.path.getsize(local_path)
    print(f"\nUploading {os.path.basename(local_path)} ({size/1024/1024:.1f} MiB)...", flush=True)
    
    run(c, f"> {remote_path}", timeout=5)
    
    sent = 0
    chunk_num = 0
    with open(local_path, "rb") as f:
        while True:
            data = f.read(CHUNK_B64)
            if not data:
                break
            b64 = base64.b64encode(data).decode()
            cmd = f"echo '{b64}' | base64 -d >> {remote_path}"
            try:
                ec = run(c, cmd, timeout=10)
            except Exception as e:
                print(f"\n  reconnecting: {e}", flush=True)
                c.close()
                time.sleep(1)
                c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
                c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)
                ec = run(c, cmd, timeout=10)
            
            if ec != 0:
                print(f"  CHUNK {chunk_num} FAILED!")
                return False
            sent += len(data)
            chunk_num += 1
            if chunk_num % 50 == 0:
                elapsed = time.time() - (start_t := getattr(upload_file, 't0', time.time()))
                pct = sent * 100 // size
                rate = sent / 1024 / 1024 / elapsed if elapsed > 0 else 0
                sys.stdout.write(f"\r  chunk {chunk_num} {pct}% {rate:.1f} MiB/s")
                sys.stdout.flush()
    return True

# Step 1: Install Go on server
c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

run(c, "dnf -y install golang 2>&1 | tail -5", timeout=120)
run(c, "go version 2>&1", timeout=10)

# Step 2: Upload source tarball (we'll create it locally first via WSL)
# Already have .tar.gz from before? No, let's create it now.
run(c, "mkdir -p /tmp/aggrelay-src && rm -rf /tmp/aggrelay-src/*", timeout=5)

c.close()
print("\n=== Go installed, ready for source upload ===", flush=True)
