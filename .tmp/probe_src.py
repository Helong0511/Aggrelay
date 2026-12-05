# -*- coding: utf-8 -*-
import paramiko

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"
c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

def sh(cmd, t=60):
    _, so, se = c.exec_command(cmd, timeout=t)
    return so.read().decode(errors="replace").strip(), se.read().decode(errors="replace").strip()

# 关键标记：新代码特征
marks = [
    ("registration.go ListOptions", "grep -c 'ListOptions{Status' /opt/Aggrelay/Aggrelay/internal/api/registration.go"),
    ("registration.go limit field", "grep -c 'registrationListResponse{' /opt/Aggrelay/Aggrelay/internal/api/registration.go"),
    ("files.go status filter", "grep -c 'ListStatusDeleted' /opt/Aggrelay/Aggrelay/internal/api/files.go"),
    ("filemeta.go COALESCE", "grep -c 'COALESCE(NULLIF' /opt/Aggrelay/Aggrelay/internal/filemeta/filemeta.go"),
    ("tasks.go title filter", "grep -c 'Title:' /opt/Aggrelay/Aggrelay/internal/api/tasks.go"),
    ("users.go cursor", "grep -c 'decodeListCursor' /opt/Aggrelay/Aggrelay/internal/api/users.go"),
    ("go.mod location", "ls /opt/Aggrelay/Aggrelay/go.mod /opt/Aggrelay/go.mod 2>&1"),
    ("ls api dir", "ls -la --time-style=full-iso /opt/Aggrelay/Aggrelay/internal/api/ | head -12"),
]
for name, cmd in marks:
    out, err = sh(cmd)
    print(f"--- {name}: {out} {err[:100]}")
c.close()
