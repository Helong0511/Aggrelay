import paramiko, sys, os, time

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

# Use larger socket timeout
c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=60, banner_timeout=60)
sftp = c.open_sftp()
# Set socket timeout on channel
sftp.get_channel().settimeout(300)

binaries = [
    (r"E:\Aggrelay\.tmp\aggrelay-api", "/data/Aggrelay/bin/aggrelay-api"),
    (r"E:\Aggrelay\.tmp\aggrelay-migrate", "/data/Aggrelay/bin/aggrelay-migrate"),
    (r"E:\Aggrelay\.tmp\aggrelay-bootstrap", "/data/Aggrelay/bin/aggrelay-bootstrap"),
]

def progress(transferred, total):
    pct = transferred * 100 // total
    sys.stdout.write(f"\r  {pct}% ({transferred/1024/1024:.0f}/{total/1024/1024:.0f} MiB)")
    sys.stdout.flush()

for local_path, remote_path in binaries:
    size = os.path.getsize(local_path)
    print(f"\nUploading {os.path.basename(local_path)} ({size/1024/1024:.1f} MiB)...", flush=True)
    t0 = time.time()
    sftp.put(local_path, remote_path, callback=progress)
    elapsed = time.time() - t0
    print(f"\n  Done in {elapsed:.1f}s ({size/1024/1024/elapsed:.1f} MiB/s)", flush=True)
    
    _, so, _ = c.exec_command(f"chmod 0755 {remote_path} && ls -lh {remote_path}")
    print(so.read().decode(errors="replace").strip(), flush=True)

# Verify
_, so, _ = c.exec_command("systemd-analyze verify /etc/systemd/system/aggrelay-go.service 2>&1; echo verify_exit=$?")
print(f"\n{so.read().decode(errors='replace').strip()}", flush=True)

sftp.close()
c.close()
print("\n=== ALL DONE ===", flush=True)
