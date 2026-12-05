package audit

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
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM audit_logs").Scan(&n); err != nil {
		_ = db.Close()
		t.Fatalf("audit_logs 表不可用，请先执行 deploy/migrations: %v", err)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM security_events").Scan(&n); err != nil {
		_ = db.Close()
		t.Fatalf("security_events 表不可用，请先执行 deploy/migrations: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// TestIntegrationAuditRecorder 在真实 PostgreSQL 上验证审计写入、
// 可空用户字段、非法事件拒绝与敏感字段不落库。
func TestIntegrationAuditRecorder(t *testing.T) {
	db := openIntegrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	recorder := NewPostgresRecorder(db)
	tenantID := uuid.NewString()
	userID := uuid.NewString()
	t.Cleanup(func() {
		_, _ = db.Exec("DELETE FROM audit_logs WHERE tenant_id = $1::uuid", tenantID)
	})

	successID := uuid.NewString()
	if err := recorder.Record(ctx, Event{
		ID:        successID,
		TenantID:  tenantID,
		UserID:    userID,
		Action:    ActionFileUpload,
		Resource:  ResourceFile,
		Result:    ResultSuccess,
		Reason:    "",
		ClientIP:  "127.0.0.1",
		UserAgent: "integration-agent",
		RequestID: "integration-request",
	}); err != nil {
		t.Fatalf("写入成功审计失败: %v", err)
	}
	var (
		gotAction, gotResource, gotResult, gotUA, gotRequestID string
		gotUserID, gotClientIP                                 sql.NullString
	)
	if err := db.QueryRowContext(ctx, `SELECT action, resource, result, user_id::text, host(client_ip), user_agent, request_id
FROM audit_logs WHERE id = $1::uuid`, successID).
		Scan(&gotAction, &gotResource, &gotResult, &gotUserID, &gotClientIP, &gotUA, &gotRequestID); err != nil {
		t.Fatalf("读取审计记录失败: %v", err)
	}
	if gotAction != ActionFileUpload || gotResource != ResourceFile || gotResult != ResultSuccess {
		t.Fatalf("审计字段不一致: action=%s resource=%s result=%s", gotAction, gotResource, gotResult)
	}
	if !gotUserID.Valid || gotUserID.String != userID {
		t.Fatalf("用户标识不一致: %+v", gotUserID)
	}
	if !gotClientIP.Valid || gotClientIP.String != "127.0.0.1" {
		t.Fatalf("客户端地址不一致: %+v", gotClientIP)
	}
	if gotUA != "integration-agent" || gotRequestID != "integration-request" {
		t.Fatalf("请求元数据不一致: ua=%s request=%s", gotUA, gotRequestID)
	}

	// 匿名失败事件允许用户为空。
	failureID := uuid.NewString()
	if err := recorder.Record(ctx, Event{
		ID:       failureID,
		TenantID: tenantID,
		Action:   ActionLogin,
		Resource: ResourceSession,
		Result:   ResultFailure,
		Reason:   "invalid_credentials",
	}); err != nil {
		t.Fatalf("写入失败审计失败: %v", err)
	}
	var nullUser sql.NullString
	if err := db.QueryRowContext(ctx, "SELECT user_id::text FROM audit_logs WHERE id = $1::uuid", failureID).Scan(&nullUser); err != nil {
		t.Fatalf("读取匿名审计失败: %v", err)
	}
	if nullUser.Valid {
		t.Fatalf("匿名审计的用户标识应为空，实际: %+v", nullUser)
	}

	// 非法事件在入库前被拒绝。
	if err := recorder.Record(ctx, Event{TenantID: tenantID, Action: "", Result: ResultSuccess}); !errors.Is(err, ErrInvalidEvent) {
		t.Fatalf("空动作应返回 ErrInvalidEvent，实际: %v", err)
	}
	if err := recorder.Record(ctx, Event{TenantID: tenantID, Action: ActionLogin, Result: "unknown"}); !errors.Is(err, ErrInvalidEvent) {
		t.Fatalf("非法结果应返回 ErrInvalidEvent，实际: %v", err)
	}
	if err := recorder.Record(ctx, Event{TenantID: "not-a-uuid", Action: ActionLogin, Result: ResultSuccess}); !errors.Is(err, ErrInvalidEvent) {
		t.Fatalf("非法租户应返回 ErrInvalidEvent，实际: %v", err)
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM audit_logs WHERE tenant_id = $1::uuid", tenantID).Scan(&count); err != nil {
		t.Fatalf("统计审计记录失败: %v", err)
	}
	if count != 2 {
		t.Fatalf("非法事件不应入库，期望 2 条，实际 %d 条", count)
	}
}

// TestIntegrationSecurityRecorder 在真实 PostgreSQL 上验证安全事件写入、
// 可空租户、非法事件拒绝与按保留期清理。
func TestIntegrationSecurityRecorder(t *testing.T) {
	db := openIntegrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	recorder := NewPostgresSecurityRecorder(db)
	t.Cleanup(func() {
		_, _ = db.Exec("DELETE FROM security_events WHERE request_id LIKE 'integration-%'")
	})

	eventID := uuid.NewString()
	if err := recorder.RecordSecurity(ctx, SecurityEvent{
		ID:        eventID,
		EventType: EventAuthFailure,
		Method:    "GET",
		Route:     "/api/v1/files",
		Reason:    "invalid_token",
		ClientIP:  "127.0.0.1",
		UserAgent: "integration-agent",
		RequestID: "integration-request",
	}); err != nil {
		t.Fatalf("写入安全事件失败: %v", err)
	}
	var (
		gotType, gotRoute, gotReason string
		gotTenant, gotUser           sql.NullString
	)
	if err := db.QueryRowContext(ctx, `SELECT event_type, route, reason, tenant_id::text, user_id::text
FROM security_events WHERE id = $1::uuid`, eventID).
		Scan(&gotType, &gotRoute, &gotReason, &gotTenant, &gotUser); err != nil {
		t.Fatalf("读取安全事件失败: %v", err)
	}
	if gotType != EventAuthFailure || gotRoute != "/api/v1/files" || gotReason != "invalid_token" {
		t.Fatalf("安全事件字段不一致: type=%s route=%s reason=%s", gotType, gotRoute, gotReason)
	}
	if gotTenant.Valid || gotUser.Valid {
		t.Fatalf("匿名安全事件的租户与用户应为空: tenant=%+v user=%+v", gotTenant, gotUser)
	}

	if err := recorder.RecordSecurity(ctx, SecurityEvent{EventType: "unknown.event"}); !errors.Is(err, ErrInvalidSecurityEvent) {
		t.Fatalf("未知事件类型应返回 ErrInvalidSecurityEvent，实际: %v", err)
	}

	// 保留期清理只删除早于截止时间的记录。
	expiredID := uuid.NewString()
	if err := recorder.RecordSecurity(ctx, SecurityEvent{
		ID:        expiredID,
		EventType: EventRateLimit,
		Method:    "POST",
		Route:     "/api/v1/auth/login",
		RequestID: "integration-expired",
	}); err != nil {
		t.Fatalf("写入过期安全事件失败: %v", err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE security_events SET created_at = now() - interval '100 days' WHERE id = $1::uuid", expiredID); err != nil {
		t.Fatalf("调整事件时间失败: %v", err)
	}
	removed, err := recorder.DeleteBefore(ctx, time.Now().Add(-DefaultSecurityRetention), 10)
	if err != nil {
		t.Fatalf("清理过期安全事件失败: %v", err)
	}
	if removed < 1 {
		t.Fatalf("期望至少清理 1 条过期事件，实际 %d 条", removed)
	}
	var remaining int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM security_events WHERE id = $1::uuid", expiredID).Scan(&remaining); err != nil {
		t.Fatalf("统计过期事件失败: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("过期事件应被删除，实际仍剩 %d 条", remaining)
	}
	var kept int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM security_events WHERE id = $1::uuid", eventID).Scan(&kept); err != nil {
		t.Fatalf("统计未过期事件失败: %v", err)
	}
	if kept != 1 {
		t.Fatalf("未过期事件应保留，实际 %d 条", kept)
	}
}
