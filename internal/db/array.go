package db

import (
	"database/sql/driver"
	"errors"
	"strings"
)

// TextArray 将 []string 编码为 PostgreSQL text[] 的文本格式参数。
//
// database/sql 的默认 ParameterConverter 不接受 []string，而批量 unnest 查询
// 又需要把整组键作为单个参数传入。实现 driver.Valuer 后，pgx/v5 与 sqlmock
// 都能以同一个参数值工作，无需为测试伪造驱动差异。
// 调用方须在 SQL 中显式写 $n::text[]。
type TextArray []string

// Value 返回 PostgreSQL 数组字面量；元素中的反斜杠与双引号按数组文本格式转义。
func (a TextArray) Value() (driver.Value, error) {
	var b strings.Builder
	b.WriteByte('{')
	for i, s := range a {
		if i > 0 {
			b.WriteByte(',')
		}
		if strings.ContainsRune(s, 0) {
			return nil, errors.New("PostgreSQL 文本数组元素不得包含 NUL 字节")
		}
		b.WriteByte('"')
		for _, r := range s {
			if r == '\\' || r == '"' {
				b.WriteByte('\\')
			}
			b.WriteRune(r)
		}
		b.WriteByte('"')
	}
	b.WriteByte('}')
	return b.String(), nil
}
