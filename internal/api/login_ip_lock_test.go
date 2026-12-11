package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"aggrelay/internal/audit"
	"aggrelay/internal/user"
)

type ipLockStore struct {
	stubStore
	failures    int
	lockedUntil *time.Time
	cleared     int
}

func (s *ipLockStore) IPLoginLockedUntil(context.Context, string, string) (*time.Time, error) {
	if s.lockedUntil != nil && s.lockedUntil.After(time.Now()) {
		until := *s.lockedUntil
		return &until, nil
	}
	return nil, nil
}

func (s *ipLockStore) RecordIPLoginFailure(context.Context, string, string, int, time.Duration) (int, *time.Time, bool, error) {
	s.failures++
	if s.failures >= user.MaxLoginFailures {
		until := time.Now().UTC().Add(user.LockDuration)
		s.lockedUntil = &until
		return s.failures, &until, s.failures == user.MaxLoginFailures, nil
	}
	return s.failures, nil, false, nil
}

func (s *ipLockStore) ClearIPLoginFailures(context.Context, string, string) error {
	s.cleared++
	return nil
}

func TestUnknownUserFailuresLockSourceIP(t *testing.T) {
	store := &ipLockStore{stubStore: stubStore{err: user.ErrNotFound}}
	handler := newLoginHandlerWithAudit(t, store, &stubIssuer{token: "t"}, &recordingAudit{})

	var last *httptest.ResponseRecorder
	for i := 0; i < user.MaxLoginFailures; i++ {
		last = httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"missing-user","password":"wrong-password","tenant_id":"`+testTenantID+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "203.0.113.44:1234"
		handler.Login(last, req)
	}
	if last.Code != http.StatusForbidden {
		t.Fatalf("连续失败达到阈值应锁定来源，实际 %d %s", last.Code, last.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(last.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	message, _ := body["message"].(string)
	if !strings.Contains(message, "当前来源已暂时锁定") {
		t.Fatalf("来源锁定提示不正确: %s", message)
	}

	locked := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"missing-user","password":"wrong-password","tenant_id":"`+testTenantID+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "203.0.113.44:1234"
	handler.Login(locked, req)
	if locked.Code != http.StatusForbidden {
		t.Fatalf("来源锁定期间应拒绝登录，实际 %d", locked.Code)
	}
	if store.failures != user.MaxLoginFailures {
		t.Fatalf("锁定期间不应继续累计失败，实际 %d", store.failures)
	}
}

func TestTemporarilyLockedLoginSkipsNotify(t *testing.T) {
	until := time.Now().UTC().Add(10 * time.Minute)
	store := &stubStore{u: &user.User{
		ID: "22222222-2222-2222-2222-222222222222", TenantID: testTenantID,
		Username: "alice", Status: user.StatusActive, LockedUntil: &until,
	}}
	recorder := &recordingAudit{}
	handler := newLoginHandlerWithAudit(t, store, &stubIssuer{token: "t"}, recorder)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"alice","password":"wrong-password","tenant_id":"`+testTenantID+`"}`))
	req.Header.Set("Content-Type", "application/json")
	handler.Login(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("临时锁定用户应返回 403，实际 %d %s", rec.Code, rec.Body.String())
	}
	if len(recorder.events) != 1 || !recorder.events[0].SkipNotify {
		t.Fatalf("临时锁定期间的登录尝试不应发送通知: %+v", recorder.events)
	}
}

type recordingAudit struct {
	events []audit.Event
}

func (r *recordingAudit) Record(_ context.Context, e audit.Event) error {
	r.events = append(r.events, e)
	return nil
}
