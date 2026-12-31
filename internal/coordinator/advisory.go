// Package coordinator 提供多实例部署下的后台任务选主能力。
//
// 选用 PostgreSQL 会话级 advisory lock：锁与专用连接绑定，连接断开时由数据库自动释放，
// 不依赖额外组件，也不需要租约表。持锁实例才运行清理、对账与 Outbox Worker。
package coordinator

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
)

// DefaultLockID 是母版固定的 advisory lock 标识（ASCII "Aggrelay" 的十六进制）。
// 同一数据库内所有实例必须共用该值；派生平台如需隔离多套后台任务可传入不同标识。
const DefaultLockID int64 = 0x41676772656c6179

const defaultRenewInterval = 5 * time.Second

var (
	// ErrNotLeader 表示本实例未取得领导权，属于正常的多实例分工，不应导致进程退出。
	ErrNotLeader = errors.New("本实例未获得后台任务领导权")
	// ErrNotHolding 表示当前并未持锁却尝试保活或释放。
	ErrNotHolding = errors.New("当前实例未持有领导权")
)

// LeaderElector 在单个专用数据库连接上持有会话级 advisory lock。
// 不能用 *sql.DB 直接执行 pg_advisory_lock：连接池会在两次查询间换连接，锁随即失效。
type LeaderElector struct {
	db     *sql.DB
	lockID int64

	mu     sync.Mutex
	conn   *sql.Conn
	leader bool
}

// New 构造选主器；lockID 为 0 时使用母版默认值。
func New(db *sql.DB, lockID int64) (*LeaderElector, error) {
	if db == nil {
		return nil, errors.New("选主需要非空数据库连接池")
	}
	if lockID == 0 {
		lockID = DefaultLockID
	}
	return &LeaderElector{db: db, lockID: lockID}, nil
}

// LockID 返回当前使用的锁标识，供观测与排障。
func (e *LeaderElector) LockID() int64 { return e.lockID }

// Acquire 尝试取得领导权。已持锁时是幂等的；未取得时立即释放专用连接，不占用连接池。
func (e *LeaderElector) Acquire(ctx context.Context) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.leader {
		return true, nil
	}
	conn, err := e.db.Conn(ctx)
	if err != nil {
		return false, fmt.Errorf("获取选主专用连接失败: %w", err)
	}
	var acquired bool
	if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", e.lockID).Scan(&acquired); err != nil {
		_ = conn.Close()
		return false, fmt.Errorf("申请 advisory lock 失败: %w", err)
	}
	if !acquired {
		_ = conn.Close()
		return false, nil
	}
	e.conn = conn
	e.leader = true
	return true, nil
}

// IsLeader 报告当前是否持有领导权。
func (e *LeaderElector) IsLeader() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.leader
}

// Renew 通过在同一连接上执行轻量查询保活；连接被中间件断开即视为失去领导权。
// 失去领导权时立即释放连接，让其它实例可以接管。
func (e *LeaderElector) Renew(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.leader || e.conn == nil {
		return ErrNotHolding
	}
	var probe int
	if err := e.conn.QueryRowContext(ctx, "SELECT 1").Scan(&probe); err != nil {
		_ = e.conn.Close()
		e.conn = nil
		e.leader = false
		return fmt.Errorf("领导权保活失败: %w", err)
	}
	return nil
}

// Release 主动释放 advisory lock 并归还专用连接；未持锁时是空操作。
func (e *LeaderElector) Release() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.leader || e.conn == nil {
		return nil
	}
	_, err := e.conn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", e.lockID)
	_ = e.conn.Close()
	e.conn = nil
	e.leader = false
	return err
}

// LeaderContext 同步尝试取得领导权，并返回一个「仅在持锁期间有效」的上下文。
// 后台协程持续保活；一旦保活失败或父上下文取消，立即取消返回上下文并释放锁，
// 使所有以该上下文为父的后台任务自行退出。未取得领导权时返回 ErrNotLeader。
func (e *LeaderElector) LeaderContext(ctx context.Context, renewInterval time.Duration) (context.Context, error) {
	acquired, err := e.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	if !acquired {
		return nil, ErrNotLeader
	}
	if renewInterval <= 0 {
		renewInterval = defaultRenewInterval
	}
	leaderCtx, cancel := context.WithCancel(ctx)
	go func() {
		defer cancel()
		defer func() { _ = e.Release() }()
		defer func() {
			if p := recover(); p != nil {
				logx.Errorf("advisory lock 保活协程 panic: %v", p)
			}
		}()
		ticker := time.NewTicker(renewInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-leaderCtx.Done():
				return
			case <-ticker.C:
				if err := e.Renew(ctx); err != nil {
					return
				}
			}
		}
	}()
	return leaderCtx, nil
}
