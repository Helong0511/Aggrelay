import paramiko, sys, os

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=300):
    print(f"\n>>> {cmd[:160]}", flush=True)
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

# Upload just request.js
sftp = c.open_sftp()
sftp.put(r"e:\Aggrelay-web\src\utils\request.js", "/tmp/aggrelay-web/src/utils/request.js")
sftp.close()

run(c, "cd /tmp/aggrelay-web && npm run build 2>&1 | tail -10", timeout=120)
run(c, "sudo rm -rf /var/www/aggrelay/* && sudo cp -r /tmp/aggrelay-web/dist/* /var/www/aggrelay/ && sudo chown -R www-data:www-data /var/www/aggrelay && echo done", timeout=15)
run(c, "curl -fsS -m 10 https://yh-ad.com/healthz", timeout=15)
c.close()
print("\n=== DONE ===", flush=True)
