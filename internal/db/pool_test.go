package db

import (
	"database/sql"
	"testing"

	"aggrelay/internal/config"
)

func TestApplyPoolSettings(t *testing.T) {
	conn, err := sql.Open("pgx", "postgres://user:pass@127.0.0.1:6432/aggrelay?sslmode=disable")
	if err != nil {
		t.Fatalf("打开连接池失败: %v", err)
	}
	defer conn.Close()

	conf := config.DatabaseConf{
		MaxOpenConns:           32,
		MaxIdleConns:           16,
		ConnMaxLifetimeSeconds: 1800,
		ConnMaxIdleTimeSeconds: 300,
	}
	ApplyPoolSettings(conn, conf)

	stats := conn.Stats()
	if stats.MaxOpenConnections != 32 {
		t.Fatalf("MaxOpenConns 期望 32，实际 %d", stats.MaxOpenConnections)
	}
}
