// Package tenant 提供可读的组织标识（slug）到租户 UUID 的解析。
package tenant

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrNotFound 表示组织不存在或已停用。
	ErrNotFound = errors.New("组织不存在")
	// ErrAmbiguous 表示未指定组织且存在多个可用组织。
	ErrAmbiguous = errors.New("存在多个可用组织，请指定组织代码")
)

// Tenant 是对外可见的最小组织视图。
type Tenant struct {
	ID   string
	Slug string
	Name string
}

// Store 抽象组织查询。
type Store interface {
	GetByID(ctx context.Context, id string) (*Tenant, error)
	GetBySlug(ctx context.Context, slug string) (*Tenant, error)
	Default(ctx context.Context) (*Tenant, error)
}

// PostgresStore 基于 database/sql 连接池查询组织。
type PostgresStore struct {
	db *sql.DB
}

// NewPostgresStore 使用进程内唯一连接池构造存储。
func NewPostgresStore(db *sql.DB) *PostgresStore {
	return &PostgresStore{db: db}
}

const getByIDQuery = `SELECT id::text, slug, name FROM tenants WHERE id = $1::uuid AND status = 'active'`

// GetByID 按租户标识查询启用中的组织；不存在或已停用统一返回 ErrNotFound。
func (s *PostgresStore) GetByID(ctx context.Context, id string) (*Tenant, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrNotFound
	}
	var t Tenant
	err := s.db.QueryRowContext(ctx, getByIDQuery, id).Scan(&t.ID, &t.Slug, &t.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询组织失败: %w", err)
	}
	return &t, nil
}

const getBySlugQuery = `SELECT id::text, slug, name FROM tenants WHERE lower(slug) = lower($1) AND status = 'active'`

// GetBySlug 按组织代码查询启用中的组织。
func (s *PostgresStore) GetBySlug(ctx context.Context, slug string) (*Tenant, error) {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return nil, ErrNotFound
	}
	var t Tenant
	err := s.db.QueryRowContext(ctx, getBySlugQuery, slug).Scan(&t.ID, &t.Slug, &t.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询组织失败: %w", err)
	}
	return &t, nil
}

const defaultQuery = `SELECT id::text, slug, name FROM tenants WHERE status = 'active' ORDER BY created_at, id LIMIT 2`

// Default 返回唯一启用的组织；没有组织返回 ErrNotFound，多于一个返回 ErrAmbiguous。
func (s *PostgresStore) Default(ctx context.Context) (*Tenant, error) {
	rows, err := s.db.QueryContext(ctx, defaultQuery)
	if err != nil {
		return nil, fmt.Errorf("查询组织失败: %w", err)
	}
	defer rows.Close()

	var found []Tenant
	for rows.Next() {
		var t Tenant
		if err := rows.Scan(&t.ID, &t.Slug, &t.Name); err != nil {
			return nil, fmt.Errorf("读取组织失败: %w", err)
		}
		found = append(found, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历组织失败: %w", err)
	}
	switch len(found) {
	case 0:
		return nil, ErrNotFound
	case 1:
		return &found[0], nil
	default:
		return nil, ErrAmbiguous
	}
}
