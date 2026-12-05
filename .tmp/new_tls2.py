import paramiko, sys, time

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=300):
    print(f"\n>>> {cmd[:160]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2500:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# 1. Quick sanity: nginx local 80 serving correct Host
run(c, "curl -fsS -m 5 -H 'Host: yh-ad.com' http://127.0.0.1/healthz 2>&1; echo hz=$?", timeout=15)

# 2. certbot HTTP-01 (nginx plugin already rewrites sites-enabled/aggrelay)
run(c, "sudo certbot --nginx -d yh-ad.com --non-interactive --agree-tos --register-unsafely-without-email --redirect 2>&1 | tail -20", timeout=180)

# 3. Show what happened
run(c, "sudo certbot certificates 2>&1 | tail -10", timeout=15)
run(c, "grep -n 'listen.*443\\|ssl_certificate\\|server_name' /etc/nginx/sites-enabled/aggrelay 2>&1", timeout=10)
run(c, "sudo systemctl reload nginx 2>&1; echo reload=$?", timeout=15)

# 4. Verify local HTTPS works (self-signed? no, certbot gave real LE)
run(c, "curl -fsS -k -m 5 https://127.0.0.1/healthz -H 'Host: yh-ad.com' 2>&1; echo local_https=$?", timeout=15)

# 5. External test via CF proxy — might still fail because 443 SG not open yet
run(c, "curl -sS -m 10 -o /dev/null -w 'http_code=%{http_code}\\n' https://yh-ad.com/healthz 2>&1 || echo external_timeout", timeout=20)
run(c, "curl -fsS -m 10 http://yh-ad.com/healthz -L 2>&1 | head -c 200; echo http_follow=$?", timeout=20)

c.close()
print("\n=== TLS DONE ===", flush=True)
