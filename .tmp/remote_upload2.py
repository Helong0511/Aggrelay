import paramiko, sys, os

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"
c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)
sftp = c.open_sftp()

binaries = [
    (r"E:\Aggrelay\.tmp\aggrelay-api", "/data/Aggrelay/bin/aggrelay-api"),
    (r"E:\Aggrelay\.tmp\aggrelay-migrate", "/data/Aggrelay/bin/aggrelay-migrate"),
    (r"E:\Aggrelay\.tmp\aggrelay-bootstrap", "/data/Aggrelay/bin/aggrelay-bootstrap"),
]

for local_path, remote_path in binaries:
    try:
        size = os.path.getsize(local_path)
        print(f"\nUploading {os.path.basename(local_path)} ({size/1024/1024:.1f} MiB) ...", flush=True)
        sftp.put(local_path, remote_path)
        print(f"  -> OK, setting perms", flush=True)
        _, so, _ = c.exec_command(f"chmod 0755 {remote_path} && ls -lh {remote_path}")
        print(so.read().decode(errors="replace").strip(), flush=True)
    except Exception as e:
        print(f"  FAIL: {e}", flush=True)
        sys.exit(1)

# Verify systemd-analyze
_, so, _ = c.exec_command("systemd-analyze verify /etc/systemd/system/aggrelay-go.service 2>&1; echo exit=$?")
print(f"\n{so.read().decode(errors='replace').strip()}", flush=True)

sftp.close()
c.close()
print("\n=== DONE ===", flush=True)
