import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:140]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-1200:])
    if err: print("[stderr]", err[-300:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# What does root "/" currently return?
run(c, "curl -sS -m 5 -H 'Host: yh-ad.com' -o /tmp/root.out -w 'code=%{http_code} len=%{size_download} ct=%{content_type}\\n' http://127.0.0.1/; head -c 500 /tmp/root.out", timeout=10)
run(c, "curl -sS -m 5 -H 'Host: yh-ad.com' -o /tmp/login.out -w 'code=%{http_code} len=%{size_download} ct=%{content_type}\\n' http://127.0.0.1/login; head -c 500 /tmp/login.out", timeout=10)

# Does go-zero have swagger or any index handler?
run(c, "cd /opt/Aggrelay/Aggrelay && grep -rnE 'swagger|openapi|index.*html|HandleNotFound|any.*path|\\.GET\\(.*\"/\"\\)' internal/ cmd/ --include='*.go' 2>&1 | head -20", timeout=15)

c.close()
print("\n=== DONE ===", flush=True)
