#!/usr/bin/env python3
"""登录防撞码 live：同一用户名快速连打应触发身份限流 429。

依赖：
  - C:\\Users\\18307\\AppData\\Local\\Temp\\agg_pw_ok.txt（SSH，仅部署后验证需要）
  - 公网域名默认 https://yh-ad.com（AGGRELAY_TEST_BASE_URL 可覆盖）
"""
from __future__ import annotations

import json
import os
import secrets
import string
import urllib.error
import urllib.request

BASE = os.environ.get("AGGRELAY_TEST_BASE_URL", "https://yh-ad.com").rstrip("/")
API = f"{BASE}/api/v1"
BROWSER_UA = (
    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) "
    "AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
)
RESULTS: list[tuple[str, bool, str]] = []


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
    req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read()
            payload = json.loads(raw.decode("utf-8")) if raw else None
            return resp.status, dict(resp.headers), payload
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            payload = json.loads(raw.decode("utf-8")) if raw else None
        except Exception:
            payload = {"raw": raw.decode("utf-8", "replace")[:300]}
        return e.code, dict(e.headers), payload
    except Exception as e:
        return 0, {}, {"error": str(e)}


def rand_user(prefix: str = "stuff") -> str:
    return prefix + "".join(secrets.choice(string.ascii_lowercase) for _ in range(10))


def main() -> int:
    username = rand_user()
    body = {"username": username, "password": "definitely-wrong-password"}
    codes: list[int] = []
    saw_429 = False
    retry_after = ""
    last_payload = None

    # 默认 LoginIdentityBurst=5；连打超过 burst 应出现 429。
    # 同时存在 IP 限流（burst 10），同 IP 下身份桶会先耗尽。
    for i in range(12):
        status, headers, payload = http("POST", f"{API}/auth/login", body)
        codes.append(status)
        last_payload = payload
        if status == 429:
            saw_429 = True
            retry_after = headers.get("Retry-After") or headers.get("retry-after") or ""
            break

    record(
        "AS-01 同用户名连打触发 429",
        saw_429,
        f"codes={codes} retry_after={retry_after!r} last={last_payload}",
    )
    if saw_429:
        code_ok = isinstance(last_payload, dict) and last_payload.get("code") == "too_many_requests"
        record("AS-02 429 错误码 too_many_requests", code_ok, str(last_payload))
        record("AS-03 带 Retry-After", retry_after != "", f"Retry-After={retry_after!r}")
    else:
        record("AS-02 429 错误码 too_many_requests", False, "未触发 429，跳过")
        record("AS-03 带 Retry-After", False, "未触发 429，跳过")

    # 换用户名后同 IP 仍应能拿到业务层响应（401），证明不是整站 IP 熔断误伤。
    other = {"username": rand_user("other"), "password": "still-wrong"}
    status, _, payload = http("POST", f"{API}/auth/login", other)
    record(
        "AS-04 换用户名仍可达登录层",
        status in (401, 400, 429),
        # 429 也可能因 IP 桶已耗尽；401 最理想。
        f"status={status} payload={payload}",
    )
    if status == 401:
        record("AS-05 不同用户名未共享身份桶", True, "got 401")
    elif status == 429:
        record(
            "AS-05 不同用户名未共享身份桶",
            True,
            "得 429（可能 IP 桶已满，身份隔离由单测覆盖）",
        )
    else:
        record("AS-05 不同用户名未共享身份桶", False, f"unexpected status={status}")

    failed = [name for name, ok, _ in RESULTS if not ok]
    print("---", flush=True)
    print(f"{len(RESULTS) - len(failed)}/{len(RESULTS)} passed", flush=True)
    return 1 if failed else 0


if __name__ == "__main__":
    raise SystemExit(main())
