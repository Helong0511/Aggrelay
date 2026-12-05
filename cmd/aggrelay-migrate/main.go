// Aggrelay 数据库迁移命令：按文件名顺序幂等执行 deploy/migrations/*.sql，
// 并在 schema_migrations 记录版本与校验和。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"aggrelay/internal/config"
	"aggrelay/internal/db"
	"aggrelay/internal/migrate"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "迁移失败:", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		configPath string
		dir        string
		dryRun     bool
	)
	flag.StringVar(&configPath, "config", "configs/aggrelay-api.yaml", "配置文件路径")
	flag.StringVar(&dir, "dir", "deploy/migrations", "迁移文件目录")
	flag.BoolVar(&dryRun, "dry-run", false, "仅列出待应用迁移，不写入数据库")
	flag.Parse()

	database, err := config.LoadDatabase(configPath)
	if err != nil {
		return err
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, database)
	if err != nil {
		return err
	}
	defer func() { _ = pool.Close() }()

	runner, err := migrate.NewRunner(pool.DB())
	if err != nil {
		return err
	}
	result, err := runner.Run(ctx, dir, dryRun)
	if err != nil {
		return err
	}

	if dryRun {
		if len(result.Pending) == 0 {
			fmt.Println("所有迁移均已应用")
			return nil
		}
		fmt.Printf("待应用迁移 %d 个: %s\n", len(result.Pending), strings.Join(result.Pending, ", "))
		return nil
	}

	fmt.Printf("迁移完成：本次应用 %d 个，跳过 %d 个\n", len(result.Applied), len(result.Skipped))
	for _, version := range result.Applied {
		fmt.Printf("  已应用 %s\n", version)
	}
	return nil
}
