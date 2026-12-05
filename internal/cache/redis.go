// Package cache 封装 Redis 客户端，提供短超时、有界连接与有限重试。
package cache

import (
	"context"

	"github.com/redis/go-redis/v9"

	"aggrelay/internal/config"
)

// Client 是进程内共享的 Redis 客户端。
type Client struct {
	rdb *redis.Client
}

// New 创建客户端，此时不建立网络连接。
func New(c config.RedisConf) (*Client, error) {
	rdb := redis.NewClient(&redis.Options{
		Addr:         c.Addr(),
		Username:     c.Username,
		Password:     c.Password(),
		DialTimeout:  c.DialTimeout(),
		ReadTimeout:  c.ReadTimeout(),
		WriteTimeout: c.WriteTimeout(),
		PoolSize:     c.MaxConcurrent,
		// 仅重试一次，且使用 go-redis 默认的指数退避与抖动。
		MaxRetries: 1,
	})
	return &Client{rdb: rdb}, nil
}

// Ping 检查 Redis 可用性，失败由调用方决定降级策略。
func (c *Client) Ping(ctx context.Context) error {
	return c.rdb.Ping(ctx).Err()
}

// Options 返回实际生效的客户端参数，供诊断和测试使用。
func (c *Client) Options() *redis.Options { return c.rdb.Options() }

// EvalInt 执行 Lua 脚本并返回整型结果，供限流等需要原子判定的场景使用。
// 脚本与命令的超时由客户端读写超时约束。
func (c *Client) EvalInt(ctx context.Context, script string, keys []string, args ...any) (int, error) {
	return c.rdb.Eval(ctx, script, keys, args...).Int()
}

// Close 关闭客户端及其连接。
func (c *Client) Close() error { return c.rdb.Close() }
