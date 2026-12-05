import paramiko

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=60):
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

run(c, "ls /opt/Aggrelay/Aggrelay/internal; echo ---; ls /opt/Aggrelay/Aggrelay/deploy/migrations | tail -6")
run(c, "ls -la /tmp/aggrelay-web 2>&1 | head -20; echo ---; du -sh /tmp/aggrelay-web/node_modules 2>&1")
run(c, "ls -la /etc/aggrelay; echo ---; sudo systemctl is-active aggrelay-go; echo ---; sudo systemctl cat aggrelay-go | head -30")
run(c, "sudo bash -c 'set -a; source /etc/aggrelay/aggrelay.env; set +a; PGPASSWORD=$AGGRELAY_DB_PASSWORD /usr/lib/postgresql/16/bin/psql -h 127.0.0.1 -U aggrelay_api -d aggrelay -tAc \"SELECT version FROM schema_migrations ORDER BY version\"' 2>&1")

c.close()
print("\n=== PROBE DONE ===", flush=True)
