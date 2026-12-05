// Aggrelay API 进程入口。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/proc"

	"aggrelay/internal/app"
	"aggrelay/internal/config"
)

func main() {
	var configPath string
	flag.StringVar(&configPath, "config", "configs/aggrelay-api.yaml", "配置文件路径")
	flag.Parse()

	cfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := logx.SetUp(cfg.Log); err != nil {
		fmt.Fprintln(os.Stderr, "初始化日志失败:", err)
		os.Exit(1)
	}
	defer logx.Close()

	application, err := app.New(cfg)
	if err != nil {
		logx.Errorf("启动失败: %v", err)
		os.Exit(1)
	}

	// 保证 go-zero 内置信号处理不会早于应用关闭流程强制结束进程。
	proc.SetTimeToForceQuit(cfg.App.ShutdownTimeout() + 15*time.Second)

	if err := application.Run(context.Background()); err != nil {
		logx.Errorf("关闭过程中出现错误: %v", err)
		os.Exit(1)
	}
	logx.Info("已安全退出")
}
