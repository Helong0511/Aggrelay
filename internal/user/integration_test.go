package user

import (
	"context"
	"database/sql"
	"errors"
	"os"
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
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM users").Scan(&n); err != nil {
		_ = db.Close()
		t.Fatalf("users 表不可用，请先执行 deploy/migrations: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// TestIntegrationUserStore 在真实 PostgreSQL 上验证用户写入、租户隔离、
// 唯一冲突映射与软删除后的可见性。
func TestIntegrationUserStore(t *testing.T) {
	db := openIntegrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	store := NewPostgresStore(db)
	tenantID := uuid.NewString()
	otherTenantID := uuid.NewString()
	userID := uuid.NewString()
	created := &User{
		ID:           userID,
		TenantID:     tenantID,
		Username:     "integration-user",
		PasswordHash: "$argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHQ$aGFzaGhhc2g",
		Status:       StatusActive,
	}
	t.Cleanup(func() {
		_, _ = db.Exec("DELETE FROM users WHERE tenant_id IN ($1::uuid, $2::uuid)", tenantID, otherTenantID)
	})

	if err := store.Create(ctx, created); err != nil {
		t.Fatalf("创建用户失败: %v", err)
	}
	got, err := store.FindByUsername(ctx, tenantID, "integration-user")
	if err != nil {
		t.Fatalf("查询用户失败: %v", err)
	}
	if got.ID != userID || got.TenantID != tenantID || got.Status != StatusActive || !got.Active() {
		t.Fatalf("查询结果与写入不一致: %+v", got)
	}

	// 跨租户不可见，且与「不存在」返回同一错误，避免存在性探测。
	if _, err := store.FindByUsername(ctx, otherTenantID, "integration-user"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("跨租户查询应返回 ErrNotFound，实际: %v", err)
	}

	// 同租户同名重复创建命中唯一索引并映射为 ErrConflict。
	dup := *created
	dup.ID = uuid.NewString()
	if err := store.Create(ctx, &dup); !errors.Is(err, ErrConflict) {
		t.Fatalf("重复用户名应返回 ErrConflict，实际: %v", err)
	}

	// 不同租户可复用同一用户名。
	sameNameOtherTenant := *created
	sameNameOtherTenant.ID = uuid.NewString()
	sameNameOtherTenant.TenantID = otherTenantID
	if err := store.Create(ctx, &sameNameOtherTenant); err != nil {
		t.Fatalf("跨租户同名创建应成功，实际: %v", err)
	}

	// 非法参数在触库前被拒绝。
	invalid := *created
	invalid.ID = "not-a-uuid"
	if err := store.Create(ctx, &invalid); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("非法用户标识应返回 ErrInvalidArgument，实际: %v", err)
	}

	// 软删除后查询不可见，且同名可重新创建。
	if _, err := db.ExecContext(ctx, "UPDATE users SET deleted_at = now() WHERE id = $1::uuid", userID); err != nil {
		t.Fatalf("软删除用户失败: %v", err)
	}
	if _, err := store.FindByUsername(ctx, tenantID, "integration-user"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("软删除后查询应返回 ErrNotFound，实际: %v", err)
	}
	recreated := *created
	recreated.ID = uuid.NewString()
	if err := store.Create(ctx, &recreated); err != nil {
		t.Fatalf("软删除后同名重建应成功，实际: %v", err)
	}
}
