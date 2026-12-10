package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/auth"
	"aggrelay/internal/scheduler"
)

func newSchedulerTestHandler(t *testing.T) (*SchedulerHandler, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := scheduler.NewRegistry()
	if err := reg.Register("system.echo", func(context.Context, scheduler.Job) error { return nil }); err != nil {
		t.Fatal(err)
	}
	h, err := NewSchedulerHandler(scheduler.NewStore(db), reg)
	if err != nil {
		t.Fatal(err)
	}
	return h, mock
}

func schedulerAuthed(next http.HandlerFunc) http.HandlerFunc {
	return auth.RequireAuth(stubVerifier{claims: &auth.Claims{
		TenantID: testTenantID,
		UserID:   testTargetUserID,
	}})(next)
}

func schedulerReq(method, path, body string) *http.Request {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set("Authorization", "Bearer test-token")
	return r
}

func TestSchedulerListHandlers(t *testing.T) {
	h, _ := newSchedulerTestHandler(t)
	rec := httptest.NewRecorder()
	req := schedulerReq(http.MethodGet, "/api/v1/scheduler/handlers", "")
	schedulerAuthed(h.ListHandlers)(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []struct {
			HandlerKey string `json:"handler_key"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) != 1 || body.Items[0].HandlerKey != "system.echo" {
		t.Fatalf("unexpected handlers: %+v", body.Items)
	}
}

func TestSchedulerCreateRejectsUnknownHandler(t *testing.T) {
	h, _ := newSchedulerTestHandler(t)
	rec := httptest.NewRecorder()
	body := `{"job_key":"demo.job","name":"演示","cron_expr":"0 * * * *","handler_key":"system.shell"}`
	req := schedulerReq(http.MethodPost, "/api/v1/scheduler/jobs", body)
	schedulerAuthed(h.Create)(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unknown_handler") {
		t.Fatalf("应拒绝未注册 handler: %d %s", rec.Code, rec.Body.String())
	}
}

func TestSchedulerCreateOK(t *testing.T) {
	h, mock := newSchedulerTestHandler(t)
	mock.ExpectExec(`INSERT INTO scheduler_jobs`).
		WithArgs(sqlmock.AnyArg(), "system.scheduler", "demo.job", "演示", "0 * * * *",
			"system.echo", false, 60, 0, "").
		WillReturnResult(sqlmock.NewResult(0, 1))
	rows := sqlmock.NewRows([]string{
		"id", "tenant_id", "module_code", "job_key", "name", "cron_expr",
		"handler_key", "enabled", "timeout_seconds", "max_retries", "description", "updated_at",
	}).AddRow("33333333-3333-3333-3333-333333333333", "", "system.scheduler", "demo.job", "演示",
		"0 * * * *", "system.echo", false, 60, 0, "", time.Unix(1_700_000_000, 0).UTC())
	mock.ExpectQuery(`SELECT id::text`).WithArgs("demo.job").WillReturnRows(rows)

	rec := httptest.NewRecorder()
	body := `{"job_key":"demo.job","name":"演示","cron_expr":"0 * * * *","handler_key":"system.echo"}`
	req := schedulerReq(http.MethodPost, "/api/v1/scheduler/jobs", body)
	schedulerAuthed(h.Create)(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSchedulerDeleteOK(t *testing.T) {
	h, mock := newSchedulerTestHandler(t)
	mock.ExpectExec(`DELETE FROM scheduler_jobs`).WithArgs("demo.job").
		WillReturnResult(sqlmock.NewResult(0, 1))
	rec := httptest.NewRecorder()
	req := pathvar.WithVars(
		schedulerReq(http.MethodDelete, "/api/v1/scheduler/jobs/demo.job", ""),
		map[string]string{"job_key": "demo.job"},
	)
	schedulerAuthed(h.Delete)(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSchedulerDeleteProtectsSystemJobs(t *testing.T) {
	h, _ := newSchedulerTestHandler(t)
	rec := httptest.NewRecorder()
	req := pathvar.WithVars(
		schedulerReq(http.MethodDelete, "/api/v1/scheduler/jobs/system.security.cleanup", ""),
		map[string]string{"job_key": "system.security.cleanup"},
	)
	schedulerAuthed(h.Delete)(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "protected_job") {
		t.Fatalf("内置任务应禁止删除: %d %s", rec.Code, rec.Body.String())
	}
}
