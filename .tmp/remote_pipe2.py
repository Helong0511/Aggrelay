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

local_tar = r"E:\Aggrelay\.tmp\aggrelay-src.tar.gz"
remote_tar = "/tmp/aggrelay-src.tar.gz"
size = os.path.getsize(local_tar)

print(f"\nUploading {size/1024/1024:.1f} MiB via SSH stdin pipe...", flush=True)
t0 = time.time()

# Open exec_command for cat > file, then write raw binary via stdin
cmd = f"cat > {remote_tar}"
stdin, stdout, stderr = c.exec_command(cmd, timeout=120)

sent = 0
with open(local_tar, "rb") as f:
    while True:
        data = f.read(64 * 1024)  # 64KB per write
        if not data:
            break
        stdin.write(data)
        sent += len(data)
        if sent % (1024 * 1024) < 65536:
            elapsed = time.time() - t0
            pct = sent * 100 // size
            rate = sent / 1024 / 1024 / elapsed if elapsed > 0 else 0
            sys.stdout.write(f"\r  {pct}% ({sent/1024/1024:.1f}/{size/1024/1024:.1f} MiB) {rate:.1f} MiB/s")
            sys.stdout.flush()

# Close stdin to signal EOF, then wait for cat to finish
stdin.channel.shutdown_write()
ec = stdout.channel.recv_exit_status()
elapsed = time.time() - t0
print(f"\n  Done in {elapsed:.1f}s exit={ec}", flush=True)

# Extract
run(c, "cd /tmp && tar tzf aggrelay-src.tar.gz | head -10", timeout=10)
run(c, "cd /tmp && tar xzf aggrelay-src.tar.gz && ls /tmp/Aggrelay/cmd/", timeout=15)

c.close()
print("\n=== ALL DONE ===", flush=True)
