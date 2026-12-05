import paramiko, sys, os

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
print("Connecting...", flush=True)
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)
print("Connected!", flush=True)

sftp = c.open_sftp()
print("SFTP session opened.", flush=True)

# Try listing remote directory
try:
    files = sftp.listdir("/tmp")
    print(f"/tmp has {len(files)} entries", flush=True)
except Exception as e:
    print(f"listdir failed: {e}", flush=True)

# Try putting a tiny file
with open("E:\\Aggrelay\\.tmp\\test_upload.txt", "w") as f:
    f.write("hello world test\n")

try:
    sftp.put("E:\\Aggrelay\\.tmp\\test_upload.txt", "/tmp/test_upload.txt")
    print("Tiny file uploaded OK", flush=True)
except Exception as e:
    print(f"Tiny file upload failed: {e}", flush=True)

# Now try the 12MB tarball
local_tar = r"E:\Aggrelay\.tmp\aggrelay-src.tar.gz"
size = os.path.getsize(local_tar)
print(f"Uploading source tarball ({size/1024/1024:.1f} MiB)...", flush=True)

try:
    def cb(x, t):
        if x % (1024*1024) < 65536:
            print(f"  {x*100//t}%", end="\r", flush=True)
    sftp.put(local_tar, "/tmp/aggrelay-src.tar.gz", callback=cb)
    print("\nSource tarball uploaded OK!", flush=True)
except Exception as e:
    print(f"\nSource tarball upload failed: {e}", flush=True)

sftp.close()
c.close()
print("\n=== DONE ===", flush=True)
