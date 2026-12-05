# -*- coding: utf-8 -*-
"""移动端适配 + 环境徽标：前端部署（仅 4 个前端文件 -> 构建 -> 发布）"""
import paramiko
import os
import time

HOST = "43.159.228.15"
USER = "ubuntu"
PASSWORD = "`Z84K.75QseHW{c"
WEB = r"e:\Aggrelay-web"
WEB_BUILD = "/tmp/aggrelay-web"
WEB_DIST = "/var/www/aggrelay"

FRONTEND_FILES = [
    "src/utils/env.js",
    "src/layouts/MainLayout.vue",
    "src/views/Login.vue",
    "src/assets/main.css",
]


def run(c, cmd, timeout=600):
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    code = so.channel.recv_exit_status()
    return code, out, err


def main():
    c = paramiko.SSHClient()
    c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

    print("== 1. upload frontend files ==")
    sftp = c.open_sftp()
    for f in FRONTEND_FILES:
        remote = f"{WEB_BUILD}/{f}"
        rdir = os.path.dirname(remote)
        run(c, f"mkdir -p '{rdir}'")
        sftp.put(os.path.join(WEB, f.replace("/", os.sep)), remote)
        print("  ok", f)
    sftp.close()

    print("== 2. build frontend ==")
    code, out, err = run(c, f"cd {WEB_BUILD} && npm run build 2>&1 | tail -6", timeout=600)
    print("  npm exit", code, out, err[-300:] if err else "")
    if code != 0:
        print("NPM FAILED"); c.close(); return

    print("== 3. publish ==")
    code, out, err = run(c,
        f"sudo rm -rf {WEB_DIST}/assets && "
        f"sudo cp -r {WEB_BUILD}/dist/* {WEB_DIST}/ && "
        "sudo chown -R root:root /var/www/aggrelay && "
        "sudo systemctl reload nginx")
    print("  publish exit", code, out, err)

    print("== 4. smoke checks ==")
    time.sleep(2)
    code, out, err = run(c, "curl -sS -o /dev/null -w '%{http_code}' http://127.0.0.1:18080/healthz")
    print("  healthz:", out)
    code, out, err = run(c, "curl -sS -o /dev/null -w '%{http_code}' https://yh-ad.com/login")
    print("  site /login:", out)
    code, out, err = run(c, "ls /var/www/aggrelay/assets | head -5")
    print("  assets:", out.replace("\n", " "))

    c.close()
    print("=== FRONTEND DEPLOY DONE ===")


if __name__ == "__main__":
    main()
