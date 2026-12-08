package userlife

import (
	"context"
	"errors"
	"testing"
)

type stubEpochBumper struct {
	err   error
	calls int
}

func (s *stubEpochBumper) BumpSecurityEpoch(context.Context, string, string) error {
	s.calls++
	return s.err
}

func TestSessionRevokerBumpsEpochThenRunsHooks(t *testing.T) {
	bumper := &stubEpochBumper{}
	var hookCalls int
	revoker := NewSessionRevoker(bumper, func(context.Context, string, string) error {
		hookCalls++
		return nil
	})
	if err := revoker.RevokeUserSessions(context.Background(), testTenant, testUser); err != nil {
		t.Fatalf("RevokeUserSessions: %v", err)
	}
	if bumper.calls != 1 || hookCalls != 1 {
		t.Fatalf("calls bumper=%d hook=%d", bumper.calls, hookCalls)
	}
}

func TestSessionRevokerHookFailureStillReportsEpochRaised(t *testing.T) {
	bumper := &stubEpochBumper{}
	revoker := NewSessionRevoker(bumper, func(context.Context, string, string) error {
		return errors.New("ws disconnect failed")
	})
	err := revoker.RevokeUserSessions(context.Background(), testTenant, testUser)
	if err == nil {
		t.Fatal("期望返回钩子错误")
	}
	if bumper.calls != 1 {
		t.Fatalf("纪元仍应抬升，calls=%d", bumper.calls)
	}
}

func TestSessionRevokerRequiresBumper(t *testing.T) {
	revoker := NewSessionRevoker(nil)
	if err := revoker.RevokeUserSessions(context.Background(), testTenant, testUser); err == nil {
		t.Fatal("未配置 bumper 应失败")
	}
}
