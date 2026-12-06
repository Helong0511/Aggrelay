package db

import (
	"database/sql"
	"testing"
)

func openStub(t *testing.T) *sql.DB {
	t.Helper()
	conn, err := sql.Open("pgx", "postgres://u:p@127.0.0.1:6432/db")
	if err != nil {
		t.Fatalf("构造连接池失败: %v", err)
	}
	return conn
}

func TestNewRouterRejectsNilWriter(t *testing.T) {
	if _, err := NewRouter(nil, nil); err == nil {
		t.Fatal("主库连接池为空应被拒绝")
	}
}

func TestRouterFallsBackToWriter(t *testing.T) {
	writer := openStub(t)
	router, err := NewRouter(writer, nil)
	if err != nil {
		t.Fatalf("构造路由失败: %v", err)
	}
	defer router.Close()
	if router.Reader() != writer || router.Writer() != writer {
		t.Fatal("未配置读副本时 Reader 必须回退 Writer")
	}
	if router.HasReadReplica() {
		t.Fatal("未配置读副本时 HasReadReplica 应为 false")
	}
}

func TestRouterUsesReadReplica(t *testing.T) {
	writer := openStub(t)
	reader := openStub(t)
	router, err := NewRouter(writer, reader)
	if err != nil {
		t.Fatalf("构造路由失败: %v", err)
	}
	defer router.Close()
	if router.Reader() != reader || router.Writer() != writer {
		t.Fatal("读写连接未按预期分离")
	}
	if !router.HasReadReplica() {
		t.Fatal("配置读副本后 HasReadReplica 应为 true")
	}
}
