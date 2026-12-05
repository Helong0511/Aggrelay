import paramiko, sys, os

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"
LOCAL_DIR = r"e:\Aggrelay-web"

def run(c, cmd, timeout=300):
    print(f"\n>>> {cmd[:140]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-1500:])
    if err: print("[stderr]", err[-300:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# 1. Upload ALL files (new utils + all rewritten views)
sftp = c.open_sftp()
all_files = [
    # New utils
    'src/utils/logger.js',
    'src/utils/api-helper.js',
    'src/utils/notify.js',
    # Rewritten
    'src/utils/request.js',
    'src/main.js',
    'src/stores/auth.js',
    'src/router/index.js',
    'src/App.vue',
    'src/assets/main.css',
    'src/layouts/MainLayout.vue',
    'src/views/Login.vue',
    'src/views/Dashboard.vue',
    'src/views/Files.vue',
    'src/views/Tasks.vue',
    'src/views/Notifications.vue',
    'src/views/Users.vue',
    'src/views/Permissions.vue',
]
for rel in all_files:
    local = os.path.join(LOCAL_DIR, rel.replace('/', os.sep))
    remote = '/tmp/aggrelay-web/' + rel
    d = os.path.dirname(remote)
    run(c, f"mkdir -p {d}", timeout=5)
    print(f"  upload {rel}", flush=True)
    try:
        sftp.put(local, remote)
    except Exception as e:
        print(f"  !! FAIL: {e}")
sftp.close()

# 2. Build — catch errors
_, out = run(c, "cd /tmp/aggrelay-web && npm run build 2>&1", timeout=180)
if "error" in out.lower() or "✓ built" not in out:
    print("\n*** BUILD FAILED ***\n")
    sys.exit(1)

# 3. Deploy
run(c, "sudo rm -rf /var/www/aggrelay/* && sudo cp -r /tmp/aggrelay-web/dist/* /var/www/aggrelay/ && sudo chown -R www-data:www-data /var/www/aggrelay && echo deployed", timeout=15)

# 4. Verify
run(c, "curl -fsS -m 10 https://yh-ad.com/healthz && echo '' && curl -sS -m 10 https://yh-ad.com/ -o /dev/null -w 'cf=%{http_code} size=%{size_download}\\n'", timeout=20)

c.close()
print("\n=== DEPLOYED ===", flush=True)
