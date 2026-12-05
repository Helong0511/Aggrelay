import paramiko, sys, os, time, base64

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"
CHUNK_B64 = 512 * 1024  # 512KB binary -> ~680KB base64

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

def upload_chunked(c, local_path, remote_path):
    """Upload via base64 chunks to avoid SSH stdin issues"""
    size = os.path.getsize(local_path)
    print(f"\nUploading {os.path.basename(local_path)} ({size/1024/1024:.1f} MiB)...", flush=True)
    t0 = time.time()
    
    # Create/truncate remote file
    run(c, f"> {remote_path}", timeout=5)
    
    sent = 0
    chunk_num = 0
    with open(local_path, "rb") as f:
        while True:
            data = f.read(CHUNK_B64)
            if not data:
                break
            b64 = base64.b64encode(data).decode()
            # Write chunk via base64 -d >> remote_path
            # Use echo with single quotes to avoid shell expansion
            # But base64 can contain + / = which are safe in single quotes
            cmd = f"echo '{b64}' | base64 -d >> {remote_path}"
            ec = run(c, cmd, timeout=15)
            if ec != 0:
                print(f"  CHUNK {chunk_num} FAILED!")
                return False
            sent += len(data)
            chunk_num += 1
            if chunk_num % 20 == 0:
                elapsed = time.time() - t0
                pct = sent * 100 // size
                rate = sent / 1024 / 1024 / elapsed if elapsed > 0 else 0
                sys.stdout.write(f"\r  chunk {chunk_num} {pct}% ({sent/1024/1024:.0f}/{size/1024/1024:.0f} MiB) {rate:.1f} MiB/s")
                sys.stdout.flush()
    
    elapsed = time.time() - t0
    print(f"\n  Done in {elapsed:.1f}s", flush=True)
    return True

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

binaries = [
    (r"E:\Aggrelay\.tmp\aggrelay-api", "/data/Aggrelay/bin/aggrelay-api"),
    (r"E:\Aggrelay\.tmp\aggrelay-migrate", "/data/Aggrelay/bin/aggrelay-migrate"),
    (r"E:\Aggrelay\.tmp\aggrelay-bootstrap", "/data/Aggrelay/bin/aggrelay-bootstrap"),
]

for local_path, remote_path in binaries:
    ok = upload_chunked(c, local_path, remote_path)
    if not ok:
        print(f"FAILED {local_path}")
        c.close()
        sys.exit(1)
    run(c, f"chmod 0755 {remote_path} && ls -lh {remote_path}", timeout=10)

c.close()
print("\n=== ALL DONE ===", flush=True)
