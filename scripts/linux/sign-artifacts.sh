#!/usr/bin/env bash
# Sigstore / cosign keyless 签名：对 SHA256SUMS 本身签发，产出可离线验签的 bundle。
#
# 用法：
#   scripts/linux/sign-artifacts.sh <产物目录> \
#       --identity <OIDC 身份> --issuer <OIDC issuer> [--require]
#
# 环境变量：COSIGN_BIN（默认 cosign）
# 退出码：0 已签名 / 1 参数非法或 --require 下无法签名 / 3 未签名（无证据）
#
# 设计依据（docs/standards/部署安全与代码保护规范.md §2 / §4）：
#   - 对摘要文件签发，不对 tag 签发；SHA256SUMS 一旦被改写，验签立即失败（N-06 的根治手段）。
#   - keyless 优先：Fulcio 短时证书 + Rekor 透明日志；CI 需 permissions.id-token: write。
#   - 禁止把 PEM 私钥写进 CI secrets；气隙环境才改用 KMS 托管密钥。
#   - 验签方必须固定 --certificate-identity 与 --certificate-oidc-issuer，禁止通配正则。
#
# 边界：本机或环境无 cosign 时，本脚本绝不伪造签名，只写 SIGN-STATUS.txt
# 如实记录 status=unsigned；信任根始终是验签方从带外通道获得的期望身份与摘要。
# 本脚本不删除文件、不安装软件、不修改系统目录。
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
  echo "用法: $0 <产物目录> --identity <OIDC 身份> --issuer <OIDC issuer> [--require]" >&2
  exit 2
fi
if [[ ! -f "$DIR/SHA256SUMS" ]]; then
  echo "缺少 $DIR/SHA256SUMS，请先执行 secure-build.sh" >&2
  exit 1
fi

BUNDLE="$DIR/SHA256SUMS.bundle.json"
STATUS="$DIR/SIGN-STATUS.txt"
DIGEST="$(sha256sum "$DIR/SHA256SUMS" | cut -d' ' -f1)"

write_unsigned() {
  local reason="$1"
  {
    echo "status=unsigned"
    echo "reason=$reason"
    echo "checksums_sha256=$DIGEST"
    echo "recorded_at_utc=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "note=无签名证据；对外分发禁止用本批产物，除非由带外摘要提供等价信任。"
  } > "$STATUS"
  echo "  [UNVERIFIED] $reason：已写入 SIGN-STATUS.txt（未签名，不伪造证据）"
}

if ! command -v "$COSIGN_BIN" >/dev/null 2>&1; then
  write_unsigned "cosign-unavailable"
  if (( REQUIRE == 1 )); then
    echo "--require 已指定但 cosign 不可用：签名门禁失败。" >&2
    exit 1
  fi
  exit 3
fi

if [[ -z "$IDENTITY" || -z "$ISSUER" ]]; then
  write_unsigned "identity-or-issuer-missing"
  echo "keyless 签名必须显式声明期望 OIDC 身份与 issuer，禁止匿名签发。" >&2
  exit 1
fi

echo "==> keyless 签名 SHA256SUMS（Fulcio 短时证书 + Rekor 透明日志）"
"$COSIGN_BIN" sign-blob --yes --bundle "$BUNDLE" "$DIR/SHA256SUMS"

{
  echo "status=signed"
  echo "bundle=SHA256SUMS.bundle.json"
  echo "checksums_sha256=$DIGEST"
  echo "expected_certificate_identity=$IDENTITY"
  echo "expected_certificate_oidc_issuer=$ISSUER"
  echo "signed_at_utc=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "note=验签方必须从带外获得 identity/issuer；本文件在同目录，不构成信任根。"
} > "$STATUS"

echo "  [OK] 已生成 $BUNDLE"
echo "下一步：把 $DIGEST 记录到制品仓库之外（Release 说明 / 审计日志 / 工单），"
echo "        并在部署机执行 verify-signatures.sh 与 verify-artifacts.sh。"
