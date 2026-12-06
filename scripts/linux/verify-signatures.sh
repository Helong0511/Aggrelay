#!/usr/bin/env bash
# 部署前 Sigstore keyless 验签（只读，不修改任何文件）。
#
# 用法：
#   scripts/linux/verify-signatures.sh <产物目录> \
#       --identity <期望 OIDC 身份> --issuer <期望 OIDC issuer> [--require]
#
# 环境变量：COSIGN_BIN（默认 cosign）
# 退出码：0 验签通过 / 1 验签失败或参数非法 / 3 无签名证据（不得视为通过）
#
# 强制约束（docs/standards/部署安全与代码保护规范.md §4）：
#   - identity 与 issuer 必须由验签方从带外通道提供，禁止读同目录 SIGN-STATUS.txt 自证；
#   - 禁止任何形式的通配证书身份（尤其让 identity 正则匹配一切的用法）；
#   - 校验 SIGN-STATUS.txt 记录的 checksums_sha256 与当前 SHA256SUMS 实际摘要一致，
#     防止把「另一批合法签名产物」的 bundle 套用到本批清单上。
set -euo pipefail

DIR="${1:-}"
if (($# > 0)); then shift; fi
IDENTITY=""
ISSUER=""
REQUIRE=0
COSIGN_BIN="${COSIGN_BIN:-cosign}"

while (($# > 0)); do
  case "$1" in
    --identity) IDENTITY="${2:-}"; shift 2 ;;
    --issuer)   ISSUER="${2:-}";   shift 2 ;;
    --require)  REQUIRE=1;         shift ;;
    *) echo "未知参数: $1" >&2; exit 2 ;;
  esac
done

if [[ -z "$DIR" || ! -d "$DIR" ]]; then
  echo "用法: $0 <产物目录> --identity <期望 OIDC 身份> --issuer <期望 OIDC issuer> [--require]" >&2
  exit 2
fi
if [[ -z "$IDENTITY" || -z "$ISSUER" ]]; then
  echo "缺少带外提供的 --identity / --issuer，拒绝验签（禁止从产物目录自证身份）。" >&2
  exit 1
fi
if [[ "$IDENTITY" == *'*'* || "$ISSUER" == *'*'* ]]; then
  echo "identity / issuer 不得含通配符，拒绝验签。" >&2
  exit 1
fi

SUMFILE="$DIR/SHA256SUMS"
BUNDLE="$DIR/SHA256SUMS.bundle.json"
STATUS="$DIR/SIGN-STATUS.txt"

if [[ ! -f "$SUMFILE" ]]; then
  echo "缺少 SHA256SUMS，禁止部署。" >&2
  exit 1
fi

no_evidence() {
  echo "  [UNVERIFIED] $1" >&2
  echo "无签名证据：本批产物不得视为通过完整性验证。" >&2
  if (( REQUIRE == 1 )); then exit 1; fi
  exit 3
}

[[ -f "$BUNDLE" ]] || no_evidence "缺少 SHA256SUMS.bundle.json"
[[ -f "$STATUS" ]] || no_evidence "缺少 SIGN-STATUS.txt"

if ! grep -q '^status=signed$' "$STATUS"; then
  no_evidence "SIGN-STATUS.txt 未声明 status=signed"
fi

ACTUAL="$(sha256sum "$SUMFILE" | cut -d' ' -f1)"
RECORDED="$(grep -m1 '^checksums_sha256=' "$STATUS" | cut -d= -f2- || true)"
if [[ -z "$RECORDED" || "$RECORDED" != "$ACTUAL" ]]; then
  echo "  [FAIL] 签名状态记录的摘要与当前 SHA256SUMS 不一致，疑似套用旧 bundle。" >&2
  exit 1
fi
echo "  [OK]   SIGN-STATUS.txt 摘要与当前 SHA256SUMS 一致"

if ! command -v "$COSIGN_BIN" >/dev/null 2>&1; then
  echo "  [UNVERIFIED] cosign 不可用，无法执行验签" >&2
  if (( REQUIRE == 1 )); then exit 1; fi
  exit 3
fi

echo "==> cosign verify-blob（固定 identity / issuer）"
if "$COSIGN_BIN" verify-blob \
    --bundle "$BUNDLE" \
    --certificate-identity "$IDENTITY" \
    --certificate-oidc-issuer "$ISSUER" \
    "$SUMFILE" >/dev/null 2>&1; then
  echo "  [OK]   keyless 验签通过：$IDENTITY @ $ISSUER"
  echo "验签通过：SHA256SUMS 未被改写，可继续执行 verify-artifacts.sh。"
else
  echo "  [FAIL] keyless 验签失败：证书身份 / issuer 不匹配或 bundle 与清单不符，禁止部署。" >&2
  exit 1
fi
