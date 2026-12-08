// Package migrate 按文件名顺序执行 SQL 迁移，并在 schema_migrations 记录版本与校验和，
// 保证重复执行幂等，且已应用迁移被篡改时能被发现。
package migrate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// TableName 是迁移版本记录表名。
const TableName = "schema_migrations"

// migrateLockID 是跨进程迁移互斥的 PostgreSQL advisory lock 标识（ASCII "AggMig20"）。
const migrateLockID int64 = 0x4167674d69673230

// createTableSQL 由迁移工具自行建立版本表，先于任何业务迁移。
const createTableSQL = `CREATE TABLE IF NOT EXISTS schema_migrations (
    version TEXT PRIMARY KEY,
    checksum TEXT NOT NULL,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
)`

// Migration 表示一个待执行的迁移文件。
type Migration struct {
	Version string
	Path    string
}

// Result 汇总一次迁移结果。Applied 为本次执行，Skipped 为已应用，Pending 仅在 dry-run 时有值。
type Result struct {
	Applied []string
	Skipped []string
	Pending []string
}

// LoadFiles 读取目录下形如 0001_name.sql 的迁移文件，按版本升序返回，忽略其他文件与子目录。
func LoadFiles(dir string) ([]Migration, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("读取迁移目录失败: %w", err)
	}
	var out []Migration
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".sql") {
			continue
		}
		version := strings.TrimSuffix(name, ".sql")
		if !hasNumericPrefix(version) {
			continue
		}
		out = append(out, Migration{Version: version, Path: filepath.Join(dir, name)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}

// hasNumericPrefix 要求版本号至少以四位数字开头，防止误把临时脚本当作迁移。
func hasNumericPrefix(version string) bool {
	if len(version) < 4 {
		return false
	}
	for i := 0; i < 4; i++ {
		if version[i] < '0' || version[i] > '9' {
			return false
		}
	}
	return true
}

// Checksum 返回迁移内容的 SHA-256 十六进制摘要。
func Checksum(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// Runner 在给定连接上执行迁移。
type Runner struct {
	db *sql.DB
}

// NewRunner 构造迁移执行器；连接为空时返回错误。
func NewRunner(db *sql.DB) (*Runner, error) {
	if db == nil {
		return nil, errors.New("数据库连接不能为空")
	}
	return &Runner{db: db}, nil
}

// Run 执行 dir 下尚未应用的迁移。dryRun 为真时只读取状态，不建表、不写库。
func (r *Runner) Run(ctx context.Context, dir string, dryRun bool) (Result, error) {
	files, err := LoadFiles(dir)
	if err != nil {
		return Result{}, err
	}

	if dryRun {
		applied, err := r.applied(ctx)
		if err != nil {
			return Result{}, err
		}
		var res Result
		for _, f := range files {
			if _, ok := applied[f.Version]; ok {
				res.Skipped = append(res.Skipped, f.Version)
			} else {
				res.Pending = append(res.Pending, f.Version)
			}
		}
		return res, nil
	}

	// 会话级 advisory lock：连接池会换连接，必须占用专用 Conn 直到迁移结束。
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("获取迁移互斥连接失败: %w", err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", migrateLockID); err != nil {
		return Result{}, fmt.Errorf("获取迁移跨进程锁失败: %w", err)
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", migrateLockID)
	}()

	if _, err := conn.ExecContext(ctx, createTableSQL); err != nil {
		return Result{}, fmt.Errorf("创建迁移记录表失败: %w", err)
	}
	applied, err := r.appliedOn(ctx, conn)
	if err != nil {
		return Result{}, err
	}

	var res Result
	for _, f := range files {
		content, err := os.ReadFile(f.Path)
		if err != nil {
			return res, fmt.Errorf("读取迁移 %s 失败: %w", f.Version, err)
		}
		sum := Checksum(content)
		if recorded, ok := applied[f.Version]; ok {
			if recorded != sum {
				return res, fmt.Errorf("迁移 %s 已应用但文件内容已变化（记录 %s，当前 %s）；已应用迁移禁止修改", f.Version, recorded, sum)
			}
			res.Skipped = append(res.Skipped, f.Version)
			continue
		}
		// 迁移文件自带 BEGIN/COMMIT，整体作为一次调用执行，失败由数据库回滚。
		if _, err := conn.ExecContext(ctx, string(content)); err != nil {
			return res, fmt.Errorf("执行迁移 %s 失败: %w", f.Version, err)
		}
		if _, err := conn.ExecContext(ctx,
			"INSERT INTO "+TableName+" (version, checksum) VALUES ($1, $2) ON CONFLICT (version) DO NOTHING",
			f.Version, sum); err != nil {
			return res, fmt.Errorf("记录迁移 %s 失败: %w", f.Version, err)
		}
		res.Applied = append(res.Applied, f.Version)
	}
	return res, nil
}

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// applied 读取已应用版本与校验和；记录表不存在时返回空集合。
func (r *Runner) applied(ctx context.Context) (map[string]string, error) {
	return r.appliedOn(ctx, r.db)
}

func (r *Runner) appliedOn(ctx context.Context, q queryRower) (map[string]string, error) {
	var exists bool
	if err := q.QueryRowContext(ctx,
		"SELECT to_regclass($1) IS NOT NULL", "public."+TableName).Scan(&exists); err != nil {
		return nil, fmt.Errorf("检查迁移记录表失败: %w", err)
	}
	out := map[string]string{}
	if !exists {
		return out, nil
	}
	rows, err := q.QueryContext(ctx, "SELECT version, checksum FROM "+TableName)
	if err != nil {
		return nil, fmt.Errorf("读取迁移记录失败: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var version, checksum string
		if err := rows.Scan(&version, &checksum); err != nil {
			return nil, fmt.Errorf("解析迁移记录失败: %w", err)
		}
		out[version] = checksum
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历迁移记录失败: %w", err)
	}
	return out, nil
}
