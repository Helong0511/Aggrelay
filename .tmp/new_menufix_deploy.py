import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"
LOCAL = r"e:\Aggrelay-web\src\layouts\MainLayout.vue"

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

sftp = c.open_sftp()
sftp.put(LOCAL, "/tmp/aggrelay-web/src/layouts/MainLayout.vue")
sftp.close()
print("uploaded MainLayout.vue", flush=True)

ec, out = run(c, "cd /tmp/aggrelay-web && npm run build 2>&1 | tail -6", timeout=600)
if ec != 0 or "built in" not in out:
    print("*** BUILD FAILED ***"); c.close(); sys.exit(1)

run(c, "sudo rm -rf /var/www/aggrelay/* && sudo cp -r /tmp/aggrelay-web/dist/* /var/www/aggrelay/ && "
       "sudo chown -R www-data:www-data /var/www/aggrelay && ls /var/www/aggrelay/assets | head -5", timeout=30)
run(c, "curl -fsS -m 10 https://yh-ad.com/ -o /dev/null -w 'site=%{http_code}\\n'", timeout=20)
c.close()
print("\n=== MENU FIX DEPLOYED ===", flush=True)
