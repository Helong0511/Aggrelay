// Package notify 实现通知中心最小闭环：Outbox Worker 投递任务事件后，
// 由任务通知消费者幂等写入通知，并提供列表与标记已读能力。
package notify

import (
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/google/uuid"
)

const (
	// StatusUnread 是未读状态。
	StatusUnread = "unread"
	// StatusRead 是已读状态。
	StatusRead = "read"

	// CategoryTask 是任务通知类别。
	CategoryTask = "task"

	maxTitleBytes   = 200
	maxBodyBytes    = 2000
	maxTypeBytes    = 128
	maxCategoryLen  = 64
	maxEventIDBytes = 200

	// DefaultRetention 是通知默认保留时长：90 天。
	DefaultRetention = 90 * 24 * time.Hour
	// DefaultCleanupInterval 是通知清理默认间隔：1 小时。
	DefaultCleanupInterval = time.Hour
	// DefaultPurgeBatch 是通知清理单批上限：500 条。
	DefaultPurgeBatch = 500
)

var (
	// ErrNotFound 表示通知不存在或不属于该用户。
	ErrNotFound = errors.New("通知不存在")
	// ErrInvalidArgument 表示通知参数非法。
	ErrInvalidArgument = errors.New("通知参数非法")

	tokenRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
)

// Notification 是一条用户通知。
type Notification struct {
	ID            string
	TenantID      string
	UserID        string
	Category      string
	Type          string
	Title         string
	Body          string
	Status        string
	SourceEventID string
	CreatedAt     time.Time
	ReadAt        *time.Time
}

// ListOptions 控制通知列表查询。
type ListOptions struct {
	Limit          int
	Status         string
	AfterCreatedAt time.Time
	AfterID        string
}

// New 填充默认值并校验通知。
func New(n *Notification) error {
	if n == nil {
		return fmt.Errorf("%w: 通知不能为空", ErrInvalidArgument)
	}
	if n.ID == "" {
		n.ID = uuid.NewString()
	}
	if n.Status == "" {
		n.Status = StatusUnread
	}
	if n.CreatedAt.IsZero() {
		n.CreatedAt = time.Now().UTC()
	}
	return Validate(n)
}

// Validate 校验通知字段。
func Validate(n *Notification) error {
	if n == nil {
		return fmt.Errorf("%w: 通知不能为空", ErrInvalidArgument)
	}
	if _, err := uuid.Parse(n.ID); err != nil {
		return fmt.Errorf("%w: 通知标识必须是 UUID", ErrInvalidArgument)
	}
	if _, err := uuid.Parse(n.TenantID); err != nil {
		return fmt.Errorf("%w: 租户标识必须是 UUID", ErrInvalidArgument)
	}
	if _, err := uuid.Parse(n.UserID); err != nil {
		return fmt.Errorf("%w: 用户标识必须是 UUID", ErrInvalidArgument)
	}
	if !isValidToken(n.Category, maxCategoryLen) {
		return fmt.Errorf("%w: 通知类别非法", ErrInvalidArgument)
	}
	if !isValidToken(n.Type, maxTypeBytes) {
		return fmt.Errorf("%w: 通知类型非法", ErrInvalidArgument)
	}
	if len(n.Title) == 0 || len(n.Title) > maxTitleBytes {
		return fmt.Errorf("%w: 标题长度必须在 1..%d 字节", ErrInvalidArgument, maxTitleBytes)
	}
	if len(n.Body) > maxBodyBytes {
		return fmt.Errorf("%w: 正文长度不得超过 %d 字节", ErrInvalidArgument, maxBodyBytes)
	}
	if n.Status != StatusUnread && n.Status != StatusRead {
		return fmt.Errorf("%w: 状态必须是 %s 或 %s", ErrInvalidArgument, StatusUnread, StatusRead)
	}
	if len(n.SourceEventID) == 0 || len(n.SourceEventID) > maxEventIDBytes {
		return fmt.Errorf("%w: 来源事件标识长度必须在 1..%d 字节", ErrInvalidArgument, maxEventIDBytes)
	}
	return nil
}

func isValidToken(s string, maxBytes int) bool {
	if len(s) == 0 || len(s) > maxBytes {
		return false
	}
	return tokenRe.MatchString(s)
}
