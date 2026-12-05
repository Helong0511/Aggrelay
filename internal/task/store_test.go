package task

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestValidStatus(t *testing.T) {
	for _, status := range []string{StatusPending, StatusSubmitted, StatusAccepted, StatusRejected, StatusCanceled} {
		if !ValidStatus(status) {
			t.Fatalf("状态 %q 应合法", status)
		}
	}
	for _, status := range []string{"", "done", "PENDING"} {
		if ValidStatus(status) {
			t.Fatalf("状态 %q 不应合法", status)
		}
	}
}

// TestCreateRejectsInvalidArguments 覆盖在访问数据库前的参数校验。
func TestCreateRejectsInvalidArguments(t *testing.T) {
	store := &PostgresStore{}
	valid := func() *Task {
		return &Task{
			ID:             uuid.NewString(),
			TenantID:       uuid.NewString(),
			Title:          "季度检查",
			Description:    "按清单执行",
			AssigneeUserID: uuid.NewString(),
			CreatorUserID:  uuid.NewString(),
			Status:         StatusPending,
		}
	}

	cases := map[string]func(*Task){
		"空任务":         func(task *Task) { *task = Task{} },
		"非法任务标识":      func(task *Task) { task.ID = "not-uuid" },
		"非法租户标识":      func(task *Task) { task.TenantID = "not-uuid" },
		"非法负责人标识":     func(task *Task) { task.AssigneeUserID = "not-uuid" },
		"空标题":         func(task *Task) { task.Title = "" },
		"标题含换行":       func(task *Task) { task.Title = "第一行\n第二行" },
		"标题超长":        func(task *Task) { task.Title = strings.Repeat("a", maxTitleBytes+1) },
		"描述含 NUL":     func(task *Task) { task.Description = "abc\x00" },
		"描述超长":        func(task *Task) { task.Description = strings.Repeat("b", maxDescriptionBytes+1) },
		"新任务状态非待办":    func(task *Task) { task.Status = StatusSubmitted },
		"标题非合法 UTF-8": func(task *Task) { task.Title = string([]byte{0xff, 0xfe}) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			target := valid()
			mutate(target)
			if err := store.Create(context.Background(), target); !errors.Is(err, ErrInvalidArgument) {
				t.Fatalf("应返回 ErrInvalidArgument，实际 %v", err)
			}
		})
	}
}

func TestListByTenantRejectsInvalidOptions(t *testing.T) {
	store := &PostgresStore{}
	tenantID := uuid.NewString()
	cases := []ListOptions{
		{Limit: 0},
		{Limit: MaxListLimit + 1},
		{Limit: 10, Status: "done"},
		{Limit: 10, After: time.Now(), AfterID: "not-uuid"},
	}
	for _, opts := range cases {
		if _, err := store.ListByTenant(context.Background(), tenantID, opts); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("选项 %+v 应返回 ErrInvalidArgument，实际 %v", opts, err)
		}
	}
	if _, err := store.ListByTenant(context.Background(), "not-uuid", ListOptions{Limit: 10}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("非法租户标识应返回 ErrInvalidArgument，实际 %v", err)
	}
}

func TestSubmitReceiptRejectsInvalidArguments(t *testing.T) {
	store := &PostgresStore{}
	tenantID := uuid.NewString()
	taskID := uuid.NewString()
	userID := uuid.NewString()

	if _, _, err := store.SubmitReceipt(context.Background(), tenantID, taskID, userID, ""); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("空回执应返回 ErrInvalidArgument，实际 %v", err)
	}
	if _, _, err := store.SubmitReceipt(context.Background(), tenantID, taskID, userID, "abc\x00"); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("含 NUL 回执应返回 ErrInvalidArgument，实际 %v", err)
	}
	if _, _, err := store.SubmitReceipt(context.Background(), tenantID, taskID, "not-uuid", "完成"); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("非法提交人应返回 ErrInvalidArgument，实际 %v", err)
	}
}

func TestTransitionRejectsInvalidIDs(t *testing.T) {
	store := &PostgresStore{}
	if _, err := store.Accept(context.Background(), "not-uuid", uuid.NewString(), uuid.NewString()); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("非法租户标识应返回 ErrInvalidArgument，实际 %v", err)
	}
	if _, err := store.Cancel(context.Background(), uuid.NewString(), "not-uuid", uuid.NewString()); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("非法任务标识应返回 ErrInvalidArgument，实际 %v", err)
	}
}
