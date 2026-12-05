// Package db 管理进程内唯一的 database/sql 连接池。
package db

import (
	"context"
	"database/sql"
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
