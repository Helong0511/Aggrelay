import paramiko, time, re

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=60):
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    print(f"\n>>> {cmd[:160]}\n{out}\n{('[stderr] '+err[-500:]) if err else ''}\nexit={ec}")
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# 清掉旧登录状态，重新发起 login
run(c, "pkill -f 'cloudflared tunnel login' 2>/dev/null; rm -f /tmp/cf_login.log; mkdir -p /root/.cloudflared", timeout=10)
run(c, "nohup cloudflared tunnel login > /tmp/cf_login.log 2>&1 & echo started", timeout=10)

# 轮询等待 URL 出现
url = None
for i in range(15):
    time.sleep(2)
    ec, out = run(c, "cat /tmp/cf_login.log 2>&1", timeout=10)
    m = re.search(r"https://dash\.cloudflare\.com/argotunnel\?[^\s]+", out)
    if m:
        url = m.group(0)
        break

print("\n========== AUTH URL ==========")
print(url if url else "URL_NOT_FOUND")
print("==============================")

# 检查 cert.pem 是否已存在（可能之前授权过）
run(c, "ls -la /root/.cloudflared/ 2>&1", timeout=10)

c.close()
