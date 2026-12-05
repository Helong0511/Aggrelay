package app

import (
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
)

func TestProbeListenAddrFreePort(t *testing.T) {
	// 先取一个空闲端口并释放，再探测其可用。
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("分配临时端口失败: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatalf("释放临时端口失败: %v", err)
	}

	if err := probeListenAddr("127.0.0.1", port); err != nil {
		t.Fatalf("空闲端口探测不应失败: %v", err)
	}
}

func TestProbeListenAddrOccupiedPort(t *testing.T) {
	// 保持监听不释放，同一端口再探测必须失败。
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("分配临时端口失败: %v", err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port

	err = probeListenAddr("127.0.0.1", port)
	if err == nil {
		t.Fatal("被占用端口探测应返回错误")
	}
	if !strings.Contains(err.Error(), "监听地址") || !strings.Contains(err.Error(), strconv.Itoa(port)) {
		t.Fatalf("错误信息应包含监听地址与端口，实际: %v", err)
	}
}

func TestRunRejectsOccupiedPort(t *testing.T) {
	// 端口被占用时 Run 应返回错误而非让 go-zero panic 退出。
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("分配临时端口失败: %v", err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port

	a := newTestApp(nil, nil, nil, nil)
	a.cfg.Host = "127.0.0.1"
	a.cfg.Port = port

	if err := a.Run(context.Background()); err == nil {
		t.Fatal("端口占用时 Run 应返回错误")
	}
}
