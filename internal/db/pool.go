// Package db 管理进程内唯一的 database/sql 连接池。
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"aggrelay/internal/config"
)

// Pool 包装唯一的 *sql.DB，禁止在请求中新建连接池。
type Pool struct {
	conn *sql.DB
}

// Open 创建连接池并执行一次带超时的连通性检查。
func Open(ctx context.Context, c config.DatabaseConf) (*Pool, error) {
	conn, err := sql.Open("pgx", c.DSN())
	if err != nil {
		return nil, fmt.Errorf("创建数据库连接池失败: %w", err)
	}
	ApplyPoolSettings(conn, c)

	pingCtx, cancel := context.WithTimeout(ctx, c.ConnectTimeout())
	defer cancel()
	if err := conn.PingContext(pingCtx); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("数据库连通性检查失败: %w", err)
	}
	return &Pool{conn: conn}, nil
}

// ApplyPoolSettings 将预算中的连接池参数应用到 *sql.DB。
func ApplyPoolSettings(conn *sql.DB, c config.DatabaseConf) {
	conn.SetMaxOpenConns(c.MaxOpenConns)
	conn.SetMaxIdleConns(c.MaxIdleConns)
	conn.SetConnMaxLifetime(time.Duration(c.ConnMaxLifetimeSeconds) * time.Second)
	conn.SetConnMaxIdleTime(time.Duration(c.ConnMaxIdleTimeSeconds) * time.Second)
}

// DB 返回底层连接池，供后续 GORM 复用同一实例。
func (p *Pool) DB() *sql.DB { return p.conn }

// PingContext 检查数据库可用性。
func (p *Pool) PingContext(ctx context.Context) error { return p.conn.PingContext(ctx) }

// Stats 返回连接池统计，用于监控 InUse、Idle、WaitCount 与 WaitDuration。
func (p *Pool) Stats() sql.DBStats { return p.conn.Stats() }

// Close 关闭连接池。
func (p *Pool) Close() error { return p.conn.Close() }

// Router 把写流量与读流量导向不同连接池。
// 未配置读副本时 Reader 回退 Writer，因此 L1/L2 行为与单池完全一致。
type Router struct {
	writer *sql.DB
	reader *sql.DB
}

// NewRouter 构造路由；主库连接池不能为空。
func NewRouter(writer, reader *sql.DB) (*Router, error) {
	if writer == nil {
		return nil, errors.New("主库连接池不能为空")
	}
	return &Router{writer: writer, reader: reader}, nil
}

// Writer 返回主库连接池。写路径（Outbox 领取、幂等占位、状态流转）必须使用它。
func (r *Router) Writer() *sql.DB { return r.writer }

// Reader 返回读副本连接池，未配置时回退主库。
func (r *Router) Reader() *sql.DB {
	if r.reader != nil {
		return r.reader
	}
	return r.writer
}

// HasReadReplica 报告是否配置了独立读副本。
func (r *Router) HasReadReplica() bool { return r.reader != nil }

// Close 关闭主库与读副本连接池，错误合并返回。
func (r *Router) Close() error {
	var errs []error
	if err := r.writer.Close(); err != nil {
		errs = append(errs, fmt.Errorf("关闭主库连接池失败: %w", err))
	}
	if r.reader != nil {
		if err := r.reader.Close(); err != nil {
			errs = append(errs, fmt.Errorf("关闭读副本连接池失败: %w", err))
		}
	}
	return errors.Join(errs...)
}

// OpenRouter 按配置创建主库连接池，并在配置读副本时额外创建读连接池。
// 两个池都执行带超时的连通性检查，任一失败即全部释放。
func OpenRouter(ctx context.Context, c config.DatabaseConf) (*Router, error) {
	primary, err := Open(ctx, c)
	if err != nil {
		return nil, err
	}
	readDSN := c.ReadDSN()
	if readDSN == "" {
		return NewRouter(primary.DB(), nil)
	}
	reader, err := sql.Open("pgx", readDSN)
	if err != nil {
		_ = primary.Close()
		return nil, fmt.Errorf("创建读副本连接池失败: %w", err)
	}
	ApplyPoolSettings(reader, c)
	pingCtx, cancel := context.WithTimeout(ctx, c.ConnectTimeout())
	defer cancel()
	if err := reader.PingContext(pingCtx); err != nil {
		_ = reader.Close()
		_ = primary.Close()
		return nil, fmt.Errorf("读副本连通性检查失败: %w", err)
	}
	return NewRouter(primary.DB(), reader)
}
