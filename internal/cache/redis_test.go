package cache

import (
	"testing"
	"time"

	"aggrelay/internal/config"
)

func TestNewAppliesBoundedOptions(t *testing.T) {
	conf := config.RedisConf{
		Host:           "127.0.0.1",
		Port:           6379,
		Username:       "aggrelay",
		DialTimeoutMs:  1000,
		ReadTimeoutMs:  800,
		WriteTimeoutMs: 800,
		MaxConcurrent:  64,
	}
	client, err := New(conf)
	if err != nil {
		t.Fatalf("创建客户端失败: %v", err)
	}
	defer client.Close()

	opts := client.Options()
	if opts.Addr != "127.0.0.1:6379" {
		t.Fatalf("Addr 期望 127.0.0.1:6379，实际 %s", opts.Addr)
	}
	if opts.PoolSize != 64 {
		t.Fatalf("PoolSize 期望 64，实际 %d", opts.PoolSize)
	}
	if opts.MaxRetries != 1 {
		t.Fatalf("MaxRetries 期望 1，实际 %d", opts.MaxRetries)
	}
	if opts.DialTimeout != time.Second {
		t.Fatalf("DialTimeout 期望 1s，实际 %v", opts.DialTimeout)
	}
	if opts.ReadTimeout != 800*time.Millisecond {
		t.Fatalf("ReadTimeout 期望 800ms，实际 %v", opts.ReadTimeout)
	}
	if opts.WriteTimeout != 800*time.Millisecond {
		t.Fatalf("WriteTimeout 期望 800ms，实际 %v", opts.WriteTimeout)
	}
}
