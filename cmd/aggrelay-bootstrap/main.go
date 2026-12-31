// Aggrelay 离线引导命令：创建或复用首个管理员并授予最小管理权限。
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"aggrelay/internal/authz"
	"aggrelay/internal/bootstrap"
	"aggrelay/internal/config"
	"aggrelay/internal/db"
	"aggrelay/internal/user"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	var (
		configPath        string
		tenantID          string
		username          string
		role              string
		passwordFromStdin bool
	)
	flag.StringVar(&configPath, "config", "configs/aggrelay-api.yaml", "配置文件路径")
	flag.StringVar(&tenantID, "tenant", "", "租户 UUID（必填）")
	flag.StringVar(&username, "username", "", "首个管理员用户名（必填）")
	flag.StringVar(&role, "role", bootstrap.DefaultRoleName, "管理员角色名")
	flag.BoolVar(&passwordFromStdin, "password-stdin", false,
		"从标准输入读取一行作为密码；仅创建新用户时需要")
	flag.Parse()

	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(username) == "" {
		return fmt.Errorf("必须提供 -tenant 与 -username")
	}

	password := ""
	if passwordFromStdin {
		line, err := readPasswordLine(os.Stdin)
		if err != nil {
			return fmt.Errorf("读取密码失败: %w", err)
		}
		password = line
	}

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

	enforcer, err := authz.NewWithAdapter(authz.NewSQLAdapter(ctx, pool.DB()))
	if err != nil {
		return err
	}
	result, err := bootstrap.Run(ctx, user.NewPostgresStore(pool.DB()), enforcer, bootstrap.Options{
		TenantID: tenantID,
		Username: username,
		Password: password,
		Role:     role,
	})
	if err != nil {
		return err
	}
	fmt.Printf("引导完成：tenant=%s user=%s username=%s role=%s 新建用户=%t 授权数=%d\n",
		result.TenantID, result.UserID, result.Username, result.Role, result.Created, result.Granted)
	return nil
}

// readPasswordLine 读取一行密码，只裁剪行尾换行符，保留密码中的空格。
func readPasswordLine(r io.Reader) (string, error) {
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}
