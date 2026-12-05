import paramiko, sys, os, time, base64

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"
CHUNK = 64 * 1024  # 64KB per base64 chunk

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

# Use one persistent connection, very small chunks to avoid pipe issues
c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

local_tar = r"E:\Aggrelay\.tmp\aggrelay-src.tar.gz"
remote_tar = "/tmp/aggrelay-src.tar.gz"
size = os.path.getsize(local_tar)

# Truncate remote file
run(c, f"> {remote_tar}", timeout=5)

print(f"\nUploading source tarball ({size/1024/1024:.1f} MiB)...", flush=True)
t0 = time.time()

with open(local_tar, "rb") as f:
    chunk_num = 0
    while True:
        data = f.read(CHUNK)
        if not data:
            break
        b64 = base64.b64encode(data).decode()
        cmd = f"echo '{b64}' | base64 -d >> {remote_tar}"
        try:
            _, so, _ = c.exec_command(cmd, timeout=10)
            so.channel.recv_exit_status()
        except Exception as e:
            print(f"\n  err: {e}, reconnecting...", flush=True)
            c.close()
            time.sleep(1)
            c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
            c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)
            _, so, _ = c.exec_command(cmd, timeout=10)
            so.channel.recv_exit_status()
        
        chunk_num += 1
        if chunk_num % 50 == 0:
            elapsed = time.time() - t0
            sent = chunk_num * CHUNK
            pct = min(sent * 100 // size, 100)
            rate = sent / 1024 / 1024 / elapsed if elapsed > 0 else 0
            sys.stdout.write(f"\r  {pct}% ({sent/1024:.0f}/{size/1024:.0f} KiB) {rate:.1f} MiB/s")
            sys.stdout.flush()

elapsed = time.time() - t0
print(f"\n  Done in {elapsed:.1f}s", flush=True)

# Extract and verify
run(c, "cd /tmp && tar xzf aggrelay-src.tar.gz && ls -la /tmp/Aggrelay/ | head -10", timeout=15)
run(c, "cd /tmp/Aggrelay && ls cmd/ && cat go.mod | head -5", timeout=10)

c.close()
print("\n=== SOURCE UPLOADED ===", flush=True)
