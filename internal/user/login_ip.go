package user

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/google/uuid"
)

// IPLoginLock 是仍处于临时锁定的登录来源。
type IPLoginLock struct {
	IP                  string
	FailedLoginAttempts int
	LockedUntil         time.Time
}

func validLoginIP(ip string) bool {
	return net.ParseIP(strings.TrimSpace(ip)) != nil
}

// IPLoginLockedUntil 返回来源仍有效的临时锁定截止时间；未锁定时返回 nil。
func (s *PostgresStore) IPLoginLockedUntil(ctx context.Context, tenantID, ip string) (*time.Time, error) {
	if _, err := uuid.Parse(tenantID); err != nil || !validLoginIP(ip) {
		return nil, ErrInvalidArgument
	}
	var until sql.NullTime
	err := s.db.QueryRowContext(ctx, `SELECT locked_until FROM login_ip_locks
WHERE tenant_id = $1::uuid AND client_ip = $2::inet
  AND locked_until IS NOT NULL AND locked_until > now()`, tenantID, strings.TrimSpace(ip)).Scan(&until)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("查询来源登录锁定失败: %w", err)
	}
	if !until.Valid {
		return nil, nil
	}
	value := until.Time.UTC()
	return &value, nil
}

// RecordIPLoginFailure 累计不存在用户的登录失败；达到阈值后锁定该来源。
// 返回值依次为失败次数、锁定截止时间、本次是否刚刚锁定。
func (s *PostgresStore) RecordIPLoginFailure(ctx context.Context, tenantID, ip string,
	maxAttempts int, lockDuration time.Duration) (int, *time.Time, bool, error) {
	if _, err := uuid.Parse(tenantID); err != nil || !validLoginIP(ip) || maxAttempts <= 0 || lockDuration <= 0 {
		return 0, nil, false, ErrInvalidArgument
	}
	var attempts int
	var until sql.NullTime
	err := s.db.QueryRowContext(ctx, `INSERT INTO login_ip_locks (tenant_id, client_ip, failed_login_attempts, locked_until)
VALUES ($1::uuid, $2::inet, 1, CASE WHEN 1 >= $3 THEN now() + make_interval(secs => $4::double precision) ELSE NULL END)
ON CONFLICT (tenant_id, client_ip) DO UPDATE SET
  failed_login_attempts = CASE
    WHEN login_ip_locks.locked_until IS NOT NULL AND login_ip_locks.locked_until <= now() THEN 1
    ELSE login_ip_locks.failed_login_attempts + 1
  END,
  locked_until = CASE
    WHEN (CASE
      WHEN login_ip_locks.locked_until IS NOT NULL AND login_ip_locks.locked_until <= now() THEN 1
      ELSE login_ip_locks.failed_login_attempts + 1
    END) >= $3 THEN now() + make_interval(secs => $4::double precision)
    WHEN login_ip_locks.locked_until IS NOT NULL AND login_ip_locks.locked_until <= now() THEN NULL
    ELSE login_ip_locks.locked_until
  END
RETURNING failed_login_attempts, locked_until`, tenantID, strings.TrimSpace(ip), maxAttempts, lockDuration.Seconds()).
		Scan(&attempts, &until)
	if err != nil {
		return 0, nil, false, fmt.Errorf("记录来源登录失败次数失败: %w", err)
	}
	if !until.Valid || !until.Time.After(time.Now()) {
		return attempts, nil, false, nil
	}
	value := until.Time.UTC()
	return attempts, &value, attempts == maxAttempts, nil
}

// ClearIPLoginFailures 在来源未被锁定时清除连续失败计数。
func (s *PostgresStore) ClearIPLoginFailures(ctx context.Context, tenantID, ip string) error {
	if _, err := uuid.Parse(tenantID); err != nil || !validLoginIP(ip) {
		return ErrInvalidArgument
	}
	_, err := s.db.ExecContext(ctx, `UPDATE login_ip_locks
SET failed_login_attempts = 0, locked_until = NULL
WHERE tenant_id = $1::uuid AND client_ip = $2::inet
  AND (locked_until IS NULL OR locked_until <= now())`, tenantID, strings.TrimSpace(ip))
	if err != nil {
		return fmt.Errorf("清除来源登录失败次数失败: %w", err)
	}
	return nil
}

// ListIPLoginLocks 返回租户内仍处于临时锁定的登录来源。
func (s *PostgresStore) ListIPLoginLocks(ctx context.Context, tenantID string) ([]IPLoginLock, error) {
	if _, err := uuid.Parse(tenantID); err != nil {
		return nil, ErrInvalidArgument
	}
	rows, err := s.db.QueryContext(ctx, `SELECT host(client_ip), failed_login_attempts, locked_until
FROM login_ip_locks
WHERE tenant_id = $1::uuid AND locked_until IS NOT NULL AND locked_until > now()
ORDER BY locked_until DESC, client_ip ASC
LIMIT 200`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("查询来源登录锁定失败: %w", err)
	}
	defer rows.Close()
	out := make([]IPLoginLock, 0)
	for rows.Next() {
		var item IPLoginLock
		if err := rows.Scan(&item.IP, &item.FailedLoginAttempts, &item.LockedUntil); err != nil {
			return nil, fmt.Errorf("读取来源登录锁定失败: %w", err)
		}
		item.LockedUntil = item.LockedUntil.UTC()
		out = append(out, item)
	}
	return out, rows.Err()
}

// ClearIPLoginLock 解除来源的临时登录锁定。
func (s *PostgresStore) ClearIPLoginLock(ctx context.Context, tenantID, ip string) (string, error) {
	if _, err := uuid.Parse(tenantID); err != nil || !validLoginIP(ip) {
		return "", ErrInvalidArgument
	}
	var cleared string
	err := s.db.QueryRowContext(ctx, `UPDATE login_ip_locks
SET failed_login_attempts = 0, locked_until = NULL
WHERE tenant_id = $1::uuid AND client_ip = $2::inet AND locked_until IS NOT NULL
RETURNING host(client_ip)`, tenantID, strings.TrimSpace(ip)).Scan(&cleared)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("解除来源登录锁定失败: %w", err)
	}
	return cleared, nil
}
