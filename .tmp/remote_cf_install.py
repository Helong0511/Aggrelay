import paramiko, sys

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=120):
    print(f"\n>>> {cmd[:200]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-3000:])
    if err: print("[stderr]", err[-800:])
    print(f"exit={ec}")
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# 1. 已有 cloudflared?
run(c, "which cloudflared 2>&1; cloudflared --version 2>&1 || echo not_installed", timeout=15)

# 2. 网络连通性
run(c, "curl -sS -m 12 -o /dev/null -w 'pkg.cloudflare.com=%{http_code}\\n' https://pkg.cloudflare.com/cloudflared.repo 2>&1", timeout=30)
run(c, "curl -sS -m 12 -o /dev/null -w 'github=%{http_code}\\n' https://github.com 2>&1", timeout=30)

# 3. 架构
run(c, "uname -m; cat /etc/os-release | head -3", timeout=10)

# 4. 安装 cloudflared（官方 RPM 源）
run(c, "curl -fsSL https://pkg.cloudflare.com/cloudflared.repo -o /etc/yum.repos.d/cloudflared.repo && echo repo_ok && cat /etc/yum.repos.d/cloudflared.repo", timeout=30)
run(c, "dnf install -y cloudflared 2>&1 | tail -20", timeout=180)
run(c, "cloudflared --version 2>&1", timeout=15)

c.close()
print("\n=== DONE ===", flush=True)
