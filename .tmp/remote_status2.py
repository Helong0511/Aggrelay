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

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Check current state
run(c, "ls -lh /tmp/aggrelay-src.tar.gz 2>&1", timeout=5)
run(c, "ls -la /tmp/Aggrelay/ 2>&1 | head -5", timeout=5)
run(c, "ls -lh /data/Aggrelay/bin/aggrelay-* 2>&1", timeout=5)

# Try SFTP upload of source tarball
local_tar = r"E:\Aggrelay\.tmp\aggrelay-src.tar.gz"
size = os.path.getsize(local_tar)
print(f"\nSFTP uploading source ({size/1024/1024:.1f} MiB)...", flush=True)

try:
    sftp = c.open_sftp()
    t0 = time.time()
    
    def progress(x, total):
        pct = x * 100 // total
        sys.stdout.write(f"\r  {pct}% ({x/1024/1024:.1f}/{total/1024/1024:.1f} MiB)")
        sys.stdout.flush()
    
    sftp.put(local_tar, "/tmp/aggrelay-src.tar.gz", callback=progress)
    elapsed = time.time() - t0
    print(f"\n  Done in {elapsed:.1f}s", flush=True)
    sftp.close()
    
    # Extract
    run(c, "cd /tmp && tar xzf aggrelay-src.tar.gz && ls /tmp/Aggrelay/cmd/", timeout=15)
except Exception as e:
    print(f"\nSFTP failed: {e}", flush=True)
    
    # Fallback: check if tarball already partially uploaded
    run(c, "ls -lh /tmp/aggrelay-src.tar.gz 2>&1", timeout=5)

c.close()
print("\n=== DONE ===", flush=True)
