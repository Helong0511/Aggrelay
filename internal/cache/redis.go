// Package cache 封装 Redis 客户端，提供短超时、有界连接与有限重试。
//
// 客户端面向 redis.UniversalClient，因此 single / sentinel / cluster 三种拓扑
// 共用同一套业务代码；具体拓扑由配置中的 Redis.Mode 决定。
package cache

import (
	"context"
	"fmt"
	"strings"

	"github.com/redis/go-redis/v9"

	"aggrelay/internal/config"
)

// Client 是进程内共享的 Redis 客户端。
type Client struct {
	universal redis.UniversalClient
	// opts 保存 single 模式下的原始参数，供诊断与既有测试读取。
	opts *redis.Options
}

// New 按部署模式创建客户端，此时不建立网络连接。
func New(c config.RedisConf) (*Client, error) {
	base := &redis.Options{
		Addr:         c.Addr(),
		Username:     c.Username,
		Password:     c.Password(),
		DialTimeout:  c.DialTimeout(),
		ReadTimeout:  c.ReadTimeout(),
		WriteTimeout: c.WriteTimeout(),
		PoolSize:     c.MaxConcurrent,
		// 仅重试一次，且使用 go-redis 默认的指数退避与抖动。
		MaxRetries: 1,
	}
	result := &Client{opts: base}
	mode := strings.ToLower(strings.TrimSpace(c.Mode))
	switch mode {
	case "", "single":
		result.universal = redis.NewClient(base)
	case "sentinel":
		if strings.TrimSpace(c.MasterName) == "" {
			return nil, fmt.Errorf("Redis sentinel 模式必须配置 MasterName")
		}
		result.universal = redis.NewFailoverClient(&redis.FailoverOptions{
			MasterName:    c.MasterName,
			SentinelAddrs: c.Addresses(),
			Username:      c.Username,
			Password:      c.Password(),
			DialTimeout:   c.DialTimeout(),
			ReadTimeout:   c.ReadTimeout(),
			WriteTimeout:  c.WriteTimeout(),
			PoolSize:      c.MaxConcurrent,
			MaxRetries:    1,
		})
	case "cluster":
		result.universal = redis.NewClusterClient(&redis.ClusterOptions{
			Addrs:        c.Addresses(),
			Username:     c.Username,
			Password:     c.Password(),
			DialTimeout:  c.DialTimeout(),
			ReadTimeout:  c.ReadTimeout(),
			WriteTimeout: c.WriteTimeout(),
			PoolSize:     c.MaxConcurrent,
			MaxRetries:   1,
		})
	default:
		return nil, fmt.Errorf("不受支持的 Redis Mode %q，可选: single, sentinel, cluster", c.Mode)
	}
	return result, nil
}

// Ping 检查 Redis 可用性，失败由调用方决定降级策略。
func (c *Client) Ping(ctx context.Context) error {
	return c.universal.Ping(ctx).Err()
}

// Options 返回实际生效的客户端参数，供诊断和测试使用。
// 非 single 模式下返回基础参数，节点列表应通过配置查询。
func (c *Client) Options() *redis.Options { return c.opts }

// EvalInt 执行 Lua 脚本并返回整型结果，供限流等需要原子判定的场景使用。
// 脚本与命令的超时由客户端读写超时约束。
func (c *Client) EvalInt(ctx context.Context, script string, keys []string, args ...any) (int, error) {
	return c.universal.Eval(ctx, script, keys, args...).Int()
}

// Close 关闭客户端及其连接。
func (c *Client) Close() error { return c.universal.Close() }
