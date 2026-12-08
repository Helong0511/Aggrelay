package scheduler

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestWorkerFiresOncePerMinuteSlot(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var calls atomic.Int32
	reg := NewRegistry()
	if err := reg.Register("system.echo", func(ctx context.Context, job Job) error {
		calls.Add(1)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	listRows := func() *sqlmock.Rows {
		return sqlmock.NewRows([]string{
			"id", "tenant_id", "module_code", "job_key", "name", "cron_expr",
			"handler_key", "enabled", "timeout_seconds", "max_retries", "description", "updated_at",
		}).AddRow(
			"11111111-1111-1111-1111-111111111111", "", "system.scheduler",
			"demo.job", "demo", "* * * * *", "system.echo", true, 30, 0, "", time.Now(),
		)
	}
	// tick 两次：ListJobs + GetByKey + BeginRun + FinishRun + ListRuns，再 ListJobs（第二次应跳过执行）
	mock.ExpectQuery(`FROM scheduler_jobs ORDER BY job_key`).WillReturnRows(listRows())
	mock.ExpectQuery(`FROM scheduler_jobs WHERE job_key`).WillReturnRows(sqlmock.NewRows([]string{
		"id", "tenant_id", "module_code", "job_key", "name", "cron_expr",
		"handler_key", "enabled", "timeout_seconds", "max_retries", "description", "updated_at",
	}).AddRow(
		"11111111-1111-1111-1111-111111111111", "", "system.scheduler",
		"demo.job", "demo", "* * * * *", "system.echo", true, 30, 0, "", time.Now(),
	))
	mock.ExpectExec(`INSERT INTO scheduler_job_runs`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE scheduler_job_runs`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`FROM scheduler_job_runs WHERE job_id`).WillReturnRows(sqlmock.NewRows([]string{
		"id", "job_id", "status", "started_at", "finished_at", "attempt", "node_id", "error_message",
	}).AddRow("22222222-2222-2222-2222-222222222222", "11111111-1111-1111-1111-111111111111",
		"success", time.Now(), time.Now(), 1, "n1", ""))

	mock.ExpectQuery(`FROM scheduler_jobs ORDER BY job_key`).WillReturnRows(listRows())

	fixed := time.Date(2026, 12, 8, 10, 5, 0, 0, time.Local)
	w := NewWorker(NewStore(db), reg, "n1", time.Minute)
	w.now = func() time.Time { return fixed }
	w.tick(context.Background())
	w.tick(context.Background())

	if got := calls.Load(); got != 1 {
		t.Fatalf("calls=%d want 1", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
