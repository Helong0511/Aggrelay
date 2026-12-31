package authz

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/casbin/casbin/v3/model"
	"github.com/casbin/casbin/v3/persist"

	"aggrelay/internal/db"
)

// policyColumnCount 固定策略列数，与迁移脚本中的 v0..v5 对齐。
const policyColumnCount = 6

// SQLAdapter 将 Casbin 策略持久化到 PostgreSQL 的 casbin_rule 表。
// 所有租户共用同一张表，租户隔离依赖模型中的 domain 匹配，而非物理分表。
type SQLAdapter struct {
	ctx     context.Context
	db      *sql.DB
	version *PolicyVersion
}

// 编译期确认 SQLAdapter 满足 Casbin 适配器接口。
var _ persist.Adapter = (*SQLAdapter)(nil)

// NewSQLAdapter 使用进程内唯一连接池构造策略适配器。
// ctx 来自启动/同步链路，用于为 Casbin 无 ctx 的 Adapter 接口提供可取消、
// 可携带追踪信息的 I/O 上下文；不得传入 nil。
func NewSQLAdapter(ctx context.Context, db *sql.DB) *SQLAdapter {
	return &SQLAdapter{ctx: ctx, db: db, version: NewPolicyVersion(db)}
}

// PolicyVersion 返回适配器使用的数据库版本存储。
func (a *SQLAdapter) PolicyVersion() *PolicyVersion { return a.version }

const loadPolicyQuery = `SELECT ptype, v0, v1, v2, v3, v4, v5 FROM casbin_rule ORDER BY id`

// LoadPolicy 从数据库加载全部策略到模型。空表视为没有任何策略，返回 nil。
func (a *SQLAdapter) LoadPolicy(m model.Model) error {
	rows, err := a.db.QueryContext(a.ctx, loadPolicyQuery)
	if err != nil {
		return fmt.Errorf("加载 Casbin 策略失败: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			ptype string
			vals  [policyColumnCount]string
		)
		if err := rows.Scan(&ptype, &vals[0], &vals[1], &vals[2], &vals[3], &vals[4], &vals[5]); err != nil {
			return fmt.Errorf("读取 Casbin 策略失败: %w", err)
		}
		rule := make([]string, 0, policyColumnCount+1)
		rule = append(rule, ptype)
		rule = append(rule, vals[:]...)
		// 裁剪尾部空列，保证与运行时新增、撤销策略时的字段数量一致。
		end := len(rule)
		for end > 1 && rule[end-1] == "" {
			end--
		}
		if err := persist.LoadPolicyArray(rule[:end], m); err != nil {
			return fmt.Errorf("解析 Casbin 策略失败: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("遍历 Casbin 策略失败: %w", err)
	}
	return nil
}

// SavePolicy 在单个事务内「清空 + 重写」全部策略，保证并发读者不会看到半套策略。
// 失败路径依靠 defer Rollback 回滚已写入的行，Commit 成功后的 Rollback 无副作用。
func (a *SQLAdapter) SavePolicy(m model.Model) error {
	ctx := a.ctx
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启策略保存事务失败: %w", err)
	}
	// Commit 成功后 Rollback 无副作用；失败路径依靠它回滚已写入的行。
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM casbin_rule`); err != nil {
		return fmt.Errorf("清空 Casbin 策略失败: %w", err)
	}
	// 按 ptype 分组批量写入：策略数量 n 时往返次数恒定为 p/g 分组数（≤2），
	// 而非逐条 Exec 的 n 次。
	for _, sec := range []string{"p", "g"} {
		for ptype, ast := range m[sec] {
			if len(ast.Policy) == 0 {
				continue
			}
			cols := [policyColumnCount + 1][]string{
				make([]string, 0, len(ast.Policy)),
				make([]string, 0, len(ast.Policy)),
				make([]string, 0, len(ast.Policy)),
				make([]string, 0, len(ast.Policy)),
				make([]string, 0, len(ast.Policy)),
				make([]string, 0, len(ast.Policy)),
				make([]string, 0, len(ast.Policy)),
			}
			for _, rule := range ast.Policy {
				args, err := buildInsertArgs(ptype, rule)
				if err != nil {
					return err
				}
				for i, arg := range args {
					value, ok := arg.(string)
					if !ok {
						return fmt.Errorf("Casbin 策略字段类型异常: 列 %d", i)
					}
					cols[i] = append(cols[i], value)
				}
			}
			if _, err := tx.ExecContext(ctx, batchInsertPoliciesQuery,
				db.TextArray(cols[0]), db.TextArray(cols[1]), db.TextArray(cols[2]),
				db.TextArray(cols[3]), db.TextArray(cols[4]), db.TextArray(cols[5]),
				db.TextArray(cols[6])); err != nil {
				return fmt.Errorf("保存 Casbin 策略失败: %w", err)
			}
		}
	}
	if _, err := a.version.BumpTx(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交策略保存事务失败: %w", err)
	}
	return nil
}

const insertPolicyQuery = `INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5)
VALUES ($1, $2, $3, $4, $5, $6, $7)`

const batchInsertPoliciesQuery = `INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5)
SELECT ptype, v0, v1, v2, v3, v4, v5
FROM unnest($1::text[], $2::text[], $3::text[], $4::text[], $5::text[], $6::text[], $7::text[])
  AS t(ptype, v0, v1, v2, v3, v4, v5)`

// AddPolicy 增量写入单条策略，对应 Casbin 的 Auto-Save。
func (a *SQLAdapter) AddPolicy(_ string, ptype string, rule []string) error {
	args, err := buildInsertArgs(ptype, rule)
	if err != nil {
		return err
	}
	if err := a.execVersioned(a.ctx, insertPolicyQuery, args...); err != nil {
		return fmt.Errorf("新增 Casbin 策略失败: %w", err)
	}
	return nil
}

// RemovePolicy 删除与给定字段完全匹配的单条策略。
func (a *SQLAdapter) RemovePolicy(_ string, ptype string, rule []string) error {
	condition, args := buildMatchCondition(ptype, 0, rule)
	query := `DELETE FROM casbin_rule WHERE ` + condition
	if err := a.execVersioned(a.ctx, query, args...); err != nil {
		return fmt.Errorf("删除 Casbin 策略失败: %w", err)
	}
	return nil
}

// RemoveFilteredPolicy 按字段过滤删除策略，空值字段表示不限制该列。
func (a *SQLAdapter) RemoveFilteredPolicy(_ string, ptype string, fieldIndex int, fieldValues ...string) error {
	condition, args := buildMatchCondition(ptype, fieldIndex, fieldValues)
	query := `DELETE FROM casbin_rule WHERE ` + condition
	if err := a.execVersioned(a.ctx, query, args...); err != nil {
		return fmt.Errorf("按条件删除 Casbin 策略失败: %w", err)
	}
	return nil
}

// execVersioned 把单条策略变更与版本递增放入同一事务，防止策略已变但版本未推进。
func (a *SQLAdapter) execVersioned(ctx context.Context, query string, args ...any) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启策略变更事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return err
	}
	if _, err := a.version.BumpTx(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交策略变更事务失败: %w", err)
	}
	return nil
}

// buildInsertArgs 将策略字段补齐到固定列数，返回可传入 Exec 的参数列表。
func buildInsertArgs(ptype string, rule []string) ([]any, error) {
	if len(rule) > policyColumnCount {
		return nil, fmt.Errorf("Casbin 策略字段数量 %d 超过上限 %d", len(rule), policyColumnCount)
	}
	args := make([]any, 0, policyColumnCount+1)
	args = append(args, ptype)
	for i := 0; i < policyColumnCount; i++ {
		if i < len(rule) {
			args = append(args, rule[i])
		} else {
			args = append(args, "")
		}
	}
	return args, nil
}

// buildMatchCondition 生成 WHERE 子句与参数。fieldValues 为空的列不参与匹配，
// 避免把空字符串误当作需要精确匹配的条件。
func buildMatchCondition(ptype string, fieldIndex int, fieldValues []string) (string, []any) {
	conditions := []string{"ptype = $1"}
	args := []any{ptype}
	placeholder := 2
	for offset, value := range fieldValues {
		column := fieldIndex + offset
		if column < 0 || column >= policyColumnCount {
			continue
		}
		if value == "" {
			continue
		}
		conditions = append(conditions, fmt.Sprintf("v%d = $%d", column, placeholder))
		args = append(args, value)
		placeholder++
	}
	return strings.Join(conditions, " AND "), args
}
