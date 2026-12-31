#!/usr/bin/env bash
# Aggrelay PostgreSQL 逻辑备份：自定义格式、原子落盘、按保留天数清理旧备份。
set -euo pipefail

BACKUP_DIR="${AGGRELAY_BACKUP_DIR:-/data/Aggrelay/backups}"
RETENTION_DAYS="${AGGRELAY_BACKUP_RETENTION_DAYS:-14}"
PGHOST="${PGHOST:-127.0.0.1}"
PGPORT="${PGPORT:-5432}"
PGUSER="${PGUSER:-aggrelay}"
PGDATABASE="${PGDATABASE:-aggrelay}"
PGDUMP="${PGDUMP:-pg_dump}"
PGRESTORE="${PGRESTORE:-pg_restore}"

if ! [[ "$RETENTION_DAYS" =~ ^[0-9]+$ ]]; then
  echo "AGGRELAY_BACKUP_RETENTION_DAYS 必须为非负整数" >&2
  exit 2
fi

umask 077
mkdir -p "$BACKUP_DIR"

timestamp="$(date +%Y%m%d-%H%M%S)"
target="$BACKUP_DIR/aggrelay-$timestamp.dump"
tmp="$target.tmp"

cleanup() {
  rm -f "$tmp"
}
trap cleanup EXIT

"$PGDUMP" -Fc -h "$PGHOST" -p "$PGPORT" -U "$PGUSER" -d "$PGDATABASE" -f "$tmp"
# 备份完成后立即校验可读性，避免留下损坏产物。
"$PGRESTORE" --list "$tmp" >/dev/null
mv "$tmp" "$target"

# 仅清理本脚本生成的备份文件，避免误删同目录其他内容。
find "$BACKUP_DIR" -maxdepth 1 -type f -name 'aggrelay-*.dump' -mtime "+$RETENTION_DAYS" -delete

printf '%s\n' "$target"
