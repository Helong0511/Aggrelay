#!/usr/bin/env bash
# 将逻辑备份恢复到指定空数据库；不会自动创建、删除或覆盖数据库。
set -euo pipefail

if [ "$#" -ne 2 ]; then
  echo "用法: $0 <dump-file> <target-database>" >&2
  exit 2
fi

DUMP_FILE="$1"
TARGET_DB="$2"
PGHOST="${PGHOST:-127.0.0.1}"
PGPORT="${PGPORT:-5432}"
PGUSER="${PGUSER:-aggrelay}"
PGRESTORE="${PGRESTORE:-pg_restore}"
PSQL="${PSQL:-psql}"

if [ ! -f "$DUMP_FILE" ]; then
  echo "备份文件不存在: $DUMP_FILE" >&2
  exit 1
fi

# 只允许恢复到空库，防止把备份合并进已有数据。
table_count="$("$PSQL" -h "$PGHOST" -p "$PGPORT" -U "$PGUSER" -d "$TARGET_DB" -tAc \
  "SELECT count(*) FROM information_schema.tables WHERE table_schema NOT IN ('pg_catalog','information_schema')")"
if [ "$table_count" != "0" ]; then
  echo "目标数据库不是空库（已有 $table_count 张表），拒绝恢复: $TARGET_DB" >&2
  exit 1
fi

"$PGRESTORE" -h "$PGHOST" -p "$PGPORT" -U "$PGUSER" -d "$TARGET_DB" \
  --no-owner --no-privileges "$DUMP_FILE"
