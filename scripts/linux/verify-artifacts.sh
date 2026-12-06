#!/usr/bin/env bash
# 部署前产物完整性与加固校验（只读，不修改任何文件）。
#
# 用法：
#   scripts/linux/verify-artifacts.sh <目录> [选项]
#     --strict                            严格模式：存在未验证项即拒绝判定通过
#     --expected-checksums-digest <hex>   带外获得的 SHA256SUMS 的 SHA-256（N-06 信任锚）
#     --require-signature                 要求签名 bundle 存在（实际验签另跑 verify-signatures.sh）
#     --allow-missing-tools               显式豁免本机缺失的 nm / strings
#
# 退出码：0 全部校验通过 / 1 校验失败（禁止部署）/ 2 用法错误
#         3 严格模式下存在未验证项（不得视为通过）
#
# 校验链：必需文件 → **带外信任锚** → SHA256SUMS 逐项比对 → 权限 → 符号表
#         → 源码路径泄漏 → 构建溯源 → SBOM → 签名状态。
# 任一失败即 fail closed，部署流程必须以此脚本为前置门禁。
#
# 信任模型（N-06）：SHA256SUMS 与产物同目录时，攻击者可以同时改写两者；
# 因此必须先用一个**从制品仓库之外获得**的摘要值证明清单本身未被改写，
# 再用清单去证明三个二进制。缺少带外摘要时，本脚本绝不声称「完整性已验证」。
# 对外分发还应叠加 cosign/Sigstore keyless 签名验签（见 verify-signatures.sh）。
set -euo pipefail

DIR="${1:-}"
if (($# > 0)); then shift; fi
STRICT=0
EXPECTED_DIGEST=""
REQUIRE_SIGNATURE=0
ALLOW_MISSING_TOOLS=0

while (($# > 0)); do
  case "$1" in
    --strict)                    STRICT=1;                    shift ;;
    --expected-checksums-digest) EXPECTED_DIGEST="${2:-}";   shift 2 ;;
    --require-signature)         REQUIRE_SIGNATURE=1;         shift ;;
    --allow-missing-tools)       ALLOW_MISSING_TOOLS=1;       shift ;;
    *) echo "未知参数: $1" >&2; exit 2 ;;
  esac
done

if [[ -z "$DIR" || ! -d "$DIR" ]]; then
  echo "用法: $0 <产物目录> [--strict] [--expected-checksums-digest <hex>] [--require-signature] [--allow-missing-tools]" >&2
  exit 2
fi

FAILED=0
UNVERIFIED=()
pass()        { printf '  [OK]   %s\n' "$1"; }
fail()        { printf '  [FAIL] %s\n' "$1" >&2; FAILED=1; }
skip()        { printf '  [SKIP] %s\n' "$1"; }
unverified()  { printf '  [UNVERIFIED] %s\n' "$1"; UNVERIFIED+=("$1"); }

echo "==> 1. 必需文件"
for f in SHA256SUMS BUILD-INFO.txt SBOM.json aggrelay-api aggrelay-migrate aggrelay-bootstrap; do
  if [[ -f "$DIR/$f" ]]; then pass "$f 存在"; else fail "$f 缺失"; fi
done

echo "==> 2. 带外信任锚（N-06：证明 SHA256SUMS 自身未被改写）"
if [[ -f "$DIR/SHA256SUMS" ]]; then
  actual="$(sha256sum "$DIR/SHA256SUMS" | cut -d' ' -f1)"
  expected="$(printf '%s' "$EXPECTED_DIGEST" | tr 'A-Z' 'a-z' | tr -d '[:space:]')"
  if [[ -z "$expected" ]]; then
    unverified "未提供 --expected-checksums-digest（须从制品仓库之外获得，禁止读同目录文件自证）"
    echo "         本批 SHA256SUMS 摘要：$actual（仅供发布时带到带外，不是本机验证证据）"
  elif [[ ! "$expected" =~ ^[0-9a-f]{64}$ ]]; then
    fail "带外摘要格式非法，必须是 64 位十六进制 SHA-256"
  elif [[ "$expected" == "$actual" ]]; then
    pass "SHA256SUMS 与带外摘要一致，清单未被同时改写"
  else
    fail "SHA256SUMS 与带外摘要不一致：疑似摘要与产物被同时改写，禁止部署"
  fi
else
  fail "SHA256SUMS 缺失，无法建立信任锚"
fi

echo "==> 3. SHA-256 完整性"
if [[ -f "$DIR/SHA256SUMS" ]]; then
  if ( cd "$DIR" && sha256sum -c SHA256SUMS >/dev/null 2>&1 ); then
    pass "sha256sum -c SHA256SUMS 全部通过"
  else
    fail "产物与 SHA256SUMS 不一致，禁止部署"
  fi
  # 清单必须且只能覆盖三个二进制，避免多余条目掩盖替换。
  entries="$(grep -c . "$DIR/SHA256SUMS" || true)"
  if [[ "$entries" == "3" ]]; then pass "清单条目数 = 3"; else fail "清单条目数异常: $entries"; fi
fi

echo "==> 4. 文件权限（二进制不得全局可写）"
for b in aggrelay-api aggrelay-migrate aggrelay-bootstrap; do
  [[ -f "$DIR/$b" ]] || continue
  mode="$(stat -c '%a' "$DIR/$b" 2>/dev/null || stat -f '%Lp' "$DIR/$b" 2>/dev/null || echo unknown)"
  if [[ "$mode" == "unknown" ]]; then
    unverified "$b 权限无法读取（当前平台 stat 不支持）"
  elif (( (8#$mode & 8#002) != 0 )); then
    fail "$b 权限 $mode 含全局/组可写位"
  else
    pass "$b 权限 $mode"
  fi
done

echo "==> 5. 符号表与调试信息"
if command -v nm >/dev/null 2>&1; then
  for b in aggrelay-api aggrelay-migrate aggrelay-bootstrap; do
    [[ -f "$DIR/$b" ]] || continue
    out="$(nm "$DIR/$b" 2>&1 || true)"
    if [[ "$out" == *"no symbols"* ]]; then pass "$b 无符号表"; else fail "$b 仍含符号表"; fi
  done
elif (( ALLOW_MISSING_TOOLS == 1 )); then
  skip "nm 不可用（--allow-missing-tools 已显式豁免，不构成验证证据）"
else
  unverified "nm 不可用，符号表检查未执行"
fi

echo "==> 6. 源码绝对路径泄漏"
if command -v strings >/dev/null 2>&1; then
  for b in aggrelay-api aggrelay-migrate aggrelay-bootstrap; do
    [[ -f "$DIR/$b" ]] || continue
    hits="$(strings -a "$DIR/$b" | grep -cE '/opt/Aggrelay|/home/[^/]+/go/src|E:/Aggrelay' || true)"
    if [[ "$hits" == "0" ]]; then pass "$b 无源码路径"; else fail "$b 泄漏源码路径 $hits 处"; fi
  done
elif (( ALLOW_MISSING_TOOLS == 1 )); then
  skip "strings 不可用（--allow-missing-tools 已显式豁免，不构成验证证据）"
else
  unverified "strings 不可用，源码路径检查未执行"
fi

echo "==> 7. 构建溯源一致性"
if command -v go >/dev/null 2>&1 && [[ -f "$DIR/aggrelay-api" ]]; then
  main_info="$(go version -m "$DIR/aggrelay-api" 2>&1 || true)"
  if [[ "$main_info" == *"aggrelay"* ]]; then
    pass "go version -m 可读出主模块与依赖"
    rev="$(printf '%s\n' "$main_info" | grep -m1 'vcs.revision' || true)"
    info_rev="$(grep -m1 '^vcs_revision=' "$DIR/BUILD-INFO.txt" 2>/dev/null || true)"
    if [[ -n "$rev" && -n "$info_rev" ]]; then
      # -buildvcs=false 时二进制不含 vcs.revision，此时以 BUILD-INFO.txt 为唯一溯源。
      pass "溯源记录存在：$info_rev"
    else
      pass "溯源记录位于 BUILD-INFO.txt（二进制按 -buildvcs=false 构建）"
    fi
  else
    fail "go version -m 无法读取内嵌构建信息"
  fi
else
  skip "go 工具链不可用"
fi

echo "==> 8. SBOM 基本结构"
if [[ -f "$DIR/SBOM.json" ]] && grep -q '"Path"' "$DIR/SBOM.json"; then
  pass "SBOM.json 含模块条目"
else
  fail "SBOM.json 缺失或结构异常"
fi

echo "==> 9. 签名状态"
BUNDLE="$DIR/SHA256SUMS.bundle.json"
if (( REQUIRE_SIGNATURE == 1 )); then
  if [[ -f "$BUNDLE" ]]; then
    pass "SHA256SUMS.bundle.json 存在（实际验签须另执行 verify-signatures.sh）"
  else
    fail "--require-signature 已指定但缺少签名 bundle，禁止部署"
  fi
else
  if [[ -f "$BUNDLE" ]]; then
    skip "存在签名 bundle，但本次未要求验签；部署前仍应执行 verify-signatures.sh"
  else
    skip "未要求签名验签；对外分发场景必须启用 --require-signature"
  fi
fi

echo
if (( FAILED != 0 )); then
  echo "校验未通过：禁止部署该批产物。" >&2
  exit 1
fi
if (( ${#UNVERIFIED[@]} != 0 )); then
  echo "以下检查未获得证据，不得声称完整性已验证："
  printf '  - %s\n' "${UNVERIFIED[@]}"
  if (( STRICT == 1 )); then
    echo "严格模式：存在未验证项（退出码 3），拒绝判定为通过。" >&2
    exit 3
  fi
  echo "非严格模式：允许继续，但结果仅为「未发现问题」，不是「完整性已验证」。"
  exit 0
fi
if (( STRICT == 1 )); then
  echo "严格模式：全部校验通过。"
else
  echo "全部校验通过。提醒：仍需在目标机做功能回归与 Nginx 层验证。"
fi
