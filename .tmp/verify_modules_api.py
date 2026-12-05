# -*- coding: utf-8 -*-
"""接口级验证：新参数 q/cursor/status 与边界（非法参数应 400）"""
import paramiko
import json

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

def sh(cmd):
    _, so, _ = c.exec_command(cmd, timeout=30)
    return so.read().decode(errors="replace").strip()

def api(method, path, token=None, data=None, ik=None):
    hdr = ""
    if token: hdr += f" -H 'Authorization: Bearer {token}'"
    if data is not None:
        hdr += " -H 'Content-Type: application/json'"
        hdr += f" --data '{json.dumps(data, ensure_ascii=False)}'"
    if ik: hdr += f" -H 'Idempotency-Key: {ik}'"
    cmd = f"curl -sS -m 15 -X {method} http://127.0.0.1:18080{path}{hdr} -w '\\n%{{http_code}}'"
    out = sh(cmd)
    body, _, code = out.rpartition("\n")
    return body, code

tok = json.loads(sh(
    "curl -sS -m 10 http://127.0.0.1:18080/api/v1/auth/login -H 'Content-Type: application/json' "
    "--data '{\"username\":\"admin\",\"password\":\"qQ0aZorkFaYCfYiNTSiS\"}'"))["token"]

results = []

def check(name, expect, code, body=""):
    ok = code == expect
    results.append((name, ok, code, body[:120]))

# 1) files 列表正常
b, s = api("GET", "/api/v1/files?limit=5", tok); check("files list", "200", s, b)
# 2) files 回收站过滤
b, s = api("GET", "/api/v1/files?status=deleted", tok); check("files status=deleted", "200", s, b)
# 3) files 非法 status
b, s = api("GET", "/api/v1/files?status=bogus", tok); check("files bad status", "400", s, b)
# 4) files 文件名过滤
b, s = api("GET", "/api/v1/files?file_name=%E8%AE%BE%E8%AE%A1", tok); check("files file_name filter", "200", s, b)
# 5) tasks q 过滤
b, s = api("GET", "/api/v1/tasks?q=%E9%83%A8%E7%BD%B2", tok); check("tasks q filter", "200", s, b)
# 6) tasks 非法 q 过长
b, s = api("GET", "/api/v1/tasks?q=" + "x"*201, tok); check("tasks long q", "400", s, b)
# 7) tasks cursor 游标
b, s = api("GET", "/api/v1/tasks?limit=1", tok)
check("tasks limit=1", "200", s, b[:100])
try:
    items = json.loads(b).get("items", [])
    nc = json.loads(b).get("next_cursor", "")
    if nc:
        b2, s2 = api("GET", f"/api/v1/tasks?limit=1&cursor={nc}", tok)
        check("tasks cursor page2", "200", s2, b2[:80])
except Exception as e:
    print("tasks parse error:", e, "raw:", b[:200])
# 8) tasks 非法 status
b, s = api("GET", "/api/v1/tasks?status=running", tok); check("tasks bad status", "400", s, b)
# 9) users q + cursor
b, s = api("GET", "/api/v1/users?q=admin", tok); check("users q=admin", "200", s, b)
b, s = api("GET", "/api/v1/users?limit=1", tok)
check("users limit=1", "200", s, b[:100])
try:
    u1 = json.loads(b)
    unc = u1.get("next_cursor", "")
    if unc:
        b, s = api("GET", f"/api/v1/users?limit=1&cursor={unc}", tok)
        check("users cursor page2", "200", s, b[:80])
except Exception as e:
    print("users parse error:", e, "raw:", b[:200])
# 10) users 非法 limit
b, s = api("GET", "/api/v1/users?limit=501", tok); check("users bad limit", "400", s, b)
# 11) registrations 游标
b, s = api("GET", "/api/v1/registrations?status=pending&limit=2", tok)
check("registrations limit=2", "200", s, b)
try:
    r1 = json.loads(b)
    rnc = r1.get("next_cursor", "")
    if rnc:
        b, s = api("GET", f"/api/v1/registrations?status=pending&limit=2&cursor={rnc}", tok)
        check("registrations cursor page2", "200", s, b[:80])
except Exception as e:
    print("registrations parse error:", e, "raw:", b[:200])
# 12) registrations 非法 status
b, s = api("GET", "/api/v1/registrations?status=fake", tok); check("registrations bad status", "400", s, b)
# 13) notifications 状态过滤
b, s = api("GET", "/api/v1/notifications?status=unread&limit=3", tok); check("notifications unread", "200", s, b)

fails = [r for r in results if not r[1]]
for name, ok, code, body in results:
    print(("OK " if ok else "FAIL ") + f"{name}: got {code}  {body}")
print("=== PASS ===" if not fails else f"=== {len(fails)} FAILURES ===")
c.close()
