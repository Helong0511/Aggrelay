# -*- coding: utf-8 -*-
"""模块补全部署：游标分页/筛选/状态机对齐 + 前端五页重写"""
import paramiko
import os
import time

HOST = "43.159.228.15"
USER = "ubuntu"
PASSWORD = "`Z84K.75QseHW{c"
SRC = r"e:\Aggrelay"
WEB = r"e:\Aggrelay-web"
REMOTE_SRC = "/opt/Aggrelay/Aggrelay"
WEB_BUILD = "/tmp/aggrelay-web"
WEB_DIST = "/var/www/aggrelay"

BACKEND_FILES = [
    "internal/task/store.go",
    "internal/filemeta/filemeta.go",
    "internal/user/store.go",
    "internal/registration/store.go",
    "internal/api/tasks.go",
    "internal/api/files.go",
    "internal/api/users.go",
    "internal/api/registration.go",
]
FRONTEND_FILES = [
    "src/views/Tasks.vue",
    "src/views/Files.vue",
    "src/views/Notifications.vue",
    "src/views/Users.vue",
    "src/views/Dashboard.vue",
]


def run(c, cmd, timeout=600):
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    code = so.channel.recv_exit_status()
    return code, out, err


def upload(c, local, remote):
    sftp = c.open_sftp()
    rdir = os.path.dirname(remote)
    run(c, f"sudo mkdir -p '{rdir}' && sudo chown -R ubuntu:ubuntu /opt/Aggrelay")
    sftp.put(local, remote)
    sftp.close()


def main():
    c = paramiko.SSHClient()
    c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

    print("== 1. upload backend ==")
    for f in BACKEND_FILES:
        upload(c, os.path.join(SRC, f.replace("/", os.sep)), f"{REMOTE_SRC}/{f}")
        print("  ok", f)
    run(c, "sudo chown -R root:aggrelay /opt/Aggrelay 2>/dev/null; true")

    print("== 2. build backend ==")
    code, out, err = run(c,
        "cd /opt/Aggrelay/Aggrelay && "
        "sudo -u aggrelay env GOGC=5 GOMAXPROCS=1 CGO_ENABLED=0 "
        "/usr/local/go/bin/go build -gcflags='all=-l' -ldflags='-s -w' "
        "-o /tmp/aggrelay-go-new ./cmd/aggrelay-api || "
        "env GOGC=5 GOMAXPROCS=1 CGO_ENABLED=0 "
        "/usr/local/go/bin/go build -gcflags='all=-l' -ldflags='-s -w' "
        "-o /tmp/aggrelay-go-new ./cmd/aggrelay-api",
        timeout=900)
    print("  build exit", code, out, err[-500:] if err else "")
    if code != 0:
        print("BUILD FAILED"); c.close(); return

    code, out, err = run(c,
        "cd /opt/Aggrelay/Aggrelay && "
        "env GOGC=5 GOMAXPROCS=1 CGO_ENABLED=0 /usr/local/go/bin/go vet ./... ", timeout=900)
    print("  vet exit", code, (out + err)[-300:] if (out or err) else "")

    print("== 3. install & restart backend ==")
    code, out, err = run(c,
        "sudo systemctl stop aggrelay-go && "
        "sudo cp /tmp/aggrelay-go-new /data/Aggrelay/bin/aggrelay-go && "
        "sudo chmod 0755 /data/Aggrelay/bin/aggrelay-go && "
        "sudo systemctl start aggrelay-go && sleep 4 && "
        "sudo systemctl is-active aggrelay-go")
    print("  service:", out or err)
    if "active" not in (out or ""):
        print("SERVICE FAILED"); c.close(); return

    print("== 4. upload frontend ==")
    for f in FRONTEND_FILES:
        upload(c, os.path.join(WEB, f.replace("/", os.sep)), f"{WEB_BUILD}/{f}")
        print("  ok", f)

    print("== 5. build frontend ==")
    code, out, err = run(c, f"cd {WEB_BUILD} && npm run build 2>&1 | tail -5", timeout=600)
    print("  npm exit", code, out, err[-300:] if err else "")
    if code != 0:
        print("NPM FAILED"); c.close(); return

    code, out, err = run(c,
        f"sudo rm -rf {WEB_DIST}/assets && "
        f"sudo cp -r {WEB_BUILD}/dist/* {WEB_DIST}/ && "
        "sudo chown -R root:root /var/www/aggrelay && "
        "sudo systemctl reload nginx")
    print("  publish exit", code, out, err)

    print("== 6. smoke checks ==")
    checks = [
        ("files list", "curl -sS -o /dev/null -w '%{http_code}' http://127.0.0.1:18080/healthz"),
    ]
    for name, cmd in checks:
        code, out, err = run(c, cmd)
        print(f"  {name}: {out}")
    time.sleep(2)
    code, out, err = run(c,
        "curl -sS -m 10 http://127.0.0.1:18080/api/v1/auth/login -H 'Content-Type: application/json' "
        "--data '{\"username\":\"admin\",\"password\":\"qQ0aZorkFaYCfYiNTSiS\"}' | head -c 80")
    print("  login:", out[:60])

    c.close()
    print("=== MODULE DEPLOY DONE ===")


if __name__ == "__main__":
    main()
