# -*- coding: utf-8 -*-
"""部署：Users.vue/Files.vue 组件错误修复 + logrotate 轮转配置"""
import paramiko
import os
import time

HOST = "43.159.228.15"
USER = "ubuntu"
PASSWORD = "`Z84K.75QseHW{c"
WEB = r"e:\Aggrelay-web"
WEB_BUILD = "/tmp/aggrelay-web"
WEB_DIST = "/var/www/aggrelay"
LOCAL_TMP = r"e:\Aggrelay\.tmp"

FRONTEND_FILES = [
    "src/views/Users.vue",
    "src/views/Files.vue",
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
        sftp.put(os.path.join(WEB, f.replace("/", os.sep)), remote)
        print("  ok", f)
    sftp.put(os.path.join(LOCAL_TMP, "aggrelay-logrotate"), "/tmp/aggrelay-logrotate")
    sftp.close()

    print("== 2. install logrotate ==")
    code, out, err = run(c,
        "sudo cp /tmp/aggrelay-logrotate /etc/logrotate.d/aggrelay && "
        "sudo chmod 0644 /etc/logrotate.d/aggrelay && "
        "sudo chown root:root /etc/logrotate.d/aggrelay && "
        "sudo logrotate -d /etc/logrotate.d/aggrelay 2>&1 | tail -4")
    print("  exit", code, out, err[-200:] if err else "")

    print("== 3. build frontend ==")
    code, out, err = run(c, f"cd {WEB_BUILD} && npm run build 2>&1 | tail -3", timeout=600)
    print("  npm exit", code, out, err[-200:] if err else "")
    if code != 0:
        print("NPM FAILED"); c.close(); return

    print("== 4. publish ==")
    code, out, err = run(c,
        f"sudo rm -rf {WEB_DIST}/assets && "
        f"sudo cp -r {WEB_BUILD}/dist/* {WEB_DIST}/ && "
        "sudo chown -R root:root /var/www/aggrelay && "
        "sudo systemctl reload nginx")
    print("  publish exit", code, out, err)

    print("== 5. smoke ==")
    time.sleep(2)
    code, out, err = run(c, "curl -sS -o /dev/null -w '%{http_code}' http://127.0.0.1:18080/healthz")
    print("  healthz:", out)
    code, out, err = run(c, "curl -sS -o /dev/null -w '%{http_code}' https://yh-ad.com/login")
    print("  site /login:", out)

    c.close()
    print("=== FIX DEPLOY DONE ===")


if __name__ == "__main__":
    main()
