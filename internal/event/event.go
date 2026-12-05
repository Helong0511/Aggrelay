// Package event 提供可靠事件中心的 PostgreSQL Outbox、Inbox 与死信存取。
// 业务变更与待投递事件必须写入同一事务；所有查询强制携带 tenant_id 实现租户隔离。
package event

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	// StatusPending 表示事件等待投递。
	StatusPending = "pending"
	// StatusDelivering 表示事件已被 Worker 领取并在投递中。
	StatusDelivering = "delivering"
	// StatusDelivered 表示事件已成功投递。
	StatusDelivered = "delivered"
	// StatusFailed 表示本次投递失败，等待退避重试。
	StatusFailed = "failed"
	// StatusDead 表示重试达到上限，进入死信等待人工处理。
	StatusDead = "dead"

	// MaxListLimit 是事件列表单页条数硬上限。
	MaxListLimit = 100
	// maxPayloadBytes 是单个事件载荷的字节上限。
	maxPayloadBytes = 64 << 10
	// maxErrorMessageBytes 是失败摘要的字节上限，避免长堆栈落库。
	maxErrorMessageBytes = 2000
)

var (
	// ErrNotFound 表示事件不存在；调用方不得据此区分租户。
	ErrNotFound = errors.New("事件不存在")
	// ErrInvalidArgument 表示事件参数无效。
	ErrInvalidArgument = errors.New("事件参数无效")
	// ErrConflict 表示事件标识重复或当前状态不允许该操作。
	ErrConflict = errors.New("事件状态冲突")
)

// Event 是一条 Outbox 事件，对应 sys_event_outbox 表全部业务列。
type Event struct {
	ID            string
	TenantID      string
	EventType     string
	EventVersion  int
	SourceSystem  string
	SourceEventID string
	AggregateType string
	AggregateID   string
	TraceID       string
	CorrelationID string
	Payload       json.RawMessage
	Status        string
	Attempts      int
	AvailableAt   time.Time
	LockedUntil   *time.Time
	LastError     string
	OccurredAt    time.Time
	CreatedAt     time.Time
	DeliveredAt   *time.Time
}

// ValidStatus 判断状态取值是否属于 Outbox 状态机。
func ValidStatus(status string) bool {
	switch status {
	case StatusPending, StatusDelivering, StatusDelivered, StatusFailed, StatusDead:
		return true
	default:
		return false
	}
}

// New 填充标识、时间与默认状态，并校验全部字段。
// 调用方通常只需提供业务字段，其余由本函数补全。
func New(e *Event) error {
	if e == nil {
		return ErrInvalidArgument
	}
	if strings.TrimSpace(e.ID) == "" {
		e.ID = uuid.NewString()
	}
	if strings.TrimSpace(e.Status) == "" {
		e.Status = StatusPending
	}
	if e.EventVersion == 0 {
		e.EventVersion = 1
	}
	if e.OccurredAt.IsZero() {
		e.OccurredAt = time.Now().UTC()
	}
	if e.AvailableAt.IsZero() {
		e.AvailableAt = e.OccurredAt
	}
	if len(e.Payload) == 0 {
		e.Payload = json.RawMessage("{}")
	}
	return Validate(e)
}

// Validate 校验事件字段、取值边界与载荷。
func Validate(e *Event) error {
	if e == nil {
		return ErrInvalidArgument
	}
	if err := validateUUIDs(e.ID, e.TenantID); err != nil {
		return err
	}
	if !validToken(e.EventType, 1, 128) {
		return fmt.Errorf("%w: event_type 必须为 1..128 字节的小写字母、数字、点、下划线或连字符", ErrInvalidArgument)
	}
	if e.EventVersion < 1 || e.EventVersion > 1000 {
		return fmt.Errorf("%w: event_version 必须在 1..1000 之间", ErrInvalidArgument)
	}
	if !validToken(e.SourceSystem, 1, 64) {
		return fmt.Errorf("%w: source_system 必须为 1..64 字节的小写字母、数字、点、下划线或连字符", ErrInvalidArgument)
	}
	if !validText(e.SourceEventID, 1, 200) {
		return fmt.Errorf("%w: source_event_id 必须为 1..200 字节且不含控制字符", ErrInvalidArgument)
	}
	if !validToken(e.AggregateType, 1, 64) {
		return fmt.Errorf("%w: aggregate_type 必须为 1..64 字节的小写字母、数字、点、下划线或连字符", ErrInvalidArgument)
	}
	if !validText(e.AggregateID, 1, 128) {
		return fmt.Errorf("%w: aggregate_id 必须为 1..128 字节且不含控制字符", ErrInvalidArgument)
	}
	if !validText(e.TraceID, 0, 128) || !validText(e.CorrelationID, 0, 128) {
		return fmt.Errorf("%w: trace_id 与 correlation_id 最长 128 字节且不含控制字符", ErrInvalidArgument)
	}
	if e.Status != StatusPending {
		return fmt.Errorf("%w: 新事件状态只能为 %s", ErrInvalidArgument, StatusPending)
	}
	if len(e.Payload) > maxPayloadBytes || !json.Valid(e.Payload) {
		return fmt.Errorf("%w: payload 必须为不超过 %d 字节的合法 JSON", ErrInvalidArgument, maxPayloadBytes)
	}
	if e.OccurredAt.IsZero() {
		return fmt.Errorf("%w: occurred_at 不能为空", ErrInvalidArgument)
	}
	return nil
}

func validateUUIDs(ids ...string) error {
	for _, id := range ids {
		if _, err := uuid.Parse(strings.TrimSpace(id)); err != nil {
			return fmt.Errorf("%w: 标识必须为 UUID", ErrInvalidArgument)
		}
	}
	return nil
}

// validToken 要求取值只含小写字母、数字、点、下划线或连字符。
func validToken(value string, min, max int) bool {
	if len(value) < min || len(value) > max {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

// validText 允许空串（min 为 0），但长度受控且不含控制字符。
func validText(value string, min, max int) bool {
	if len(value) < min || len(value) > max || !utf8.ValidString(value) {
		return false
	}
	for _, c := range value {
		if c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}

// truncateError 按字节截断错误摘要，避免超长错误落库。
func truncateError(message string) string {
	if len(message) <= maxErrorMessageBytes {
		return message
	}
	cut := maxErrorMessageBytes
	for cut > 0 && !utf8.RuneStart(message[cut]) {
		cut--
	}
	return strings.ToValidUTF8(message[:cut], "")
}

// normalizePayload 把 raw 归一化为紧凑 JSON；空值返回空对象。
func normalizePayload(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("{}")
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return raw
	}
	return json.RawMessage(buf.Bytes())
}

// InboxEvent 是一条消费者已接收的事件，用于 (consumer_name, event_id) 去重。
type InboxEvent struct {
	ID           string
	TenantID     string
	ConsumerName string
	EventID      string
	SourceSystem string
	EventType    string
	EventVersion int
	Payload      json.RawMessage
	Status       string
	ReceivedAt   time.Time
	ProcessedAt  *time.Time
	LastError    string
}

// NewInbox 校验并填充消费者入站事件；重复插入由唯一约束去重。
func NewInbox(e *InboxEvent) error {
	if e == nil {
		return ErrInvalidArgument
	}
	if strings.TrimSpace(e.ID) == "" {
		e.ID = uuid.NewString()
	}
	if strings.TrimSpace(e.Status) == "" {
		e.Status = "received"
	}
	if e.EventVersion == 0 {
		e.EventVersion = 1
	}
	if len(e.Payload) == 0 {
		e.Payload = json.RawMessage("{}")
	}
	if err := validateUUIDs(e.ID, e.TenantID); err != nil {
		return err
	}
	if !validToken(e.ConsumerName, 1, 64) {
		return fmt.Errorf("%w: consumer_name 必须为 1..64 字节的小写字母、数字、点、下划线或连字符", ErrInvalidArgument)
	}
	if !validText(e.EventID, 1, 200) {
		return fmt.Errorf("%w: event_id 必须为 1..200 字节且不含控制字符", ErrInvalidArgument)
	}
	if !validToken(e.SourceSystem, 1, 64) || !validToken(e.EventType, 1, 128) {
		return fmt.Errorf("%w: source_system 或 event_type 非法", ErrInvalidArgument)
	}
	if e.EventVersion < 1 || e.EventVersion > 1000 {
		return fmt.Errorf("%w: event_version 必须在 1..1000 之间", ErrInvalidArgument)
	}
	if len(e.Payload) > maxPayloadBytes || !json.Valid(e.Payload) {
		return fmt.Errorf("%w: payload 必须为不超过 %d 字节的合法 JSON", ErrInvalidArgument, maxPayloadBytes)
	}
	if e.Status != "received" {
		return fmt.Errorf("%w: 新入站事件状态只能为 received", ErrInvalidArgument)
	}
	return nil
}
