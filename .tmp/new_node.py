import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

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

# Install Node 20
run(c, "curl -fsSL https://deb.nodesource.com/setup_20.x | sudo -E bash - 2>&1 | tail -3", timeout=60)
run(c, "sudo apt-get install -y nodejs 2>&1 | tail -5", timeout=120)
run(c, "node -v && npm -v", timeout=10)

# Create Vite project
run(c, "cd /tmp && sudo npm create vite@latest aggrelay-web -- --template vue 2>&1 | tail -10", timeout=60)
run(c, "cd /tmp/aggrelay-web && npm install 2>&1 | tail -5", timeout=120)
run(c, "npm install element-plus @element-plus/icons-vue pinia vue-router axios 2>&1 | tail -5", timeout=120)

c.close()
print("\n=== NODE SETUP DONE ===", flush=True)
