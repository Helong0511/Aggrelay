// Package versioncheck 在启动时核对核心版本与关键迁移是否已应用。
package versioncheck

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"aggrelay/internal/coreversion"
)

// requiredV2Migrations 是核心能力依赖的迁移版本（文件名去 .sql；包内只读）。
var requiredV2Migrations = []string{
	"0026_v2_core_settings_scheduler_api",
	"0027_user_lifecycle",
	"0028_userlife_unfreeze_job",
	"0029_permission_code_view_and_module_contrib",
	"0030_openapi_key_owner",
	"0031_scheduler_job_delete_permission",
	"0032_resource_schedule",
}

// RequiredV2Migrations 返回必需迁移版本列表的独立副本，避免调用方改写共享表。
func RequiredV2Migrations() []string {
	return append([]string(nil), requiredV2Migrations...)
}

// Report 是启动版本核对结果。
type Report struct {
	Product      string   `json:"product"`
	CoreVersion  string   `json:"core_version"`
	Codename     string   `json:"codename"`
	Missing      []string `json:"missing,omitempty"`
	AppliedCount int      `json:"applied_count"`
}

// Check 核对 schema_migrations 是否包含 required；required 为空时使用 RequiredV2Migrations。
func Check(ctx context.Context, db *sql.DB, required []string) (*Report, error) {
	if db == nil {
		return nil, fmt.Errorf("数据库连接不能为空")
	}
	if len(required) == 0 {
		required = RequiredV2Migrations()
	}
	report := &Report{
		Product:     coreversion.Product,
		CoreVersion: coreversion.Core,
		Codename:    coreversion.Codename,
	}
	var total int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&total); err != nil {
		return nil, fmt.Errorf("读取迁移台账失败: %w", err)
	}
	report.AppliedCount = total

	for _, version := range required {
		version = strings.TrimSpace(version)
		if version == "" {
			continue
		}
		var one int
		err := db.QueryRowContext(ctx,
			`SELECT 1 FROM schema_migrations WHERE version = $1`, version).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			report.Missing = append(report.Missing, version)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("检查迁移 %s 失败: %w", version, err)
		}
	}
	if len(report.Missing) > 0 {
		return report, fmt.Errorf("缺少必需迁移 %v（当前核心 %s），请先执行 aggrelay-migrate",
			report.Missing, coreversion.Core)
	}
	return report, nil
}
