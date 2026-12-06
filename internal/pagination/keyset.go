// Package pagination 提供键集（keyset / seek）分页的公共契约。
//
// 与 OFFSET 分页相比，键集分页用「上一页最后一条的排序位置」作为锚点，
// 不受翻页期间插入/删除造成的相对位置漂移影响，也不会随页码增大而线性变慢。
// 但必须同时满足以下不变量，否则仍会漏数或重复：
//   - 排序键必须唯一：项目统一用 (created_at, id) 双列，id 为 UUID 且不可变；
//   - 比较必须严格：DESC 排序用 (created_at, id) < (...)，禁止 >= / <=；
//   - created_at 必须 NOT NULL、不可更新，且精度与数据库一致（PG timestamptz 为微秒）；
//   - 游标必须绑定生成它的查询条件，避免「换了筛选条件却沿用旧游标」；
//   - 游标不得依赖锚点记录仍存在：比较的是排序位置，不是行本身；
//   - 连续翻页必须走主库或具备「读己之写」一致性，从库复制延迟会让锚点漂移。
package pagination

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// CursorVersion 是带查询指纹绑定的游标版本。
	CursorVersion = "v2"
	// Separator 分隔游标字段；时间与 UUID 均不含该字符。
	Separator = "|"
	// StrictDescPredicate 与 ORDER BY created_at DESC, id DESC 配套的比较谓词形态。
	// 必须是严格小于：用 <= 会让边界行在下一页重复出现。
	StrictDescPredicate = "(created_at, id) < ($n::timestamptz, $m::uuid)"
)

var (
	// ErrInvalidCursor 表示游标格式或内容非法，调用方应映射为 400。
	ErrInvalidCursor = errors.New("非法分页游标")
	// ErrCursorQueryMismatch 表示游标与当前查询条件不一致，调用方应映射为 400。
	ErrCursorQueryMismatch = errors.New("分页游标与当前查询条件不匹配")
)

// NormalizeTime 把时间归一到 PostgreSQL timestamptz 的实际精度（微秒）并转 UTC。
// Go time.Time 可携带纳秒，写入 PG 后会被截断；若游标保留纳秒，
// 客户端回传时比较值会比库内真实值更「新」，边界行可能被跳过。
func NormalizeTime(t time.Time) time.Time {
	return t.UTC().Truncate(time.Microsecond)
}

// Fingerprint 生成查询条件的稳定短指纹，用于把游标绑定到生成它的查询。
// 只绑定过滤条件（租户、状态、关键字等），**不绑定 limit**：
// 键集游标是绝对位置，翻页途中改变单页条数不会造成漏数。
func Fingerprint(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		_, _ = h.Write([]byte(part))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// Encode 生成不透明 v2 游标：版本 | 查询指纹 | 微秒精度 UTC 时间 | UUID。
func Encode(createdAt time.Time, id, fingerprint string) string {
	payload := strings.Join([]string{
		CursorVersion,
		fingerprint,
		NormalizeTime(createdAt).Format(time.RFC3339Nano),
		id,
	}, Separator)
	return base64.RawURLEncoding.EncodeToString([]byte(payload))
}

// Decode 解析游标并校验查询指纹。
// 返回值 bound 表示「游标已绑定且指纹校验通过」；v1 历史游标为 false，
// 仍可解码以保持兼容，但调用方应记录并推动客户端升级。
// 空游标表示首页。
func Decode(raw, expectedFingerprint string) (time.Time, string, bool, error) {
	if raw == "" {
		return time.Time{}, "", false, nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return time.Time{}, "", false, fmt.Errorf("%w: Base64URL 解码失败", ErrInvalidCursor)
	}
	parts := strings.Split(string(decoded), Separator)
	if len(parts) == 2 {
		// v1：时间 | UUID，无版本与指纹。兼容但不视为已绑定，精度校验保持宽松。
		created, err := parseTimeAndID(parts[0], parts[1], false)
		if err != nil {
			return time.Time{}, "", false, err
		}
		return created, parts[1], false, nil
	}
	if len(parts) != 4 || parts[0] != CursorVersion {
		return time.Time{}, "", false, fmt.Errorf("%w: 版本或字段数非法", ErrInvalidCursor)
	}
	// expectedFingerprint 为空表示调用方尚未启用绑定（兼容模式）：仍解码，但不得声称已绑定。
	if expectedFingerprint != "" && parts[1] != expectedFingerprint {
		return time.Time{}, "", false, ErrCursorQueryMismatch
	}
	created, err := parseTimeAndID(parts[2], parts[3], true)
	if err != nil {
		return time.Time{}, "", false, err
	}
	return created, parts[3], expectedFingerprint != "", nil
}

func parseTimeAndID(rawTime, rawID string, strict bool) (time.Time, error) {
	created, err := time.Parse(time.RFC3339Nano, rawTime)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: 时间非法", ErrInvalidCursor)
	}
	if strict {
		// v2 强制 UTC 且微秒精度：拒绝被改写的时区/纳秒表示，避免同一排序位置出现多种写法。
		if !strings.HasSuffix(rawTime, "Z") || NormalizeTime(created).Format(time.RFC3339Nano) != rawTime {
			return time.Time{}, fmt.Errorf("%w: 时间必须为 UTC 微秒精度", ErrInvalidCursor)
		}
	}
	if _, err := uuid.Parse(strings.TrimSpace(rawID)); err != nil {
		return time.Time{}, fmt.Errorf("%w: 标识不是 UUID", ErrInvalidCursor)
	}
	return NormalizeTime(created), nil
}
