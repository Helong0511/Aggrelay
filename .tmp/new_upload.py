import paramiko, sys, time, os

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"
TARBALL = r"e:\Aggrelay\.tmp\aggrelay-src.tar.gz"

def run(c, cmd, timeout=120):
    print(f"\n>>> {cmd[:150]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-1500:])
    if err: print("[stderr]", err[-400:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# 1. aggrelay system user + dirs
run(c, "sudo useradd --system --home /data/Aggrelay --shell /usr/sbin/nologin aggrelay 2>&1 || echo user_exists", timeout=15)
run(c, "sudo mkdir -p /data/Aggrelay/{bin,files,backups,logs} /etc/aggrelay /var/log/aggrelay && sudo chown -R aggrelay:aggrelay /data/Aggrelay /var/log/aggrelay && sudo chown root:aggrelay /etc/aggrelay && sudo chmod 0750 /etc/aggrelay && ls -la /data/Aggrelay", timeout=15)

# 2. Upload tarball via SFTP with retry
size = os.path.getsize(TARBALL)
print(f"\nlocal tarball size: {size}", flush=True)
ok = False
for attempt in range(3):
    try:
        sftp = c.open_sftp()
        sftp.put(TARBALL, "/tmp/aggrelay-src.tar.gz")
        st = sftp.stat("/tmp/aggrelay-src.tar.gz")
        print(f"uploaded: {st.st_size}", flush=True)
        sftp.close()
        if st.st_size == size:
            ok = True
            break
    except Exception as e:
        print(f"attempt {attempt+1} failed: {type(e).__name__}: {e}", flush=True)
        time.sleep(3)

run(c, "sha256sum /tmp/aggrelay-src.tar.gz", timeout=15)

# 3. Extract
run(c, "sudo rm -rf /opt/Aggrelay && sudo mkdir -p /opt/Aggrelay && sudo tar -xzf /tmp/aggrelay-src.tar.gz -C /opt/Aggrelay && sudo ls /opt/Aggrelay | head -20", timeout=60)
run(c, "ls /opt/Aggrelay/deploy/migrations 2>&1 | head -15", timeout=15)

c.close()
print("\n=== UPLOAD DONE ===", flush=True)
