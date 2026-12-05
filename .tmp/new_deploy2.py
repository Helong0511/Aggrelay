import paramiko, sys, os, hashlib

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"
LOCAL_DIR = r"e:\Aggrelay-web"

def run(c, cmd, timeout=300, quiet=False):
    if not quiet: print(f"\n>>> {cmd[:140]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out and not quiet: print(out[-1500:])
    if err and not quiet: print("[stderr]", err[-400:])
    if not quiet: print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

files = [
    'src/composables/useList.js',
    'src/views/NotFound.vue',
    'src/layouts/MainLayout.vue',
    'src/router/index.js',
]

sftp = c.open_sftp()
for rel in files:
    local = os.path.join(LOCAL_DIR, rel.replace('/', os.sep))
    remote = '/tmp/aggrelay-web/' + rel
    d = os.path.dirname(remote)
    run(c, f"mkdir -p {d}", timeout=5, quiet=True)
    sftp.put(local, remote)
    print(f"  uploaded {rel}", flush=True)
sftp.close()

# Build
ec, out = run(c, "cd /tmp/aggrelay-web && npm run build 2>&1", timeout=180)
if "✓ built" not in out:
    print("\n*** BUILD FAILED ***\n")
    print(out[-3000:])
    c.close(); sys.exit(1)

# Deploy
run(c, "sudo rm -rf /var/www/aggrelay/* && sudo cp -r /tmp/aggrelay-web/dist/* /var/www/aggrelay/ && sudo chown -R www-data:www-data /var/www/aggrelay && echo deployed", timeout=20)

# Verify (304-free)
run(c, "curl -fsS -m 10 https://yh-ad.com/healthz; echo; curl -sS -m 10 https://yh-ad.com/nonexistent-page -o /dev/null -w '404page=%{http_code}\\n'", timeout=20)

c.close()
print("\n=== DONE ===", flush=True)
