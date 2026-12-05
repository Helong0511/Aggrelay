import paramiko, sys, os, time

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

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

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)
sftp = c.open_sftp()

binaries = [
    (r"\\wsl.localhost\Ubuntu-24.04\tmp\aggrelay-api", "/data/Aggrelay/bin/aggrelay-api"),
    (r"\\wsl.localhost\Ubuntu-24.04\tmp\aggrelay-migrate", "/data/Aggrelay/bin/aggrelay-migrate"),
    (r"\\wsl.localhost\Ubuntu-24.04\tmp\aggrelay-bootstrap", "/data/Aggrelay/bin/aggrelay-bootstrap"),
]

for local_path, remote_path in binaries:
    try:
        size = os.path.getsize(local_path)
        print(f"\nUploading {local_path} ({size/1024/1024:.1f} MiB) -> {remote_path}")
        # Create empty remote file first (SFTP can overwrite if exists)
        try:
            sftp.stat(remote_path)
        except IOError:
            sftp.file(remote_path, "w").close()
        sftp.put(local_path, remote_path)
        run(c, f"chmod 0755 {remote_path} && ls -lh {remote_path}", timeout=10)
    except Exception as e:
        print(f"  FAIL: {e}")
        sys.exit(1)

# Verify systemd-analyze now
run(c, "systemd-analyze verify /etc/systemd/system/aggrelay-go.service 2>&1; echo verify_exit=$?", timeout=10)

sftp.close()
c.close()
print("\n=== ALL UPLOADED ===")
