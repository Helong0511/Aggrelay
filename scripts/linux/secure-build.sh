#!/usr/bin/env bash
# 可复现加固编译：生成三个二进制、SHA-256 清单、构建溯源信息与源码侧 SBOM。
#
# 用法：
#   scripts/linux/secure-build.sh [输出目录]      # 默认 dist/secure
#   GARBLE=1 scripts/linux/secure-build.sh        # 追加 garble 混淆（需预先安装）
#
# 加固目标与边界（见 docs/standards/部署安全与代码保护规范.md）：
#   - 提高逆向成本：-trimpath / -s -w / -buildid= / 可选 garble；这不构成安全认证。
#   - 防篡改基础：SHA256SUMS 由构建机生成，部署前必须用 verify-artifacts.sh 校验。
#   - 带外信任锚（N-06）：额外输出「清单自身的 SHA-256」，由发布流程记录到
#     制品仓库之外；同目录 CHECKSUM-ANCHOR.txt 只是传递载体，不是信任根。
#   - 供应链溯源：BUILD-INFO.txt 记录工具链、vcs.revision、依赖与构建参数。
# 本脚本不删除源码、不修改系统目录、不安装软件；破坏性动作交由人工复核。
# 本脚本不签名；keyless 签名由 sign-artifacts.sh 独立完成，职责不得混用。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
OUT="${1:-$ROOT/dist/secure}"
GO_BIN="${GO_BIN:-go}"
GARBLE_BIN="${GARBLE_BIN:-garble}"
USE_GARBLE="${GARBLE:-0}"
# 固定时间戳使同一 commit 在不同构建机上得到一致产物；发布时可用 tag 时间覆盖。
SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-1704067200}"
export SOURCE_DATE_EPOCH
export CGO_ENABLED=0
# 发布构建默认锁定本机工具链，避免构建期联网拉取未知版本；
# 若构建机依赖 Go 的 toolchain 自动切换，须显式执行 GOTOOLCHAIN=auto ... 并在发布记录中登记。
export GOTOOLCHAIN="${GOTOOLCHAIN:-local}"

mkdir -p "$OUT"
cd "$ROOT"

# S-01 固定工具链：必须与 go.mod 的 go 指令完全一致。
# 只用 GOTOOLCHAIN=local 而不校验版本是危险的：在通过 auto 切换工具链的机器上
# 会静默退回 bootstrap 版本并编译失败（本项目实测 go.mod 1.27.4 / bootstrap 1.26.0）。
REQUIRED_GO="$(awk '/^go /{print $2; exit}' go.mod)"
ACTUAL_GO="$("$GO_BIN" env GOVERSION)"
if [[ -z "$REQUIRED_GO" || "$ACTUAL_GO" != "go${REQUIRED_GO}" ]]; then
  echo "工具链版本不匹配：go.mod 要求 go${REQUIRED_GO:-未知}，当前 ${ACTUAL_GO}。" >&2
  echo "发布机必须预装该版本并保持 GOTOOLCHAIN=local；本机调试可显式设置 GOTOOLCHAIN=auto。" >&2
  exit 1
fi
echo "==> 工具链锁定：${ACTUAL_GO}（GOTOOLCHAIN=$GOTOOLCHAIN）"

echo "==> 依赖完整性校验（go.sum / 模块缓存）"
"$GO_BIN" mod verify

echo "==> 收集构建溯源信息"
BUILD_INFO="$OUT/BUILD-INFO.txt"
{
  echo "build_time_utc=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "source_date_epoch=$SOURCE_DATE_EPOCH"
  echo "go_version=$("$GO_BIN" version)"
  echo "go_toolchain_env=$GOTOOLCHAIN"
  echo "go_version_required=$REQUIRED_GO"
  echo "go_version_actual=$ACTUAL_GO"
  echo "goos_goarch=$("$GO_BIN" env GOOS)/$("$GO_BIN" env GOARCH)"
  echo "cgo_enabled=$CGO_ENABLED"
  echo "vcs_revision=$(git rev-parse HEAD 2>/dev/null || echo unknown)"
  if [[ -n "$(git status --porcelain 2>/dev/null)" ]]; then
    echo "vcs_dirty=true"
  else
    echo "vcs_dirty=false"
  fi
  echo "garble=$USE_GARBLE"
  echo "goflags=-trimpath -buildvcs=false -ldflags=-s -w -buildid="
  echo "go_env_proxy=$("$GO_BIN" env GOPROXY)"
  echo "go_env_sumdb=$("$GO_BIN" env GOSUMDB)"
  echo "go_env_private=$("$GO_BIN" env GOPRIVATE)"
} > "$BUILD_INFO"

echo "==> 生成源码侧 SBOM（go list -json -m all）"
"$GO_BIN" list -json -m all > "$OUT/SBOM.json"

LDFLAGS='-s -w -buildid='
COMMON_FLAGS=(-trimpath -buildvcs=false -ldflags "$LDFLAGS")

build_one() {
  local cmd="$1" binary="$2"
  echo "==> 构建 $binary"
  if [[ "$USE_GARBLE" == "1" ]]; then
    # GOGARBLE 只覆盖项目自身包：go-zero 的配置加载依赖导出字段名反射，
    # 混淆第三方包会导致启动失败。禁止 -literals：它会破坏 go-zero 的 json tag 解析。
    local scope
    scope="$("$GO_BIN" list ./internal/... 2>/dev/null | paste -sd, -)"
    GOGARBLE="$scope" "$GARBLE_BIN" -tiny "${COMMON_FLAGS[@]}" -o "$OUT/$binary" "./cmd/$cmd"
  else
    "$GO_BIN" build "${COMMON_FLAGS[@]}" -o "$OUT/$binary" "./cmd/$cmd"
  fi
}

build_one aggrelay-api aggrelay-api
build_one aggrelay-migrate aggrelay-migrate
build_one aggrelay-bootstrap aggrelay-bootstrap

echo "==> 生成 SHA-256 清单（LC_ALL=C 保证条目顺序与区域设置无关）"
( cd "$OUT" && LC_ALL=C sha256sum aggrelay-api aggrelay-migrate aggrelay-bootstrap > SHA256SUMS )

echo "==> 记录二进制内嵌构建信息（go version -m）"
for b in aggrelay-api aggrelay-migrate aggrelay-bootstrap; do
  "$GO_BIN" version -m "$OUT/$b" >> "$BUILD_INFO"
done

# N-06：清单与产物同目录时，攻击者可以同时改写两者使 sha256sum -c 失效。
# 本脚本只负责把「清单自身的 SHA-256」交给发布流程；信任来自「记录到制品仓库之外」，
# 而不是同目录里的任何文件。CHECKSUM-ANCHOR.txt 仅为传递载体，明确标注不是信任根。
ANCHOR="$(sha256sum "$OUT/SHA256SUMS" | cut -d' ' -f1)"
{
  echo "checksums_sha256=$ANCHOR"
  echo "vcs_revision=$(git rev-parse HEAD 2>/dev/null || echo unknown)"
  echo "recorded_at_utc=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "note=本文件不是信任锚；必须把 checksums_sha256 记录到制品仓库之外。"
} > "$OUT/CHECKSUM-ANCHOR.txt"

echo "==> 输出目录：$OUT"
ls -l "$OUT"
echo
echo "带外摘要（必须记录到制品仓库之外：Release 说明 / 审计日志 / 工单）："
echo "  $ANCHOR"
echo
echo "发布与部署顺序："
echo "  1) scripts/linux/sign-artifacts.sh \"$OUT\" --identity <OIDC 身份> --issuer <issuer>  # 可选 keyless 签名"
echo "  2) 部署机：scripts/linux/verify-signatures.sh <目录> --identity <身份> --issuer <issuer>"
echo "  3) 部署机：scripts/linux/verify-artifacts.sh <目录> --strict --expected-checksums-digest $ANCHOR"
echo
echo "注意：SHA256SUMS 与 CHECKSUM-ANCHOR.txt 都在产物目录内，只防简单替换；"
echo "      唯一根治手段是「带外摘要 + cosign/Sigstore keyless 验签」，二者缺一不可。"
