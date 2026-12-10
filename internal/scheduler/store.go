// Package scheduler 提供统一 Cron 任务登记、启停与执行记录。
// Handler 必须通过进程内白名单注册，禁止执行 Shell 或动态代码。
package scheduler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrNotFound        = errors.New("定时任务不存在")
	ErrInvalidArgument = errors.New("定时任务参数不合法")
	ErrUnknownHandler  = errors.New("未注册的任务处理器")
	ErrJobDisabled     = errors.New("定时任务已停用")
	ErrConflict        = errors.New("定时任务标识已存在")
	ErrProtectedJob    = errors.New("系统内置定时任务不可删除")
)

// CreateInput 创建任务定义；handler_key 必须已在 Registry 白名单注册。
type CreateInput struct {
	JobKey         string
	Name           string
	CronExpr       string
	HandlerKey     string
	Enabled        *bool
	TimeoutSeconds int
	MaxRetries     int
	Description    string
	ModuleCode     string
}

// UpdateInput 更新任务定义；零值字段表示不修改（Enabled 用指针区分）。
type UpdateInput struct {
	Name           *string
	CronExpr       *string
	HandlerKey     *string
	Enabled        *bool
	TimeoutSeconds *int
	MaxRetries     *int
	Description    *string
}

var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{1,63}$`)

// Job 是任务定义。
type Job struct {
	ID             string     `json:"id"`
	TenantID       string     `json:"tenant_id,omitempty"`
	ModuleCode     string     `json:"module_code"`
	JobKey         string     `json:"job_key"`
	Name           string     `json:"name"`
	CronExpr       string     `json:"cron_expr"`
	HandlerKey     string     `json:"handler_key"`
	Enabled        bool       `json:"enabled"`
	TimeoutSeconds int        `json:"timeout_seconds"`
	MaxRetries     int        `json:"max_retries"`
	Description    string     `json:"description"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// Run 是一次执行记录。
type Run struct {
	ID           string     `json:"id"`
	JobID        string     `json:"job_id"`
	Status       string     `json:"status"`
	StartedAt    time.Time  `json:"started_at"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
	Attempt      int        `json:"attempt"`
	NodeID       string     `json:"node_id"`
	ErrorMessage string     `json:"error_message"`
}

// HandlerFunc 是进程内任务处理函数。
type HandlerFunc func(ctx context.Context, job Job) error

// Registry 保存 handler_key → 函数 白名单。
type Registry struct {
	handlers map[string]HandlerFunc
}

// NewRegistry 创建空注册表。
func NewRegistry() *Registry {
	return &Registry{handlers: make(map[string]HandlerFunc)}
}

// Register 注册处理器；重复键返回错误。
func (r *Registry) Register(key string, fn HandlerFunc) error {
	if !keyPattern.MatchString(key) || fn == nil {
		return ErrInvalidArgument
	}
	if _, exists := r.handlers[key]; exists {
		return fmt.Errorf("任务处理器重复: %s", key)
	}
	r.handlers[key] = fn
	return nil
}

// Get 查找处理器。
func (r *Registry) Get(key string) (HandlerFunc, bool) {
	fn, ok := r.handlers[key]
	return fn, ok
}

// Keys 返回已注册处理器键（排序后），供管理端下拉选择。
func (r *Registry) Keys() []string {
	out := make([]string, 0, len(r.handlers))
	for k := range r.handlers {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Has 判断处理器是否在白名单内。
func (r *Registry) Has(key string) bool {
	_, ok := r.handlers[key]
	return ok
}

// Store 任务持久化。
type Store struct {
	db *sql.DB
}

// NewStore 构造存储。
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// ListJobs 返回全部任务定义。
func (s *Store) ListJobs(ctx context.Context) ([]Job, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id::text, COALESCE(tenant_id::text, ''), module_code, job_key, name, cron_expr,
       handler_key, enabled, timeout_seconds, max_retries, description, updated_at
FROM scheduler_jobs ORDER BY job_key`)
	if err != nil {
		return nil, fmt.Errorf("查询定时任务失败: %w", err)
	}
	defer rows.Close()
	var out []Job
	for rows.Next() {
		var j Job
		if err := rows.Scan(&j.ID, &j.TenantID, &j.ModuleCode, &j.JobKey, &j.Name, &j.CronExpr,
			&j.HandlerKey, &j.Enabled, &j.TimeoutSeconds, &j.MaxRetries, &j.Description, &j.UpdatedAt); err != nil {
			return nil, fmt.Errorf("读取定时任务失败: %w", err)
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// GetByKey 按 job_key 查询。
func (s *Store) GetByKey(ctx context.Context, jobKey string) (*Job, error) {
	if !keyPattern.MatchString(jobKey) {
		return nil, ErrInvalidArgument
	}
	var j Job
	err := s.db.QueryRowContext(ctx, `
SELECT id::text, COALESCE(tenant_id::text, ''), module_code, job_key, name, cron_expr,
       handler_key, enabled, timeout_seconds, max_retries, description, updated_at
FROM scheduler_jobs WHERE job_key = $1`, jobKey).
		Scan(&j.ID, &j.TenantID, &j.ModuleCode, &j.JobKey, &j.Name, &j.CronExpr,
			&j.HandlerKey, &j.Enabled, &j.TimeoutSeconds, &j.MaxRetries, &j.Description, &j.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询定时任务失败: %w", err)
	}
	return &j, nil
}

// SetEnabled 启停任务。
func (s *Store) SetEnabled(ctx context.Context, jobKey string, enabled bool) (*Job, error) {
	job, err := s.GetByKey(ctx, jobKey)
	if err != nil {
		return nil, err
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE scheduler_jobs SET enabled = $2, updated_at = now() WHERE job_key = $1`,
		jobKey, enabled)
	if err != nil {
		return nil, fmt.Errorf("更新定时任务状态失败: %w", err)
	}
	job.Enabled = enabled
	return job, nil
}

// UpdateCron 更新 Cron 表达式。
func (s *Store) UpdateCron(ctx context.Context, jobKey, cronExpr string) (*Job, error) {
	cronExpr = strings.TrimSpace(cronExpr)
	if len(cronExpr) < 1 || len(cronExpr) > 128 {
		return nil, ErrInvalidArgument
	}
	if _, err := ParseCron(cronExpr); err != nil {
		return nil, ErrInvalidArgument
	}
	if _, err := s.GetByKey(ctx, jobKey); err != nil {
		return nil, err
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE scheduler_jobs SET cron_expr = $2, updated_at = now() WHERE job_key = $1`,
		jobKey, cronExpr)
	if err != nil {
		return nil, fmt.Errorf("更新 Cron 失败: %w", err)
	}
	return s.GetByKey(ctx, jobKey)
}

// Create 写入新任务定义；调用方须先校验 handler 白名单。
func (s *Store) Create(ctx context.Context, in CreateInput) (*Job, error) {
	jobKey := strings.TrimSpace(in.JobKey)
	name := strings.TrimSpace(in.Name)
	cronExpr := strings.TrimSpace(in.CronExpr)
	handlerKey := strings.TrimSpace(in.HandlerKey)
	desc := strings.TrimSpace(in.Description)
	moduleCode := strings.TrimSpace(in.ModuleCode)
	if moduleCode == "" {
		moduleCode = "system.scheduler"
	}
	if !keyPattern.MatchString(jobKey) || !keyPattern.MatchString(handlerKey) {
		return nil, ErrInvalidArgument
	}
	if len(name) < 1 || len(name) > 128 || len(desc) > 500 || len(moduleCode) > 64 {
		return nil, ErrInvalidArgument
	}
	if _, err := ParseCron(cronExpr); err != nil {
		return nil, ErrInvalidArgument
	}
	timeout := in.TimeoutSeconds
	if timeout == 0 {
		timeout = 60
	}
	if timeout < 1 || timeout > 86400 || in.MaxRetries < 0 || in.MaxRetries > 20 {
		return nil, ErrInvalidArgument
	}
	// 新建默认停用，避免误配立刻全站生效；调用方显式传 enabled 时可覆盖。
	enabled := false
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	id := uuid.NewString()
	_, err := s.db.ExecContext(ctx, `
INSERT INTO scheduler_jobs
  (id, module_code, job_key, name, cron_expr, handler_key, enabled, timeout_seconds, max_retries, description)
VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		id, moduleCode, jobKey, name, cronExpr, handlerKey, enabled, timeout, in.MaxRetries, desc)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrConflict
		}
		return nil, fmt.Errorf("创建定时任务失败: %w", err)
	}
	return s.GetByKey(ctx, jobKey)
}

// UpdateJob 按字段更新任务；handler 变更时由调用方先校验白名单。
func (s *Store) UpdateJob(ctx context.Context, jobKey string, in UpdateInput) (*Job, error) {
	job, err := s.GetByKey(ctx, jobKey)
	if err != nil {
		return nil, err
	}
	changed := false
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if len(name) < 1 || len(name) > 128 {
			return nil, ErrInvalidArgument
		}
		job.Name = name
		changed = true
	}
	if in.CronExpr != nil {
		cronExpr := strings.TrimSpace(*in.CronExpr)
		if _, err := ParseCron(cronExpr); err != nil {
			return nil, ErrInvalidArgument
		}
		job.CronExpr = cronExpr
		changed = true
	}
	if in.HandlerKey != nil {
		handlerKey := strings.TrimSpace(*in.HandlerKey)
		if !keyPattern.MatchString(handlerKey) {
			return nil, ErrInvalidArgument
		}
		job.HandlerKey = handlerKey
		changed = true
	}
	if in.Enabled != nil {
		job.Enabled = *in.Enabled
		changed = true
	}
	if in.TimeoutSeconds != nil {
		if *in.TimeoutSeconds < 1 || *in.TimeoutSeconds > 86400 {
			return nil, ErrInvalidArgument
		}
		job.TimeoutSeconds = *in.TimeoutSeconds
		changed = true
	}
	if in.MaxRetries != nil {
		if *in.MaxRetries < 0 || *in.MaxRetries > 20 {
			return nil, ErrInvalidArgument
		}
		job.MaxRetries = *in.MaxRetries
		changed = true
	}
	if in.Description != nil {
		desc := strings.TrimSpace(*in.Description)
		if len(desc) > 500 {
			return nil, ErrInvalidArgument
		}
		job.Description = desc
		changed = true
	}
	if !changed {
		return nil, ErrInvalidArgument
	}
	_, err = s.db.ExecContext(ctx, `
UPDATE scheduler_jobs
SET name = $2, cron_expr = $3, handler_key = $4, enabled = $5,
    timeout_seconds = $6, max_retries = $7, description = $8, updated_at = now()
WHERE job_key = $1`,
		jobKey, job.Name, job.CronExpr, job.HandlerKey, job.Enabled,
		job.TimeoutSeconds, job.MaxRetries, job.Description)
	if err != nil {
		return nil, fmt.Errorf("更新定时任务失败: %w", err)
	}
	return s.GetByKey(ctx, jobKey)
}

// IsProtectedJobKey 判定系统内置任务（禁止删除，仅可停用）。
func IsProtectedJobKey(jobKey string) bool {
	return strings.HasPrefix(strings.TrimSpace(jobKey), "system.")
}

// Delete 删除任务定义（执行记录级联删除）；system.* 内置任务拒绝删除。
func (s *Store) Delete(ctx context.Context, jobKey string) error {
	if !keyPattern.MatchString(jobKey) {
		return ErrInvalidArgument
	}
	if IsProtectedJobKey(jobKey) {
		return ErrProtectedJob
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM scheduler_jobs WHERE job_key = $1`, jobKey)
	if err != nil {
		return fmt.Errorf("删除定时任务失败: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListRuns 返回最近执行记录。
func (s *Store) ListRuns(ctx context.Context, jobID string, limit int) ([]Run, error) {
	if _, err := uuid.Parse(jobID); err != nil {
		return nil, ErrInvalidArgument
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id::text, job_id::text, status, started_at, finished_at, attempt, node_id, error_message
FROM scheduler_job_runs WHERE job_id = $1::uuid
ORDER BY started_at DESC LIMIT $2`, jobID, limit)
	if err != nil {
		return nil, fmt.Errorf("查询执行记录失败: %w", err)
	}
	defer rows.Close()
	var out []Run
	for rows.Next() {
		var r Run
		var finished sql.NullTime
		if err := rows.Scan(&r.ID, &r.JobID, &r.Status, &r.StartedAt, &finished,
			&r.Attempt, &r.NodeID, &r.ErrorMessage); err != nil {
			return nil, fmt.Errorf("读取执行记录失败: %w", err)
		}
		if finished.Valid {
			t := finished.Time
			r.FinishedAt = &t
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// BeginRun 写入 running 记录。
func (s *Store) BeginRun(ctx context.Context, jobID, nodeID string) (string, error) {
	id := uuid.NewString()
	_, err := s.db.ExecContext(ctx, `
INSERT INTO scheduler_job_runs (id, job_id, status, attempt, node_id)
VALUES ($1::uuid, $2::uuid, 'running', 1, $3)`, id, jobID, truncate(nodeID, 128))
	if err != nil {
		return "", fmt.Errorf("创建执行记录失败: %w", err)
	}
	return id, nil
}

// FinishRun 结束执行记录。
func (s *Store) FinishRun(ctx context.Context, runID, status, errMsg string) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE scheduler_job_runs
SET status = $2, finished_at = now(), error_message = $3
WHERE id = $1::uuid`, runID, status, truncate(errMsg, 4000))
	if err != nil {
		return fmt.Errorf("更新执行记录失败: %w", err)
	}
	return nil
}

// RunOnce 校验白名单后执行一次任务并写记录。
func RunOnce(ctx context.Context, store *Store, reg *Registry, jobKey, nodeID string) (*Run, error) {
	job, err := store.GetByKey(ctx, jobKey)
	if err != nil {
		return nil, err
	}
	if !job.Enabled {
		return nil, ErrJobDisabled
	}
	fn, ok := reg.Get(job.HandlerKey)
	if !ok {
		return nil, ErrUnknownHandler
	}
	runID, err := store.BeginRun(ctx, job.ID, nodeID)
	if err != nil {
		return nil, err
	}
	runCtx := ctx
	cancel := func() {}
	if job.TimeoutSeconds > 0 {
		runCtx, cancel = context.WithTimeout(ctx, time.Duration(job.TimeoutSeconds)*time.Second)
	}
	defer cancel()

	status := "success"
	errMsg := ""
	if runErr := fn(runCtx, *job); runErr != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			status = "timeout"
		} else {
			status = "failed"
		}
		errMsg = runErr.Error()
	}
	if err := store.FinishRun(ctx, runID, status, errMsg); err != nil {
		return nil, err
	}
	runs, err := store.ListRuns(ctx, job.ID, 1)
	if err != nil || len(runs) == 0 {
		return &Run{ID: runID, JobID: job.ID, Status: status}, err
	}
	return &runs[0], nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
