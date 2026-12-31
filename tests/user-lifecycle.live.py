#!/usr/bin/env python3
"""测试服务器用户生命周期联调（L-UL-01/02/03 API 侧）。

依赖（全部通过环境变量注入，不固化任何本机路径或真实资产）：
  - AGGRELAY_TEST_BASE_URL：目标服务地址（默认 https://example.com）
  - AGGRELAY_TEST_SSH_HOST：SSH 源站地址，仅部署后验证需要
  - AGGRELAY_TEST_SSH_PASSWORD 或 AGGRELAY_TEST_PASSWORD_FILE：SSH 口令
"""
from __future__ import annotations

import json
import os
import secrets
import string
import urllib.error
import urllib.request

import paramiko

BASE = os.environ.get("AGGRELAY_TEST_BASE_URL", "https://example.com").rstrip("/")
SSH_HOST = os.environ.get("AGGRELAY_TEST_SSH_HOST", "")
API = f"{BASE}/api/v1"
RESULTS: list[tuple[str, bool, str]] = []


def ssh_password() -> str:
    """跨平台读取 SSH 口令：优先环境变量，其次从指定文件读取（兼容 Windows 与 Ubuntu）。"""
    pw = os.environ.get("AGGRELAY_TEST_SSH_PASSWORD", "")
    if pw:
        return pw
    path = os.environ.get("AGGRELAY_TEST_PASSWORD_FILE", "")
    if path:
        with open(path, encoding="utf-8") as f:
            return f.read().strip()
    raise RuntimeError(
        "缺少 SSH 凭证：请设置 AGGRELAY_TEST_SSH_PASSWORD 或 AGGRELAY_TEST_PASSWORD_FILE"
    )
BROWSER_UA = (
    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) "
    "AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
)


def record(name: str, ok: bool, detail: str = "") -> None:
    RESULTS.append((name, ok, detail))
    print(("PASS" if ok else "FAIL"), name, detail, flush=True)


def http(method: str, url: str, body=None, headers=None, timeout=30):
    data = None
    hdrs = {"Accept": "application/json", "User-Agent": BROWSER_UA}
    if headers:
        hdrs.update(headers)
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
        if method in ("POST", "PUT", "PATCH", "DELETE"):
            hdrs.setdefault("Idempotency-Key", secrets.token_hex(16))
    req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read()
            payload = json.loads(raw.decode("utf-8")) if raw else None
            return resp.status, payload
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            payload = json.loads(raw.decode("utf-8")) if raw else None
        except Exception:
            payload = {"raw": raw.decode("utf-8", "replace")[:300]}
        return e.code, payload
    except Exception as e:
        return 0, {"error": str(e)}


def ssh():
    if not SSH_HOST:
        raise RuntimeError("缺少 AGGRELAY_TEST_SSH_HOST，无法建立 SSH 连接")
    c = paramiko.SSHClient()
    c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    c.connect(SSH_HOST, username="ubuntu", password=ssh_password(), timeout=30, allow_agent=False, look_for_keys=False)
    return c


def ssh_run(c, cmd: str, timeout: int = 180) -> tuple[int, str]:
    stdin, stdout, stderr = c.exec_command(cmd, timeout=timeout)
    out = stdout.read().decode("utf-8", "replace")
    err = stderr.read().decode("utf-8", "replace")
    code = stdout.channel.recv_exit_status()
    return code, out + (("\n" + err) if err.strip() else "")


def ssh_sql(c, sql: str) -> str:
    code, text = ssh_run(c, "sudo -n -u postgres psql -d aggrelay -tAc " + json.dumps(sql))
    if code != 0:
        raise RuntimeError(text)
    return text.strip()


def rand_name(prefix: str) -> str:
    return prefix + "".join(secrets.choice(string.ascii_lowercase) for _ in range(6))


def rand_password() -> str:
    return "Tmp." + secrets.token_urlsafe(14)


def bootstrap(c, tenant: str, username: str, password: str, role: str = "admin") -> None:
    inner = (
        "set -a; . /etc/aggrelay/aggrelay.env; set +a; "
        f"printf '%s\\n' {json.dumps(password)} | "
        f"/data/Aggrelay/bin/aggrelay-bootstrap "
        f"-config /etc/aggrelay/config.yaml "
        f"-tenant {tenant} -username {username} -role {role} -password-stdin"
    )
    code, out = ssh_run(c, "sudo -n bash -lc " + json.dumps(inner), timeout=180)
    if code != 0:
        raise RuntimeError(out)


def cleanup_user(c, username: str) -> None:
    # user_status_logs 禁止 DELETE；流水可残留，用户与绑定可清。
    ssh_sql(
        c,
        "DELETE FROM casbin_rule WHERE ptype='g' AND v0 IN "
        f"(SELECT id::text FROM users WHERE username='{username}'); "
        f"DELETE FROM users WHERE username='{username}';",
    )


def main() -> None:
    c = ssh()

    migs = ssh_sql(
        c,
        "SELECT string_agg(version, ',' ORDER BY version) FROM schema_migrations "
        "WHERE version BETWEEN '0026' AND '0030z'",
    )
    need = [
        "0026_v2_core_settings_scheduler_api",
        "0027_user_lifecycle",
        "0028_userlife_unfreeze_job",
        "0029_permission_code_view_and_module_contrib",
        "0030_openapi_key_owner",
    ]
    record("migrations_0026_0030", all(x in migs for x in need), migs)

    job = ssh_sql(
        c,
        "SELECT job_key||':'||enabled::text FROM scheduler_jobs "
        "WHERE job_key='system.userlife.unfreeze_expired'",
    )
    record("unfreeze_job", job == "system.userlife.unfreeze_expired:true", job)

    owner_col = ssh_sql(
        c,
        "SELECT count(*) FROM information_schema.columns "
        "WHERE table_name='api_endpoint_keys' AND column_name='owner_user_id'",
    )
    record("openapi_owner_column", owner_col == "1", owner_col)

    code_h, out_h = ssh_run(
        c,
        "curl -sS -o /dev/null -w '%{http_code}' http://127.0.0.1/ && echo && "
        "curl -sS -o /dev/null -w '%{http_code}' http://127.0.0.1:18080/healthz && echo && "
        "curl -sS -o /dev/null -w '%{http_code}' http://127.0.0.1:18080/readyz",
    )
    lines = [x.strip() for x in out_h.splitlines() if x.strip()]
    record("home_local_200", code_h == 0 and lines[:1] == ["200"], out_h.replace("\n", "|"))
    record("local_health_ready", code_h == 0 and lines[1:3] == ["200", "200"], out_h.replace("\n", "|"))

    tenant = ssh_sql(c, "SELECT id::text FROM tenants ORDER BY created_at LIMIT 1")
    admin_user = rand_name("uladm_")
    admin_pass = rand_password()
    target_user = rand_name("ulusr_")
    target_pass = rand_password()
    bootstrap(c, tenant, admin_user, admin_pass, "admin")
    bootstrap(c, tenant, target_user, target_pass, "operator")

    def token_of(payload):
        if not isinstance(payload, dict):
            return None
        return payload.get("token") or payload.get("access_token")

    code, payload = http("POST", f"{API}/auth/login", {"username": admin_user, "password": admin_pass})
    admin_token = token_of(payload)
    record("admin_login", code == 200 and bool(admin_token), f"code={code} keys={list(payload) if isinstance(payload, dict) else type(payload)}")
    if not admin_token:
        cleanup_user(c, admin_user)
        cleanup_user(c, target_user)
        c.close()
        raise SystemExit(1)

    hdr = {"Authorization": f"Bearer {admin_token}"}
    target_id = ssh_sql(c, f"SELECT id::text FROM users WHERE username='{target_user}'")

    # 正常登录目标用户
    code, payload = http("POST", f"{API}/auth/login", {"username": target_user, "password": target_pass})
    user_token = token_of(payload)
    record("target_login_active", code == 200 and bool(user_token), f"code={code}")
    old_token = user_token

    # 冻结
    code, body = http(
        "POST",
        f"{API}/users/{target_id}/lifecycle/freeze",
        {"reason": "联调冻结验收", "confirm": True},
        headers=hdr,
    )
    status = body.get("status") if isinstance(body, dict) else None
    epoch = body.get("security_epoch") if isinstance(body, dict) else None
    record("freeze_ok", code == 200 and status == "frozen", f"code={code} status={status} epoch={epoch}")

    # 冻结后登录业务码
    code, body = http("POST", f"{API}/auth/login", {"username": target_user, "password": target_pass})
    err_code = body.get("code") if isinstance(body, dict) else None
    record("login_frozen_code", code == 403 and err_code == "account_frozen", f"code={code} biz={err_code}")

    # 旧 Token 失效
    if old_token:
        code, _ = http("GET", f"{API}/auth/me", headers={"Authorization": f"Bearer {old_token}"})
        record("old_token_401", code == 401, str(code))

    # 查询生命周期
    code, body = http("GET", f"{API}/users/{target_id}/lifecycle", headers=hdr)
    record("get_lifecycle", code == 200 and isinstance(body, dict) and body.get("status") == "frozen", str(code))

    code, body = http("GET", f"{API}/users/{target_id}/lifecycle/logs?limit=5", headers=hdr)
    items = body.get("items") if isinstance(body, dict) else None
    has_freeze = isinstance(items, list) and any(i.get("operation") == "freeze" for i in items if isinstance(i, dict))
    record("lifecycle_logs", code == 200 and has_freeze, f"code={code} n={len(items) if isinstance(items, list) else 0}")

    # PUT 禁改 status
    code, body = http(
        "PUT",
        f"{API}/users/{target_id}",
        {"display_name": "ul-test", "status": "active"},
        headers=hdr,
    )
    biz = body.get("code") if isinstance(body, dict) else None
    record(
        "put_status_blocked",
        code in (400, 422) and biz == "status_via_lifecycle_only",
        f"code={code} biz={biz}",
    )

    # 解冻
    code, body = http(
        "POST",
        f"{API}/users/{target_id}/lifecycle/unfreeze",
        {"reason": "联调解冻验收", "confirm": True},
        headers=hdr,
    )
    record("unfreeze_ok", code == 200 and isinstance(body, dict) and body.get("status") == "active", str(code))

    code, payload = http("POST", f"{API}/auth/login", {"username": target_user, "password": target_pass})
    record("relogin_after_unfreeze", code == 200 and bool(token_of(payload)), str(code))

    # 禁用 → 登录码
    code, _ = http(
        "POST",
        f"{API}/users/{target_id}/lifecycle/disable",
        {"reason": "联调禁用验收", "confirm": True},
        headers=hdr,
    )
    code, body = http("POST", f"{API}/auth/login", {"username": target_user, "password": target_pass})
    record("login_disabled_code", code == 403 and isinstance(body, dict) and body.get("code") == "account_disabled", f"{code}/{body.get('code') if isinstance(body, dict) else None}")

    # 恢复
    code, body = http(
        "POST",
        f"{API}/users/{target_id}/lifecycle/restore",
        {"reason": "联调恢复验收", "confirm": True},
        headers=hdr,
    )
    record("restore_ok", code == 200 and isinstance(body, dict) and body.get("status") == "active", str(code))

    # 密码错误统一文案
    code, body = http("POST", f"{API}/auth/login", {"username": target_user, "password": "Wrong.Pass-0001"})
    record(
        "wrong_password_unified",
        code == 401
        and isinstance(body, dict)
        and body.get("code") == "invalid_credentials"
        and body.get("message") == "用户名或密码错误",
        f"{code}/{body.get('code') if isinstance(body, dict) else None}/{body.get('message') if isinstance(body, dict) else None}",
    )

    # manager 权限：可冻结非 admin；不可冻结 admin；不可确认注销
    mgr_user = rand_name("ulmgr_")
    mgr_pass = rand_password()
    bootstrap(c, tenant, mgr_user, mgr_pass, "manager")
    code, payload = http("POST", f"{API}/auth/login", {"username": mgr_user, "password": mgr_pass})
    mgr_token = token_of(payload)
    mgr_hdr = {"Authorization": f"Bearer {mgr_token}"} if mgr_token else {}
    record("manager_login", bool(mgr_token), str(code))
    if mgr_token:
        code, body = http(
            "POST",
            f"{API}/users/{target_id}/lifecycle/freeze",
            {"reason": "经理冻结非管理员", "confirm": True},
            headers=mgr_hdr,
        )
        record("manager_freeze_operator", code == 200 and isinstance(body, dict) and body.get("status") == "frozen", str(code))
        code, _ = http(
            "POST",
            f"{API}/users/{target_id}/lifecycle/unfreeze",
            {"reason": "经理解冻非管理员", "confirm": True},
            headers=mgr_hdr,
        )
        record("manager_unfreeze_operator", code == 200, str(code))

        admin_id = ssh_sql(c, f"SELECT id::text FROM users WHERE username='{admin_user}'")
        code, body = http(
            "POST",
            f"{API}/users/{admin_id}/lifecycle/freeze",
            {"reason": "经理试图冻结管理员", "confirm": True},
            headers=mgr_hdr,
        )
        record("manager_freeze_admin_forbidden", code == 403, f"{code}/{body.get('code') if isinstance(body, dict) else None}")

        code, body = http(
            "POST",
            f"{API}/users/{target_id}/lifecycle/close/confirm",
            {"reason": "经理确认注销应拒绝", "confirm": True},
            headers=mgr_hdr,
        )
        record("manager_close_confirm_forbidden", code == 403, f"{code}/{body.get('code') if isinstance(body, dict) else None}")

    # admin：注销申请 → 确认 → 受控恢复 pending
    code, body = http(
        "POST",
        f"{API}/users/{target_id}/lifecycle/close/request",
        {"reason": "管理员提交注销", "confirm": True},
        headers=hdr,
    )
    record("admin_close_request", code == 200 and isinstance(body, dict) and body.get("status") == "closing", str(code))
    code, body = http(
        "POST",
        f"{API}/users/{target_id}/lifecycle/close/confirm",
        {"reason": "管理员确认注销完成", "confirm": True},
        headers=hdr,
    )
    record("admin_close_confirm", code == 200 and isinstance(body, dict) and body.get("status") == "closed", str(code))
    code, body = http(
        "POST",
        f"{API}/users/{target_id}/lifecycle/restore-closed",
        {"reason": "管理员受控恢复已注销", "confirm": True},
        headers=hdr,
    )
    record(
        "admin_restore_closed_pending",
        code == 200 and isinstance(body, dict) and body.get("status") == "pending",
        f"{code}/{body.get('status') if isinstance(body, dict) else None}",
    )
    # 恢复后先恢复为可测账户：直接 SQL 置 active，避免 pending 干扰后续用例
    ssh_sql(
        c,
        f"UPDATE users SET status='active', deleted_at=NULL, must_change_password=false, "
        f"security_epoch=security_epoch+1 WHERE id='{target_id}'::uuid",
    )

    # 自动解冻：冻结并设 until 为过去，再触发调度
    code, body = http(
        "POST",
        f"{API}/users/{target_id}/lifecycle/freeze",
        {
            "reason": "自动解冻验收冻结",
            "confirm": True,
            "until": "2020-01-01T00:00:00Z",
        },
        headers=hdr,
    )
    record("freeze_with_past_until", code == 200 and isinstance(body, dict) and body.get("status") == "frozen", str(code))
    code, body = http(
        "POST",
        f"{API}/scheduler/jobs/system.userlife.unfreeze_expired/run",
        {},
        headers=hdr,
    )
    record("trigger_unfreeze_job", code in (200, 202, 204), f"code={code}")
    status_now = ssh_sql(c, f"SELECT status FROM users WHERE id='{target_id}'::uuid")
    op = ssh_sql(
        c,
        "SELECT operation FROM user_status_logs "
        f"WHERE user_id='{target_id}'::uuid ORDER BY created_at DESC LIMIT 1",
    )
    actor = ssh_sql(
        c,
        "SELECT operator_username FROM user_status_logs "
        f"WHERE user_id='{target_id}'::uuid AND operation='unfreeze' "
        "ORDER BY created_at DESC LIMIT 1",
    )
    record(
        "auto_unfreeze_result",
        status_now == "active" and op == "unfreeze" and actor.startswith("system"),
        f"status={status_now} op={op} actor={actor}",
    )

    # 开放 API Key 归属吊销
    ep_key = "ulping" + secrets.token_hex(2)
    code, body = http(
        "POST",
        f"{API}/open-api/endpoints",
        {
            "endpoint_key": ep_key,
            "name": "lifecycle-ping",
            "method": "POST",
            "auth_type": "api_key",
            "handler_key": "system.ping",
            "enabled": True,
            "rate_limit_per_minute": 60,
            "description": "lifecycle live",
        },
        headers=hdr,
    )
    record("openapi_create", code == 201, str(code))
    code, body = http(
        "POST",
        f"{API}/open-api/endpoints/{ep_key}/keys",
        {"owner_user_id": target_id},
        headers=hdr,
    )
    key_id = body.get("key_id") if isinstance(body, dict) else None
    secret = body.get("secret") if isinstance(body, dict) else None
    record("openapi_issue_owned_key", code == 201 and bool(key_id) and bool(secret), str(code))
    if key_id and secret:
        code, _ = http(
            "POST",
            f"{API}/open/{tenant}/{ep_key}",
            {"ping": True},
            headers={"X-API-Key-Id": key_id, "X-API-Key-Secret": secret},
        )
        record("openapi_invoke_before_freeze", code == 200, str(code))
        http(
            "POST",
            f"{API}/users/{target_id}/lifecycle/freeze",
            {"reason": "吊销归属开放API", "confirm": True},
            headers=hdr,
        )
        key_status = ssh_sql(
            c,
            f"SELECT status FROM api_endpoint_keys WHERE key_id='{key_id}'",
        )
        record("openapi_key_revoked_after_freeze", key_status == "revoked", key_status)
        code, _ = http(
            "POST",
            f"{API}/open/{tenant}/{ep_key}",
            {"ping": True},
            headers={"X-API-Key-Id": key_id, "X-API-Key-Secret": secret},
        )
        record("openapi_invoke_after_freeze_denied", code in (401, 403), str(code))

        # 租户级无 owner Key 不受影响
        code, body = http(
            "POST",
            f"{API}/open-api/endpoints/{ep_key}/keys",
            {},
            headers=hdr,
        )
        bare_id = body.get("key_id") if isinstance(body, dict) else None
        bare_secret = body.get("secret") if isinstance(body, dict) else None
        if bare_id and bare_secret:
            code, _ = http(
                "POST",
                f"{API}/open/{tenant}/{ep_key}",
                {"ping": True},
                headers={"X-API-Key-Id": bare_id, "X-API-Key-Secret": bare_secret},
            )
            record("openapi_tenant_key_still_ok", code == 200, str(code))
        else:
            record("openapi_tenant_key_still_ok", False, "issue failed")

    # 清理开放 API 端点
    http("DELETE", f"{API}/open-api/endpoints/{ep_key}", headers=hdr)

    code_w, out_w = ssh_run(c, "curl -sS -o /dev/null -w '%{http_code}' http://127.0.0.1/")
    record("spa_index", code_w == 0 and out_w.strip() == "200", out_w.strip())

    cleanup_user(c, admin_user)
    cleanup_user(c, target_user)
    cleanup_user(c, mgr_user)
    c.close()

    failed = [n for n, ok, _ in RESULTS if not ok]
    print("SUMMARY", f"{len(RESULTS)-len(failed)}/{len(RESULTS)} PASS", flush=True)
    if failed:
        raise SystemExit("ACCEPTANCE_FAIL " + ",".join(failed))
    print("ACCEPTANCE_OK", flush=True)


if __name__ == "__main__":
    main()
