package idempotency

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// openIntegrationDB 连接真实 PostgreSQL 用于集成验证。
// 未设置 AGGRELAY_TEST_DATABASE_URL 时跳过，保证默认 go test 不依赖外部服务。
func openIntegrationDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("AGGRELAY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("未设置 AGGRELAY_TEST_DATABASE_URL，跳过真实 PostgreSQL 集成测试")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	db.SetMaxOpenConns(5)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		t.Fatalf("连接测试数据库失败: %v", err)
	}
	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM idempotency_keys").Scan(&n); err != nil {
		_ = db.Close()
		t.Fatalf("idempotency_keys 表不可用，请先执行 deploy/migrations: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func integrationContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func integrationHash(ch byte) string { return strings.Repeat(string(ch), 64) }

// TestIntegrationIdempotencyClaim 在真实 PostgreSQL 上验证唯一约束占位、
// 租户隔离、响应快照重放、过期接管与批量清理。
func TestIntegrationIdempotencyClaim(t *testing.T) {
	db := openIntegrationDB(t)
	ctx := integrationContext(t)
	store := NewPostgresStore(db)

	tenantA := uuid.NewString()
	tenantB := uuid.NewString()
	t.Cleanup(func() {
		for _, tid := range []string{tenantA, tenantB} {
			_, _ = db.ExecContext(context.Background(),
				"DELETE FROM idempotency_keys WHERE tenant_id = $1::uuid", tid)
		}
	})

	const scope = "POST /api/v1/files"
	const key = "integration-key-0001"
	first := Record{
		ID: uuid.NewString(), TenantID: tenantA, Scope: scope, Key: key,
		RequestHash: integrationHash('a'), Status: StatusInProgress,
		ExpiresAt: time.Now().Add(time.Hour),
	}
	existing, created, err := store.Claim(ctx, first)
	if err != nil || !created || existing != nil {
		t.Fatalf("首次占位应成功，created=%v existing=%v err=%v", created, existing, err)
	}

	second := first
	second.ID = uuid.NewString()
	second.RequestHash = integrationHash('b')
	existing, created, err = store.Claim(ctx, second)
	if err != nil || created {
		t.Fatalf("重复占位应返回既有记录，created=%v err=%v", created, err)
	}
	if existing.ID != first.ID || existing.RequestHash != first.RequestHash {
		t.Fatalf("既有记录不匹配: %+v", existing)
	}

	isolated := first
	isolated.ID = uuid.NewString()
	isolated.TenantID = tenantB
	if _, created, err = store.Claim(ctx, isolated); err != nil || !created {
		t.Fatalf("不同租户同名键应独立占位，created=%v err=%v", created, err)
	}

	body := []byte(`{"id":"file-1"}`)
	retention := time.Now().Add(DefaultRetention)
	if err := store.Complete(ctx, first.ID, 201, "application/json", body, retention); err != nil {
		t.Fatalf("写回幂等结果失败: %v", err)
	}
	existing, created, err = store.Claim(ctx, second)
	if err != nil || created {
		t.Fatalf("完成后的重复占位应返回既有记录，created=%v err=%v", created, err)
	}
	if existing.Status != StatusCompleted || existing.ResponseStatus != 201 ||
		!bytes.Equal(existing.ResponseBody, body) {
		t.Fatalf("响应快照不匹配: %+v", existing)
	}

	// 已完成记录不会被 Release 删除，重复请求仍应命中完成快照。
	if err := store.Release(ctx, first.ID); err != nil {
		t.Fatalf("释放已完成记录应静默成功: %v", err)
	}
	if _, created, err = store.Claim(ctx, second); err != nil || created {
		t.Fatalf("已完成记录不应被释放，created=%v err=%v", created, err)
	}

	// 过期占位允许被新请求接管。
	expiredRec := Record{
		ID: uuid.NewString(), TenantID: tenantA, Scope: scope, Key: "integration-expired-0001",
		RequestHash: integrationHash('c'), Status: StatusInProgress,
		ExpiresAt: time.Now().Add(-5 * time.Minute),
	}
	if _, created, err = store.Claim(ctx, expiredRec); err != nil || !created {
		t.Fatalf("过期占位首次写入应成功，created=%v err=%v", created, err)
	}
	takeover := expiredRec
	takeover.ID = uuid.NewString()
	takeover.ExpiresAt = time.Now().Add(time.Hour)
	if _, created, err = store.Claim(ctx, takeover); err != nil || !created {
		t.Fatalf("过期占位应被新请求接管，created=%v err=%v", created, err)
	}
	probe := takeover
	probe.ID = uuid.NewString()
	existing, created, err = store.Claim(ctx, probe)
	if err != nil || created || existing.ID != takeover.ID {
		t.Fatalf("接管后应命中新记录，created=%v err=%v", created, err)
	}

	// 批量清理删除过期记录。
	stale := Record{
		ID: uuid.NewString(), TenantID: tenantA, Scope: scope, Key: "integration-cleanup-0001",
		RequestHash: integrationHash('d'), Status: StatusInProgress,
		ExpiresAt: time.Now().Add(-time.Hour),
	}
	if _, created, err = store.Claim(ctx, stale); err != nil || !created {
		t.Fatalf("写入待清理记录失败，created=%v err=%v", created, err)
	}
	if removed, err := store.DeleteExpired(ctx, time.Now(), 10); err != nil || removed < 1 {
		t.Fatalf("应至少清理 1 条过期记录，removed=%d err=%v", removed, err)
	}
}
