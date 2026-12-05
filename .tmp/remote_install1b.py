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

# 1. Show PGDG repo files to understand the issue
run(c, "ls /etc/yum.repos.d/pgdg*.repo 2>/dev/null; echo '---'; cat /etc/yum.repos.d/pgdg-redhat-all.repo 2>/dev/null | head -30")

# 2. Disable the broken pgdg-common, fix other repos to hardcode 8
run(c, "sed -i 's/enabled=1/enabled=0/g' /etc/yum.repos.d/pgdg-redhat-all.repo 2>/dev/null")
# Re-enable specific repos with hardcoded $releasever=8
run(c, """cat > /etc/yum.repos.d/pgdg-redhat-pg16.repo <<'EOF'
[pgdg16]
name=PostgreSQL 16 for RHEL/CentOS 8 - $basearch
baseurl=https://download.postgresql.org/pub/repos/yum/16/redhat/rhel-8-$basearch
enabled=1
gpgcheck=1
gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-PGDG-16

[pgdg16-source]
name=PostgreSQL 16 for RHEL/CentOS 8 - $basearch - Source
baseurl=https://download.postgresql.org/pub/repos/yum/srpms/16/redhat/rhel-8-$basearch
enabled=0
gpgcheck=1
gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-PGDG-16
EOF""")
run(c, "rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-PGDG-16 2>/dev/null || rpm --import https://download.postgresql.org/pub/repos/yum/RPM-GPG-KEY-PGDG-16", timeout=60)

# 3. Disable postgresql module
run(c, "dnf module disable postgresql -y", timeout=60)

# 4. Install PostgreSQL 16
run(c, "dnf install -y postgresql16-server postgresql16-contrib postgresql16-libs postgresql16 postgresql16-setup", timeout=240)

c.close()
print("\n=== DONE ===")
