package userlife

import (
	"errors"
	"testing"
	"time"
)

func TestNextStatusAllowsDefinedTransitions(t *testing.T) {
	tests := []struct {
		from      string
		operation string
		want      string
	}{
		{StatusActive, OperationFreeze, StatusFrozen},
		{StatusFrozen, OperationUnfreeze, StatusActive},
		{StatusActive, OperationDisable, StatusDisabled},
		{StatusFrozen, OperationDisable, StatusDisabled},
		{StatusLocked, OperationDisable, StatusDisabled},
		{StatusDisabled, OperationRestore, StatusActive},
		{StatusLocked, OperationRestore, StatusActive},
		{StatusActive, OperationLock, StatusLocked},
		{StatusActive, OperationCloseRequest, StatusClosing},
		{StatusClosing, OperationCloseCancel, StatusActive},
		{StatusClosing, OperationCloseConfirm, StatusClosed},
		{StatusClosed, OperationRestoreClosed, StatusPending},
	}
	for _, test := range tests {
		got, err := NextStatus(test.from, test.operation)
		if err != nil {
			t.Fatalf("%s/%s 被意外拒绝: %v", test.from, test.operation, err)
		}
		if got != test.want {
			t.Fatalf("%s/%s: want %s, got %s", test.from, test.operation, test.want, got)
		}
	}
}

func TestNextStatusRejectsBypasses(t *testing.T) {
	tests := []struct {
		from      string
		operation string
	}{
		{StatusClosed, OperationRestore},
		{StatusClosed, OperationUnfreeze},
		{StatusClosing, OperationRestore},
		{StatusPending, OperationRestore},
		{StatusActive, OperationRestoreClosed},
		{"unknown", OperationFreeze},
	}
	for _, test := range tests {
		if _, err := NextStatus(test.from, test.operation); !errors.Is(err, ErrInvalidTransition) {
			t.Fatalf("%s/%s 应返回非法迁移，实际 %v", test.from, test.operation, err)
		}
	}
}

func TestLoginEligibilityKeepsTemporaryLockSeparate(t *testing.T) {
	now := time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)
	future := now.Add(time.Minute)
	past := now.Add(-time.Minute)
	deleted := now.Add(-time.Hour)

	if !IsLoginAllowed(StatusActive, nil, nil, now) {
		t.Fatal("正常 active 用户应可登录")
	}
	if IsLoginAllowed(StatusActive, &future, nil, now) {
		t.Fatal("临时锁未到期时不可登录")
	}
	if !IsLoginAllowed(StatusActive, &past, nil, now) {
		t.Fatal("临时锁过期后 active 用户应可登录")
	}
	if IsLoginAllowed(StatusFrozen, nil, nil, now) {
		t.Fatal("frozen 用户不可登录")
	}
	if IsLoginAllowed(StatusActive, nil, &deleted, now) {
		t.Fatal("软删除用户不可登录")
	}
}

func TestAllowedTransitionsReturnsCopy(t *testing.T) {
	got := AllowedTransitions(StatusActive)
	got[OperationFreeze] = StatusClosed
	again, err := NextStatus(StatusActive, OperationFreeze)
	if err != nil || again != StatusFrozen {
		t.Fatalf("调用方不应能改写状态机: status=%s err=%v", again, err)
	}
}
