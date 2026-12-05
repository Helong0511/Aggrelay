import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

_, so, _ = c.exec_command("cat /opt/Aggrelay/Aggrelay/configs/aggrelay-api.yaml.example", timeout=15)
print(so.read().decode(errors="replace"))

# Also bootstrap flags
_, so, _ = c.exec_command("cd /opt/Aggrelay/Aggrelay && grep -rn 'flag\\.' cmd/aggrelay-bootstrap/*.go | head -30", timeout=15)
print("=== BOOTSTRAP FLAGS ===")
print(so.read().decode(errors="replace"))

c.close()
