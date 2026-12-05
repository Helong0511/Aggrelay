import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:140]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-1500:])
    if err: print("[stderr]", err[-400:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Server-side curl through CF proxy (external perspective)
run(c, "curl -fsS -m 12 https://yh-ad.com/healthz 2>&1; echo cf_https=$?", timeout=20)
run(c, "curl -v -m 12 https://yh-ad.com/healthz 2>&1 | tail -25", timeout=20)
run(c, "curl -fsS -m 12 http://yh-ad.com/healthz 2>&1; echo cf_http=$?", timeout=20)
run(c, "curl -sS -m 12 -o /dev/null -w 'code=%{http_code} tls=%{ssl_verify_result} ip=%{remote_ip}\\n' https://yh-ad.com/healthz 2>&1", timeout=20)

c.close()
print("\n=== CF TEST DONE ===", flush=True)
