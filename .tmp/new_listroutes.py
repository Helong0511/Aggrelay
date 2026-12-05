import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=30):
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    return out, err

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Extract all paths and methods from openapi.json
out, _ = run(c, """python3 -c "
import json
with open('/opt/Aggrelay/Aggrelay/docs/api/openapi.json') as f:
    spec = json.load(f)
for path, methods in sorted(spec.get('paths', {}).items()):
    for m in methods:
        if m.lower() in ('get','post','put','delete','patch'):
            print(f'{m.upper():6s} {path}')
" 2>&1""", timeout=10)
print(out)

c.close()
