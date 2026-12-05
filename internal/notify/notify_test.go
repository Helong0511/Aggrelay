package notify

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func baseNotification() *Notification {
	return &Notification{
		TenantID:      "11111111-1111-1111-1111-111111111111",
		UserID:        "22222222-2222-2222-2222-222222222222",
		Category:      CategoryTask,
		Type:          "task.created",
		Title:         "新任务",
		Body:          "季度检查",
		SourceEventID: "task-1:1",
	}
}

func TestNewFillsDefaults(t *testing.T) {
	n := baseNotification()
	if err := New(n); err != nil {
		t.Fatalf("应通过校验: %v", err)
	}
	if n.ID == "" || n.Status != StatusUnread || n.CreatedAt.IsZero() {
		t.Fatalf("默认值未填充: %+v", n)
	}
}

func TestValidateRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*Notification)
	}{
		{"空通知", func(_ *Notification) {}},
		{"租户非 UUID", func(n *Notification) { n.TenantID = "x" }},
		{"用户非 UUID", func(n *Notification) { n.UserID = "x" }},
		{"类别非法", func(n *Notification) { n.Category = "Bad Category" }},
		{"类型非法", func(n *Notification) { n.Type = "Bad Type" }},
		{"标题为空", func(n *Notification) { n.Title = "" }},
		{"标题超长", func(n *Notification) { n.Title = strings.Repeat("a", maxTitleBytes+1) }},
		{"正文超长", func(n *Notification) { n.Body = strings.Repeat("a", maxBodyBytes+1) }},
		{"状态非法", func(n *Notification) { n.Status = "seen" }},
		{"来源事件为空", func(n *Notification) { n.SourceEventID = "" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var n *Notification
			if tc.name != "空通知" {
				n = baseNotification()
				tc.mut(n)
			}
			if err := New(n); !errors.Is(err, ErrInvalidArgument) {
				t.Fatalf("%s 应返回 ErrInvalidArgument, got %v", tc.name, err)
			}
		})
	}
}

func TestValidateAcceptsReadAtOptional(t *testing.T) {
	n := baseNotification()
	now := time.Now().UTC()
	n.ReadAt = &now
	if err := New(n); err != nil {
		t.Fatalf("带 ReadAt 应通过: %v", err)
	}
}

func TestUniqueUsersDedupsAndSkipsEmpty(t *testing.T) {
	got := uniqueUsers("", "a", "a", "b")
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("去重结果错误: %v", got)
	}
}

func TestConstantsStable(t *testing.T) {
	if StatusUnread != "unread" || StatusRead != "read" {
		t.Fatal("状态常量漂移")
	}
	if CategoryTask != "task" {
		t.Fatal("类别常量漂移")
	}
}
