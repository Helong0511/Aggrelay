package notify

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/event"
)

// Notifier 是消费者写入通知所需的存储能力。
type Notifier interface {
	CreateIfNew(ctx context.Context, n *Notification) (bool, error)
}

// TaskNotificationConsumer 消费 task.* 事件，为任务负责人与创建人生成通知。
// Process 幂等：重复交付依赖 notifications 的唯一约束自动去重。
type TaskNotificationConsumer struct {
	store Notifier
}

// NewTaskNotificationConsumer 构造任务通知消费者。
func NewTaskNotificationConsumer(store Notifier) *TaskNotificationConsumer {
	return &TaskNotificationConsumer{store: store}
}

// Name 返回消费者名。
func (c *TaskNotificationConsumer) Name() string { return "task-notification" }

// Handles 匹配 task 前缀事件。
func (c *TaskNotificationConsumer) Handles(eventType string) bool {
	return strings.HasPrefix(eventType, "task.")
}

type taskPayload struct {
	TaskID         string `json:"task_id"`
	Status         string `json:"status"`
	Version        int    `json:"version"`
	Title          string `json:"title"`
	AssigneeUserID string `json:"assignee_user_id"`
	CreatorUserID  string `json:"creator_user_id"`
}

// 只读：包内初始化后禁止修改（含嵌套层级），避免并发写入触发 panic 或配置漂移。
var taskTitles = map[string]string{
	"task.created":           "你有新任务待处理",
	"task.receipt.submitted": "任务已提交回执，待验收",
	"task.accepted":          "任务已验收通过",
	"task.rejected":          "任务被驳回",
	"task.canceled":          "任务已取消",
}

// Process 处理一条任务事件：为负责人与创建人写入通知。
func (c *TaskNotificationConsumer) Process(ctx context.Context, e *event.Event) error {
	var p taskPayload
	if len(e.Payload) > 0 {
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			// 载荷损坏重试也无法修复，记录后跳过，避免毒消息永久重试。
			logx.Errorf("任务事件 %s 载荷解析失败: %v", e.ID, err)
			return nil
		}
	}
	title := taskTitles[e.EventType]
	if title == "" {
		title = "任务状态已更新"
	}
	users := uniqueUsers(p.AssigneeUserID, p.CreatorUserID)
	for _, userID := range users {
		notif := &Notification{
			TenantID:      e.TenantID,
			UserID:        userID,
			Category:      CategoryTask,
			Type:          e.EventType,
			Title:         title,
			Body:          p.Title,
			SourceEventID: e.SourceEventID,
		}
		if _, err := c.store.CreateIfNew(ctx, notif); err != nil {
			return err
		}
	}
	return nil
}

func uniqueUsers(ids ...string) []string {
	seen := make(map[string]struct{}, len(ids))
	var out []string
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
