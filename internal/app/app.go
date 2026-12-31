// Package app 组装配置、日志、连接池、HTTP 服务与关闭顺序。
//
// 装配按「档位 Profile + 功能集 Features + 适配器 Adapters」驱动：
// 同一套模块代码，通过配置裁剪出 L1～L4 不同形态，默认（空配置）等价于原始 L2 全功能基线。
package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"sync"
	"syscall"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest"

	"aggrelay/internal/cache"
	"aggrelay/internal/config"
	"aggrelay/internal/platform/module"
)

// stopper 抽象 HTTP 服务的关闭能力，便于测试关闭顺序。
type stopper interface {
	Shutdown(ctx context.Context) error
}

// closer 抽象可关闭资源。
type closer interface {
	Close() error
}

// resourceCloser 把释放函数适配为 closer。
type resourceCloser func() error

// Close 实现 closer 接口，执行构造时传入的释放函数。
func (f resourceCloser) Close() error { return f() }

// App 持有进程内全部长生命周期资源。
type App struct {
	cfg         *config.Config
	server      *rest.Server
	httpSrv     stopper
	cache       closer
	database    closer
	stopCleanup context.CancelFunc
	modules     *module.Registry
	enabledMods []string
	moduleGate  *module.Gate
	// background 跟踪全部后台协程。关闭时先取消 cleanupCtx 再 Wait；
	// 等待超过 ShutdownTimeout 会记录错误并继续释放缓存与数据库连接池，避免永远阻塞。
	background sync.WaitGroup
}

// New 按档位与功能集初始化连接池、缓存客户端与路由。数据库不可用时快速失败。

// New 按资源生命周期顺序装配应用；任一阶段失败由 startup.rollbackOnFailure 逆序回滚。
func New(cfg *config.Config) (*App, error) {
	s, err := newStartup(cfg)
	if err != nil {
		return nil, err
	}
	defer s.rollbackOnFailure()
	if err := s.initConnections(); err != nil {
		return nil, err
	}
	if err := s.initIdentity(); err != nil {
		return nil, err
	}
	if err := s.initInfrastructure(); err != nil {
		return nil, err
	}
	if err := s.initBusiness(); err != nil {
		return nil, err
	}
	if err := s.initRuntime(); err != nil {
		return nil, err
	}
	return s.finish()
}

// startBackground 登记并启动一个后台协程。
// run 必须在 ctx 取消后尽快返回：shutdown 先取消 ctx 再等待 background，
// 超时后只记录错误并继续释放资源，因此 run 不得持有不可中断的阻塞调用。
func (a *App) startBackground(ctx context.Context, run func(context.Context)) {
	a.background.Add(1)
	go func() {
		defer a.background.Done()
		defer func() {
			if p := recover(); p != nil {
				logx.WithContext(ctx).Errorf("后台任务 panic: %v\n%s", p, debug.Stack())
			}
		}()
		run(ctx)
	}()
}

// Run 启动 HTTP 服务并阻塞，直到收到信号或上下文取消。
func (a *App) Run(ctx context.Context) error {
	// go-zero 对启动失败会直接 panic 退出（rest/server.go handleError），
	// 先探测监听地址，把最常见的端口占用转为可读错误返回。
	if err := probeListenAddr(a.cfg.Host, a.cfg.Port); err != nil {
		return err
	}
	// StartWithOpts 会阻塞，且启动失败时 go-zero 直接 panic，因此必须放在独立协程。
	// started 传递启动结果：既确认 *http.Server 已注入 a.httpSrv（否则 shutdown 会跳过
	// HTTP 优雅关闭），也把 panic 转成可读错误，避免主协程永久等待未关闭的 channel；
	// serveErr 用于在运行期 panic 时主动唤醒主协程进入优雅关闭，避免留下僵尸进程。
	started := make(chan error, 1)
	serveErr := make(chan error, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				err := fmt.Errorf("HTTP 服务 panic: %v\n%s", p, debug.Stack())
				select {
				case started <- err:
				default:
					select {
					case serveErr <- err:
					default:
					}
				}
			} else {
				select {
				case started <- nil:
				default:
				}
			}
		}()
		a.server.StartWithOpts(func(svr *http.Server) {
			svr.ReadHeaderTimeout = a.cfg.App.ReadHeaderTimeout()
			svr.IdleTimeout = a.cfg.App.IdleTimeout()
			svr.MaxHeaderBytes = a.cfg.App.MaxHeaderBytes
			a.httpSrv = svr
		})
	}()
	if err := <-started; err != nil {
		return err
	}
	logx.Infof("HTTP 服务启动中: %s:%d", a.cfg.Host, a.cfg.Port)

	signalCh := make(chan os.Signal, 1)
	signal.Notify(signalCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signalCh)

	var runErr error
	select {
	case <-ctx.Done():
		logx.Info("收到上下文取消，开始关闭")
	case sig := <-signalCh:
		logx.Infof("收到信号 %s，开始关闭", sig)
	case runErr = <-serveErr:
		logx.Errorf("HTTP 服务异常退出，开始关闭: %v", runErr)
	}
	if err := a.shutdown(); err != nil {
		return errors.Join(runErr, err)
	}
	return runErr
}

// shutdown 按固定顺序释放资源：HTTP 在途请求、后台协程、缓存、数据库。
func (a *App) shutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), a.cfg.App.ShutdownTimeout())
	defer cancel()

	var errs []error
	if a.httpSrv != nil {
		if err := a.httpSrv.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("停止 HTTP 服务失败: %w", err))
		}
	}
	if a.stopCleanup != nil {
		a.stopCleanup()
	}
	// Wait 可能长时间阻塞，放入独立协程由 ShutdownTimeout 统一截断，
	// 避免单个后台任务卡住导致缓存与数据库连接池永远无法释放。
	backgroundDone := make(chan struct{})
	go func() {
		a.background.Wait()
		close(backgroundDone)
	}()
	select {
	case <-backgroundDone:
	case <-ctx.Done():
		errs = append(errs, fmt.Errorf("等待后台任务退出: %w", ctx.Err()))
	}
	if a.modules != nil {
		if err := a.modules.RunStop(ctx, a.enabledMods); err != nil {
			errs = append(errs, fmt.Errorf("停止模块失败: %w", err))
		}
	}
	if a.cache != nil {
		if err := a.cache.Close(); err != nil {
			errs = append(errs, fmt.Errorf("关闭缓存失败: %w", err))
		}
	}
	if a.database != nil {
		if err := a.database.Close(); err != nil {
			errs = append(errs, fmt.Errorf("关闭数据库连接池失败: %w", err))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	logx.Info("资源已按顺序关闭")
	return nil
}

// probeListenAddr 探测监听地址是否可用。探测与正式启动之间仍存在极小竞争窗口，
// 若其间地址被抢占，go-zero 仍会 panic，此处只消除最常见的端口占用误用。
func probeListenAddr(host string, port int) error {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("监听地址 %s 失败，端口可能被占用: %w", addr, err)
	}
	return listener.Close()
}

type dbChecker struct {
	conn *sql.DB
}

// Name 实现 httpx.Checker，返回就绪探针使用的依赖名。
func (dbChecker) Name() string { return "postgres" }

// Required 实现 httpx.Checker：数据库是必需依赖，故障时 readyz 必须判定为未就绪。
func (dbChecker) Required() bool { return true }

// Check 实现 httpx.Checker，用 PingContext 验证连接池可用。
func (c dbChecker) Check(ctx context.Context) error { return c.conn.PingContext(ctx) }

type redisChecker struct {
	client *cache.Client
}

// Name 实现 httpx.Checker，返回就绪探针使用的依赖名。
func (redisChecker) Name() string { return "redis" }

// Required 实现 httpx.Checker：Redis 仅承担缓存与共享限流，限流器自带进程内降级与熔断，
// 故障时允许降级，不阻断就绪判定；降级次数应由监控指标另行观察。
func (redisChecker) Required() bool { return false }

// Check 实现 httpx.Checker，用 Ping 验证缓存客户端连通性。
func (c redisChecker) Check(ctx context.Context) error { return c.client.Ping(ctx) }
