# -*- coding: utf-8 -*-
import paramiko

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"
c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

def sh(cmd, t=60):
    _, so, se = c.exec_command(cmd, timeout=t)
    return so.read().decode(errors="replace").strip(), se.read().decode(errors="replace").strip()

for name, cmd in [
    ("listeners", "sudo ss -ltnp | grep -E '18080|:80 |:443 '"),
    ("aggrelay procs", "ps -eo pid,lstart,cmd | grep -E 'aggrelay' | grep -v grep"),
    ("unit exec", "sudo systemctl cat aggrelay-go | grep -E 'ExecStart|User|Restart'"),
    ("journal tail", "sudo journalctl -u aggrelay-go -n 15 --no-pager | tail -8"),
]:
    out, err = sh(cmd)
    print(f"--- {name} ---\n{out}{(' ERR: '+err[:200]) if err else ''}\n")
c.close()
