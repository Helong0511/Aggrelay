package authz

import (
	"context"
	"database/sql"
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
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM casbin_rule").Scan(&n); err != nil {
		_ = db.Close()
		t.Fatalf("casbin_rule 表不可用，请先执行 deploy/migrations: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// TestIntegrationPolicyPersistence 在真实 PostgreSQL 上验证策略增量写库、
// 重启加载、租户隔离与撤销后持久化生效。
func TestIntegrationPolicyPersistence(t *testing.T) {
	db := openIntegrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tenantID := uuid.NewString()
	userID := uuid.NewString()
	t.Cleanup(func() {
		// p 规则租户在 v1，g 规则租户在 v2。
		_, _ = db.Exec("DELETE FROM casbin_rule WHERE v1 = $1 OR v2 = $1", tenantID)
	})

	enforcer, err := NewWithAdapter(NewSQLAdapter(context.Background(), db))
	if err != nil {
		t.Fatalf("构造持久化授权器失败: %v", err)
	}
	if err := enforcer.GrantRole(tenantID, userID, "editor"); err != nil {
		t.Fatalf("绑定角色失败: %v", err)
	}
	if err := enforcer.GrantPermission(tenantID, "editor", "/api/v1/files", "GET"); err != nil {
		t.Fatalf("授予权限失败: %v", err)
	}
	allowed, err := enforcer.Authorize(ctx, tenantID, userID, "/api/v1/files", "GET")
	if err != nil || !allowed {
		t.Fatalf("授权判定应放行，allowed=%v err=%v", allowed, err)
	}
	if allowed, _ := enforcer.Authorize(ctx, tenantID, userID, "/api/v1/files", "DELETE"); allowed {
		t.Fatalf("未授予的动作不应放行")
	}
	if allowed, _ := enforcer.Authorize(ctx, uuid.NewString(), userID, "/api/v1/files", "GET"); allowed {
		t.Fatalf("跨租户不应放行")
	}

	// 新实例从 casbin_rule 重新加载，验证策略真正落库。
	reloaded, err := NewWithAdapter(NewSQLAdapter(context.Background(), db))
	if err != nil {
		t.Fatalf("重新构造授权器失败: %v", err)
	}
	if allowed, err := reloaded.Authorize(ctx, tenantID, userID, "/api/v1/files", "GET"); err != nil || !allowed {
		t.Fatalf("重新加载后应放行，allowed=%v err=%v", allowed, err)
	}

	// 撤销角色绑定后新实例不再放行。
	if err := enforcer.RevokeRole(tenantID, userID, "editor"); err != nil {
		t.Fatalf("解绑角色失败: %v", err)
	}
	afterRevoke, err := NewWithAdapter(NewSQLAdapter(context.Background(), db))
	if err != nil {
		t.Fatalf("构造授权器失败: %v", err)
	}
	if allowed, _ := afterRevoke.Authorize(ctx, tenantID, userID, "/api/v1/files", "GET"); allowed {
		t.Fatalf("撤销角色绑定后不应放行")
	}

	// 撤销权限后策略行被删除。
	if err := enforcer.RevokePermission(tenantID, "editor", "/api/v1/files", "GET"); err != nil {
		t.Fatalf("撤销权限失败: %v", err)
	}
	var policies int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM casbin_rule WHERE ptype = 'p' AND v1 = $1", tenantID).Scan(&policies); err != nil {
		t.Fatalf("统计策略行失败: %v", err)
	}
	if policies != 0 {
		t.Fatalf("撤销后策略行应为 0，实际 %d", policies)
	}
}
