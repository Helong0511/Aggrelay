#!/usr/bin/env bash
# 源码加密归档（AES-256-CBC + PBKDF2 200000 次），用于编译完成后移除服务器明文源码前的留档。
#
# 用法：
#   scripts/linux/archive-source.sh <源码目录> <归档输出目录>
#
# 安全与合规说明：
#   - 本脚本只创建加密归档并验证可解密，**不删除任何明文源码、不递归清理目录**。
#     删除属于不可逆操作，必须由运维在核对归档可解密后显式执行，避免误删生产资产。
#   - 密钥文件权限 0600、目录 0700；密钥与归档不得进入 Git 或制品仓库。
#   - 归档密钥应与归档分开保管；密钥丢失等同于源码丢失。
set -euo pipefail

SRC="${1:-}"
OUT="${2:-}"
if [[ -z "$SRC" || ! -d "$SRC" ]]; then
  echo "用法: $0 <源码目录> <归档输出目录>" >&2
  exit 2
fi
if [[ -z "$OUT" ]]; then
  echo "必须指定归档输出目录" >&2
  exit 2
fi

mkdir -p "$OUT"
chmod 0700 "$OUT"

KEY="$OUT/aggrelay-src.key"
if [[ ! -f "$KEY" ]]; then
  echo "==> 生成归档密钥（仅当前用户可读）"
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -base64 48 > "$KEY"
  else
    echo "缺少 openssl，无法生成密钥" >&2
    exit 1
  fi
fi
chmod 0600 "$KEY"

STAMP="$(date -u +%Y%m%d-%H%M%S)"
ARCHIVE="$OUT/aggrelay-src-$STAMP.tar.gz.enc"

echo "==> 加密归档：$SRC -> $ARCHIVE"
tar -C "$(dirname "$SRC")" -czf - "$(basename "$SRC")" \
  | openssl enc -aes-256-cbc -pbkdf2 -iter 200000 -salt -pass file:"$KEY" -out "$ARCHIVE"

echo "==> 验证归档可解密（输出条目数）"
count="$(openssl enc -d -aes-256-cbc -pbkdf2 -iter 200000 -pass file:"$KEY" \
  -in "$ARCHIVE" | tar -tzf - | wc -l)"
echo "    条目数：$count"
if [[ "$count" -lt 1 ]]; then
  echo "归档验证失败，不得据此删除明文源码" >&2
  exit 1
fi

chmod 0600 "$ARCHIVE"
echo
echo "归档完成：$ARCHIVE"
echo "密钥：$KEY（0600，请另行离线保管）"
echo
echo "⚠️ 本脚本未删除任何明文源码。若确需清理，请在人工复核归档、"
echo "   确认迁移 SQL 已单独保留且服务已从二进制目录正常运行后，"
echo "   由运维显式执行删除，并先做好独立备份。禁止使用自动化递归删除。"
