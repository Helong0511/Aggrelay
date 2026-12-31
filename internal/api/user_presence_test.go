package api

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/user"
)

type fakeSessionStore struct {
	revokeCount int64
	epoch       int64
	revoked     []string
	presence    map[string]user.Presence
	sessions    []user.Session
	err         error
}

func (f *fakeSessionStore) Register(context.Context, string, string, string, string, string, time.Time) error {
	return f.err
}

func (f *fakeSessionStore) ListByUser(context.Context, string, string, int) ([]user.Session, error) {
	return f.sessions, f.err
}

func (f *fakeSessionStore) RevokeUser(_ context.Context, _, _, reason string) (int64, error) {
	f.revoked = append(f.revoked, reason)
	return f.revokeCount, f.err
}

func (f *fakeSessionStore) RevokeUserWithEpoch(
	_ context.Context, _, _, reason string,
) (int64, int64, error) {
	f.revoked = append(f.revoked, reason)
	return f.revokeCount, f.epoch, f.err
}

func (f *fakeSessionStore) DeleteUserSessions(context.Context, *sql.Tx, string, string) error {
	return f.err
}

func (f *fakeSessionStore) Presence(
	_ context.Context, _ string, ids []string, _ time.Time, _ time.Duration,
) (map[string]user.Presence, error) {
	out := make(map[string]user.Presence, len(ids))
	for _, id := range ids {
		if f.presence != nil {
			out[id] = f.presence[id]
		}
	}
	return out, f.err
}

func newPresenceRequest(method, userID, body string) *http.Request {
	r := httptest.NewRequest(method, "/api/v1/users/"+userID, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer test-token")
	return pathvar.WithVars(r, map[string]string{"id": userID})
}

func TestForceLogoutGuardsAndSuccess(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("创建 sqlmock 失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := &fakeSessionStore{revokeCount: 2, epoch: 9}
	h, err := NewUserPresenceHandler(db, store, fakeLifecycleRoles{roles: []string{"admin"}}, nil)
	if err != nil {
		t.Fatalf("构造处理器失败: %v", err)
	}

	// 原因过短。
	w := httptest.NewRecorder()
	withClaims(h.ForceLogout)(w, newPresenceRequest(http.MethodPost, testTargetUserID, `{"reason":"x"}`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("短原因应拒绝: %d %s", w.Code, w.Body.String())
	}
	// 禁止操作自己。
	w = httptest.NewRecorder()
	withClaims(h.ForceLogout)(w, newPresenceRequest(http.MethodPost, testAdminID, `{"reason":"force logout"}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("禁止强制下线自己: %d %s", w.Code, w.Body.String())
	}
	// 非超级管理员拒绝。
	nonAdmin, err := NewUserPresenceHandler(db, store, fakeLifecycleRoles{roles: []string{"manager"}}, nil)
	if err != nil {
		t.Fatalf("构造处理器失败: %v", err)
	}
	w = httptest.NewRecorder()
	withClaims(nonAdmin.ForceLogout)(w, newPresenceRequest(http.MethodPost, testTargetUserID, `{"reason":"force logout"}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("非管理员应拒绝: %d %s", w.Code, w.Body.String())
	}

	// 成功路径：2 条 SQL 守卫 + 纪元抬升与会话撤销。
	mock.ExpectQuery(`SELECT COUNT\(DISTINCT u.id\) FROM users u`).
		WithArgs(testTenantID).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(`SELECT EXISTS \(`).
		WithArgs(testTenantID, testTargetUserID).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	w = httptest.NewRecorder()
	withClaims(h.ForceLogout)(w, newPresenceRequest(http.MethodPost, testTargetUserID, `{"reason":"force logout"}`))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"revoked_sessions":2`) ||
		!strings.Contains(w.Body.String(), `"security_epoch":9`) {
		t.Fatalf("强制下线响应异常: %d %s", w.Code, w.Body.String())
	}
	if len(store.revoked) != 1 || store.revoked[0] != user.RevokeReasonForceLogout {
		t.Fatalf("撤销原因未记录: %+v", store.revoked)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestDeleteUserGuardsAndCoverage(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("创建 sqlmock 失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := &fakeSessionStore{}
	h, err := NewUserDeletionHandler(db, store, fakeLifecycleRoles{roles: []string{"admin"}}, nil)
	if err != nil {
		t.Fatalf("构造处理器失败: %v", err)
	}

	w := httptest.NewRecorder()
	withClaims(h.Delete)(w, newPresenceRequest(http.MethodDelete, testTargetUserID,
		`{"reason":"remove user","confirm":false}`))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("未确认应拒绝: %d", w.Code)
	}
	w = httptest.NewRecorder()
	withClaims(h.Delete)(w, newPresenceRequest(http.MethodDelete, testAdminID,
		`{"reason":"remove user","confirm":true}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("禁止删除自己: %d", w.Code)
	}
	mock.ExpectQuery(`SELECT COUNT\(DISTINCT u.id\) FROM users u`).
		WithArgs(testTenantID).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(`SELECT EXISTS \(`).
		WithArgs(testTenantID, testTargetUserID).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	w = httptest.NewRecorder()
	withClaims(h.Delete)(w, newPresenceRequest(http.MethodDelete, testTargetUserID,
		`{"reason":"remove user","confirm":true}`))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("事务未 mock 时应返回 500 而非通过: %d %s", w.Code, w.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}

	// 删除清单必须覆盖用户身份、凭据、业务数据与授权绑定，且 users 行最后删除。
	wantTables := []string{
		"user_sessions", "user_mfa_challenge_jtis", "user_mfa", "user_external_identities",
		"api_endpoint_keys", "upload_parts", "upload_sessions", "task_receipts",
		"tasks", "notifications", "casbin_rule", "users",
	}
	if len(deletionStatements) != len(wantTables) {
		t.Fatalf("删除清单数量不一致: %d", len(deletionStatements))
	}
	for i, name := range wantTables {
		if deletionStatements[i].name != name {
			t.Fatalf("删除顺序偏差: 第 %d 项应为 %s，实为 %s", i, name, deletionStatements[i].name)
		}
	}
	if !strings.Contains(deletionStatements[len(deletionStatements)-1].sql, "DELETE FROM users") {
		t.Fatal("users 行必须最后删除")
	}
}
