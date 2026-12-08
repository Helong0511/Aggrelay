package upload

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"sync"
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
	db.SetMaxOpenConns(10)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		t.Fatalf("连接测试数据库失败: %v", err)
	}
	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM upload_sessions").Scan(&n); err != nil {
		_ = db.Close()
		t.Fatalf("upload_sessions 表不可用，请先执行 deploy/migrations: %v", err)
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

func integrationDigest(ch byte) string { return strings.Repeat(string(ch), 64) }

func newIntegrationSession(tenantID, userID string, expiresAt time.Time) *Session {
	return &Session{
		ID:             uuid.NewString(),
		TenantID:       tenantID,
		UploaderUserID: userID,
		FileName:       "video.mp4",
		ContentType:    "video/mp4",
		SizeBytes:      1024,
		ChunkSize:      256,
		ChunkCount:     4,
		Status:         StatusUploading,
		ExpiresAt:      expiresAt,
	}
}

// TestIntegrationUploadSessionLifecycle 在真实 PostgreSQL 上验证分片会话
// 状态机、分片幂等、租户隔离、合并事务与过期清理。
func TestIntegrationUploadSessionLifecycle(t *testing.T) {
	db := openIntegrationDB(t)
	ctx := integrationContext(t)
	store := NewPostgresStore(db)

	tenantA := uuid.NewString()
	tenantB := uuid.NewString()
	userA := uuid.NewString()
	userB := uuid.NewString()
	session := newIntegrationSession(tenantA, userA, time.Now().Add(time.Hour))
	expired := newIntegrationSession(tenantA, userA, time.Now().Add(-2*time.Hour))
	t.Cleanup(func() {
		for _, id := range []string{session.ID, expired.ID} {
			_, _ = db.ExecContext(context.Background(), "DELETE FROM upload_parts WHERE upload_id = $1::uuid", id)
		}
		for _, tid := range []string{tenantA, tenantB} {
			_, _ = db.ExecContext(context.Background(), "DELETE FROM upload_sessions WHERE tenant_id = $1::uuid", tid)
		}
	})

	if err := store.Create(ctx, session); err != nil {
		t.Fatalf("创建上传会话失败: %v", err)
	}
	if err := store.Create(ctx, expired); err != nil {
		t.Fatalf("创建过期会话失败: %v", err)
	}

	got, err := store.Get(ctx, tenantA, userA, session.ID)
	if err != nil {
		t.Fatalf("查询上传会话失败: %v", err)
	}
	if got.Status != StatusUploading || got.ChunkCount != 4 {
		t.Fatalf("会话字段不匹配: %+v", got)
	}
	if _, err := store.Get(ctx, tenantB, userA, session.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("跨租户查询应返回 ErrNotFound，实际 %v", err)
	}
	if _, err := store.Get(ctx, tenantA, userB, session.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("跨用户查询应返回 ErrNotFound，实际 %v", err)
	}

	digestA := integrationDigest('a')
	digestB := integrationDigest('b')
	created, existing, err := store.AddPart(ctx, tenantA, session.ID, 0, 256, digestA)
	if err != nil || !created || existing != "" {
		t.Fatalf("首次登记分片应成功，created=%v existing=%s err=%v", created, existing, err)
	}
	created, existing, err = store.AddPart(ctx, tenantA, session.ID, 0, 256, digestA)
	if err != nil || created || existing != digestA {
		t.Fatalf("同片同摘要应幂等返回既有摘要，created=%v existing=%s err=%v", created, existing, err)
	}
	created, existing, err = store.AddPart(ctx, tenantA, session.ID, 0, 256, digestB)
	if err != nil || created || existing != digestA {
		t.Fatalf("同片不同摘要应返回既有摘要，created=%v existing=%s err=%v", created, existing, err)
	}
	parts, err := store.ListParts(ctx, tenantA, session.ID)
	if err != nil || len(parts) != 1 {
		t.Fatalf("分片列表应为 1 条，实际 %d err=%v", len(parts), err)
	}
	if other, err := store.ListParts(ctx, tenantB, session.ID); err != nil || len(other) != 0 {
		t.Fatalf("跨租户分片列表应为空，实际 %d err=%v", len(other), err)
	}
	if err := store.DeletePart(ctx, tenantA, session.ID, 0, digestB); err != nil {
		t.Fatalf("摘要不符的删除应静默成功: %v", err)
	}
	if parts, err = store.ListParts(ctx, tenantA, session.ID); err != nil || len(parts) != 1 {
		t.Fatalf("摘要不符不应删除分片，实际 %d err=%v", len(parts), err)
	}
	if err := store.DeletePart(ctx, tenantA, session.ID, 0, digestA); err != nil {
		t.Fatalf("删除分片失败: %v", err)
	}
	if parts, err = store.ListParts(ctx, tenantA, session.ID); err != nil || len(parts) != 0 {
		t.Fatalf("分片应已删除，实际 %d err=%v", len(parts), err)
	}

	mergeSession, err := store.BeginMerge(ctx, tenantA, userA, session.ID)
	if err != nil {
		t.Fatalf("开始合并失败: %v", err)
	}
	if mergeSession.Status != StatusMerging {
		t.Fatalf("开始合并后状态应为 merging，实际 %s", mergeSession.Status)
	}
	if _, err := store.BeginMerge(ctx, tenantA, userA, session.ID); !errors.Is(err, ErrStateConflict) {
		t.Fatalf("重复开始合并应返回 ErrStateConflict，实际 %v", err)
	}
	if err := store.AbortMerge(ctx, tenantA, userA, session.ID); err != nil {
		t.Fatalf("回退合并失败: %v", err)
	}
	if got, err = store.Get(ctx, tenantA, userA, session.ID); err != nil || got.Status != StatusUploading {
		t.Fatalf("回退后状态应为 uploading，实际 %+v err=%v", got, err)
	}
	if _, err := store.BeginMerge(ctx, tenantA, userA, session.ID); err != nil {
		t.Fatalf("再次开始合并失败: %v", err)
	}
	fileID := uuid.NewString()
	if err := store.MarkCompleted(ctx, tenantA, userA, session.ID, fileID); err != nil {
		t.Fatalf("标记完成失败: %v", err)
	}
	if got, err = store.Get(ctx, tenantA, userA, session.ID); err != nil ||
		got.Status != StatusCompleted || got.CompletedFileID != fileID {
		t.Fatalf("完成后会话状态不符: %+v err=%v", got, err)
	}
	if err := store.MarkCompleted(ctx, tenantA, userA, session.ID, fileID); !errors.Is(err, ErrStateConflict) {
		t.Fatalf("重复标记完成应返回 ErrStateConflict，实际 %v", err)
	}
	if err := store.Cancel(ctx, tenantA, userA, session.ID); !errors.Is(err, ErrStateConflict) {
		t.Fatalf("已完成会话不可取消，实应返回 ErrStateConflict，实际 %v", err)
	}

	listed, err := store.ListExpired(ctx, time.Now(), 10)
	if err != nil {
		t.Fatalf("查询过期会话失败: %v", err)
	}
	found := false
	for _, e := range listed {
		if e.ID == expired.ID && e.TenantID == tenantA {
			found = true
		}
	}
	if !found {
		t.Fatal("过期会话应出现在待清理列表中")
	}
	claimed, err := store.MarkExpired(ctx, tenantA, expired.ID)
	if err != nil || !claimed {
		t.Fatalf("标记过期失败: claimed=%v err=%v", claimed, err)
	}
	if got, err = store.Get(ctx, tenantA, userA, expired.ID); err != nil || got.Status != StatusExpired {
		t.Fatalf("过期会话状态应为 expired，实际 %+v err=%v", got, err)
	}
	if _, err := store.BeginMerge(ctx, tenantA, userA, expired.ID); !errors.Is(err, ErrExpired) {
		t.Fatalf("过期会话开始合并应返回 ErrExpired，实际 %v", err)
	}
}

// TestIntegrationBeginMergeSerializes 用两个并发 BeginMerge 验证
// SELECT ... FOR UPDATE 行锁使状态转换串行化：恰好一个成功、一个状态冲突。
func TestIntegrationBeginMergeSerializes(t *testing.T) {
	db := openIntegrationDB(t)
	ctx := integrationContext(t)
	store := NewPostgresStore(db)

	tenantID := uuid.NewString()
	userID := uuid.NewString()
	session := newIntegrationSession(tenantID, userID, time.Now().Add(time.Hour))
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), "DELETE FROM upload_sessions WHERE tenant_id = $1::uuid", tenantID)
	})
	if err := store.Create(ctx, session); err != nil {
		t.Fatalf("创建上传会话失败: %v", err)
	}

	const workers = 2
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.BeginMerge(ctx, tenantID, userID, session.ID)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)

	success, conflicts := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrStateConflict):
			conflicts++
		default:
			t.Fatalf("并发合并返回意外错误: %v", err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatalf("并发合并应恰好一成功一冲突，实际 success=%d conflicts=%d", success, conflicts)
	}
}
