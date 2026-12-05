import paramiko, sys, os

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"
LOCAL_DIR = r"e:\Aggrelay-web"

def run(c, cmd, timeout=300):
    print(f"\n>>> {cmd[:140]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2000:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# 1. Re-upload App.vue
sftp = c.open_sftp()
sftp.put(os.path.join(LOCAL_DIR, 'src', 'App.vue').replace('\\', '/'), '/tmp/aggrelay-web/src/App.vue')
sftp.close()

# 2. Rebuild
run(c, "cd /tmp/aggrelay-web && npm run build 2>&1 | tail -15", timeout=120)

# 3. Deploy
run(c, "sudo rm -rf /var/www/aggrelay/* && sudo cp -r /tmp/aggrelay-web/dist/* /var/www/aggrelay/ && sudo chown -R www-data:www-data /var/www/aggrelay && echo deployed", timeout=15)

# 4. Verify
run(c, "curl -sS -m 8 -H 'Host: yh-ad.com' -o /dev/null -w 'root=%{http_code} login=%{http_code} ct=%{content_type}\\n' http://127.0.0.1/ http://127.0.0.1/login; curl -fsS -m 10 https://yh-ad.com/healthz 2>&1", timeout=20)

c.close()
print("\n=== FIXED ===", flush=True)
