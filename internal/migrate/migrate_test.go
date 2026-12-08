package migrate

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestLoadFiles(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "0002_second.sql"), "SELECT 2;")
	writeFile(t, filepath.Join(dir, "0001_first.sql"), "SELECT 1;")
	writeFile(t, filepath.Join(dir, "notes.txt"), "忽略")
	writeFile(t, filepath.Join(dir, "temp.sql"), "SELECT 0;")
	if err := os.Mkdir(filepath.Join(dir, "0003_dir"), 0o755); err != nil {
		t.Fatalf("创建子目录失败: %v", err)
	}

	files, err := LoadFiles(dir)
	if err != nil {
		t.Fatalf("读取迁移文件失败: %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("应只识别 2 个迁移文件, got %d", len(files))
	}
	if files[0].Version != "0001_first" || files[1].Version != "0002_second" {
		t.Fatalf("迁移未按版本升序排列: %+v", files)
	}
}

func TestLoadFilesMissingDir(t *testing.T) {
	if _, err := LoadFiles(filepath.Join(t.TempDir(), "not-exist")); err == nil {
		t.Fatal("目录不存在时应返回错误")
	}
}

func TestChecksumStable(t *testing.T) {
	a := Checksum([]byte("SELECT 1;"))
	b := Checksum([]byte("SELECT 1;"))
	c := Checksum([]byte("SELECT 2;"))
	if a != b {
		t.Fatal("相同内容应得到相同校验和")
	}
	if a == c {
		t.Fatal("不同内容应得到不同校验和")
	}
	if len(a) != 64 {
		t.Fatalf("SHA-256 十六进制长度应为 64, got %d", len(a))
	}
}

// TestRunnerApplyIdempotent 在真实 PostgreSQL 上验证首次应用、重复执行与篡改检测。
func TestRunnerApplyIdempotent(t *testing.T) {
	dsn := os.Getenv("AGGRELAY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("未设置 AGGRELAY_TEST_DATABASE_URL，跳过真实数据库集成测试")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("数据库连通性检查失败: %v", err)
	}

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	table := "migrate_it_" + suffix
	v1 := "9001_it_" + suffix
	v2 := "9002_it_" + suffix
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, "DROP TABLE IF EXISTS "+table)
		_, _ = db.ExecContext(ctx, "DELETE FROM "+TableName+" WHERE version IN ($1, $2)", v1, v2)
	})

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, v1+".sql"),
		"BEGIN;\nCREATE TABLE IF NOT EXISTS "+table+" (id INT PRIMARY KEY);\nCOMMIT;")
	writeFile(t, filepath.Join(dir, v2+".sql"),
		"BEGIN;\nINSERT INTO "+table+" (id) VALUES (1) ON CONFLICT DO NOTHING;\nCOMMIT;")

	runner, err := NewRunner(db)
	if err != nil {
		t.Fatalf("构造执行器失败: %v", err)
	}

	first, err := runner.Run(ctx, dir, false)
	if err != nil {
		t.Fatalf("首次迁移失败: %v", err)
	}
	if len(first.Applied) != 2 {
		t.Fatalf("首次应应用 2 个迁移, got %+v", first)
	}

	second, err := runner.Run(ctx, dir, false)
	if err != nil {
		t.Fatalf("重复迁移失败: %v", err)
	}
	if len(second.Applied) != 0 || len(second.Skipped) != 2 {
		t.Fatalf("重复执行应全部跳过, got %+v", second)
	}

	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil {
		t.Fatalf("查询业务表失败: %v", err)
	}
	if count != 1 {
		t.Fatalf("重复执行不应重复插入, got %d 行", count)
	}

	dry, err := runner.Run(ctx, dir, true)
	if err != nil {
		t.Fatalf("dry-run 失败: %v", err)
	}
	if len(dry.Pending) != 0 || len(dry.Skipped) != 2 {
		t.Fatalf("dry-run 应显示全部已应用, got %+v", dry)
	}

	// 修改已应用迁移内容，应被校验和拦截。
	writeFile(t, filepath.Join(dir, v2+".sql"),
		"BEGIN;\nINSERT INTO "+table+" (id) VALUES (2) ON CONFLICT DO NOTHING;\nCOMMIT;")
	if _, err := runner.Run(ctx, dir, false); err == nil {
		t.Fatal("已应用迁移被修改时应返回错误")
	}
}

func TestRunnerSerializesWithAdvisoryLock(t *testing.T) {
	dsn := os.Getenv("AGGRELAY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("未设置 AGGRELAY_TEST_DATABASE_URL，跳过真实数据库集成测试")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("数据库连通性检查失败: %v", err)
	}

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	v := "9003_lock_" + suffix
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, v+".sql"),
		"BEGIN;\nSELECT pg_sleep(1.5);\nCOMMIT;")
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, "DELETE FROM "+TableName+" WHERE version = $1", v)
	})

	runner, err := NewRunner(db)
	if err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		_, err := runner.Run(ctx, dir, false)
		done <- err
	}()
	<-started
	time.Sleep(200 * time.Millisecond)

	probe, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("探测连接失败: %v", err)
	}
	defer probe.Close()
	var acquired bool
	if err := probe.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", migrateLockID).Scan(&acquired); err != nil {
		t.Fatalf("探测 advisory lock 失败: %v", err)
	}
	if acquired {
		_, _ = probe.ExecContext(ctx, "SELECT pg_advisory_unlock($1)", migrateLockID)
		t.Fatal("迁移进行中时其它连接不得抢到同一把锁")
	}

	if err := <-done; err != nil {
		t.Fatalf("持锁迁移失败: %v", err)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写入文件 %s 失败: %v", path, err)
	}
}
