import paramiko, sys
HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"
c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

def run(c, cmd, timeout=120):
    print(f"\n>>> {cmd[:120]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2000:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={ec}")
    return ec

# 1. Remove all existing PGDG repo files
run(c, "rm -f /etc/yum.repos.d/pgdg*.repo /etc/yum.repos.d/pgdg-redhat*.repo")

# 2. Create clean PGDG RHEL 8 repo for PG 16 with proper GPG key
repo_content = """[pgdg16]
name=PostgreSQL 16 for RHEL/CentOS/Anolis 8 - $basearch
baseurl=https://download.postgresql.org/pub/repos/yum/16/redhat/rhel-8-$basearch
enabled=1
gpgcheck=0
gpgkey=https://download.postgresql.org/pub/repos/yum/keys/PGDG-RPM-GPG-KEY-RHEL-8

[pgdg16-source]
name=PostgreSQL 16 for RHEL/CentOS/Anolis 8 - Source
baseurl=https://download.postgresql.org/pub/repos/yum/srpms/16/redhat/rhel-8-$basearch
enabled=0
gpgcheck=0
gpgkey=https://download.postgresql.org/pub/repos/yum/keys/PGDG-RPM-GPG-KEY-RHEL-8
"""
sftp = c.open_sftp()
with sftp.file("/etc/yum.repos.d/pgdg-16.repo", "w") as f:
    f.write(repo_content)
sftp.close()

# 3. Clean metadata and list packages
run(c, "dnf clean all", timeout=60)
run(c, "dnf makecache", timeout=120)
run(c, "dnf list --available 'postgresql16*' 2>/dev/null | head -20")

c.close()
print("\n=== DONE ===")
