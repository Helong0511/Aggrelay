# -*- coding: utf-8 -*-
"""拉取服务器前端构建元数据（package.json / lock / public/favicon.svg）到本地"""
import paramiko
import os

HOST = "43.159.228.15"
USER = "ubuntu"
PASSWORD = "`Z84K.75QseHW{c"
WEB_BUILD = "/tmp/aggrelay-web"
LOCAL = r"e:\Aggrelay-web"

FILES = ["package.json", "package-lock.json", "vite.config.js"]
PUBLIC_FILES = ["public/favicon.svg"]

c = paramiko.SSHClient()
c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)
sftp = c.open_sftp()

for f in FILES:
    remote = f"{WEB_BUILD}/{f}"
    local = os.path.join(LOCAL, f.replace("/", os.sep))
    try:
        sftp.get(remote, local)
        print("ok", f)
    except Exception as e:
        print("FAIL", f, e)

for f in PUBLIC_FILES:
    remote = f"{WEB_BUILD}/{f}"
    local = os.path.join(LOCAL, f.replace("/", os.sep))
    os.makedirs(os.path.dirname(local), exist_ok=True)
    try:
        sftp.get(remote, local)
        print("ok", f)
    except Exception as e:
        print("FAIL", f, e)

sftp.close()
c.close()
print("FETCH DONE")
