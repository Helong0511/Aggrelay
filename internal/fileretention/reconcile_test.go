package fileretention

import (
	"context"
	"errors"
	"testing"
	"time"

	"aggrelay/internal/audit"
)

const testOrphanKey = "55555555-5555-5555-5555-555555555555/202611/66666666-6666-6666-6666-666666666666"

type fakeScanner struct {
	objects map[string]time.Time
	err     error
	calls   int
}

func (f *fakeScanner) WalkObjects(_ context.Context, fn func(string, time.Time) error) error {
	f.calls++
	if f.err != nil {
		return f.err
	}
	for key, modTime := range f.objects {
		if err := fn(key, modTime); err != nil {
			return err
		}
	}
	return nil
}

type fakeMetaKeys struct {
	keys      []string
	exists    map[string]bool
	listErr   error
	existsErr error
	listCalls int
}

func (f *fakeMetaKeys) ListObjectKeys(_ context.Context, afterKey string, limit int) ([]string, error) {
	f.listCalls++
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []string
	for _, key := range f.keys {
		if key > afterKey {
			out = append(out, key)
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeMetaKeys) ExistsObjectKey(_ context.Context, key string) (bool, error) {
	if f.existsErr != nil {
		return false, f.existsErr
	}
	return f.exists[key], nil
}

func TestReconcileOnceRemovesExpiredOrphan(t *testing.T) {
	now := time.Now()
	keptKey := "55555555-5555-5555-5555-555555555555/202611/77777777-7777-7777-7777-777777777777"
	scanner := &fakeScanner{objects: map[string]time.Time{
		keptKey:       now.Add(-48 * time.Hour),
		testOrphanKey: now.Add(-48 * time.Hour),
		"55555555-5555-5555-5555-555555555555/202611/fresh": now,
	}}
	meta := &fakeMetaKeys{keys: []string{keptKey}}
	objects := &fakeObjects{}
	recorder := &fakeRecorder{}

	orphans, missing := ReconcileOnce(context.Background(), meta, objects, scanner, recorder, 24*time.Hour, 10)
	if orphans != 1 || missing != 0 {
		t.Fatalf("应清理 1 个孤儿且无缺失，实际 orphans=%d missing=%d", orphans, missing)
	}
	if len(objects.deleted) != 1 || objects.deleted[0] != testOrphanKey {
		t.Fatalf("应只删除孤儿对象 %s，实际 %v", testOrphanKey, objects.deleted)
	}
	if len(recorder.events) != 1 || recorder.events[0].Action != audit.ActionFilePurge {
		t.Fatalf("应写 1 条 file.purge 审计，实际 %+v", recorder.events)
	}
	if recorder.events[0].TenantID != "55555555-5555-5555-5555-555555555555" {
		t.Fatalf("审计租户应取自对象键，实际 %s", recorder.events[0].TenantID)
	}
}

func TestReconcileOnceCountsMissingObjects(t *testing.T) {
	meta := &fakeMetaKeys{keys: []string{testOrphanKey}}
	objects := &fakeObjects{}

	orphans, missing := ReconcileOnce(context.Background(), meta, objects, &fakeScanner{}, &fakeRecorder{}, time.Hour, 10)
	if orphans != 0 || missing != 1 {
		t.Fatalf("元数据有而磁盘无应计为缺失，实际 orphans=%d missing=%d", orphans, missing)
	}
	if len(objects.deleted) != 0 {
		t.Fatalf("缺失对象不应触发删除，实际 %v", objects.deleted)
	}
}

func TestReconcileOnceKeepsOrphanWhenReferenced(t *testing.T) {
	scanner := &fakeScanner{objects: map[string]time.Time{
		testOrphanKey: time.Now().Add(-48 * time.Hour),
	}}
	meta := &fakeMetaKeys{exists: map[string]bool{testOrphanKey: true}}
	objects := &fakeObjects{}

	orphans, _ := ReconcileOnce(context.Background(), meta, objects, scanner, &fakeRecorder{}, time.Hour, 10)
	if orphans != 0 || len(objects.deleted) != 0 {
		t.Fatalf("复核仍被引用时不得删除，实际 orphans=%d", orphans)
	}
}

func TestReconcileOnceSkipsFreshOrphan(t *testing.T) {
	scanner := &fakeScanner{objects: map[string]time.Time{testOrphanKey: time.Now()}}
	objects := &fakeObjects{}

	orphans, _ := ReconcileOnce(context.Background(), &fakeMetaKeys{}, objects, scanner, &fakeRecorder{}, time.Hour, 10)
	if orphans != 0 || len(objects.deleted) != 0 {
		t.Fatalf("宽限期内孤儿不得删除，实际 orphans=%d", orphans)
	}
}

func TestReconcileOnceStopsOnScanFailure(t *testing.T) {
	meta := &fakeMetaKeys{}
	orphans, missing := ReconcileOnce(context.Background(), meta,
		&fakeObjects{}, &fakeScanner{err: errors.New("disk unavailable")}, &fakeRecorder{}, time.Hour, 10)
	if orphans != 0 || missing != 0 || meta.listCalls != 0 {
		t.Fatalf("遍历失败应立即返回且不查询元数据，实际 orphans=%d missing=%d calls=%d",
			orphans, missing, meta.listCalls)
	}
}

func TestReconcileOnceStopsOnCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	meta := &fakeMetaKeys{keys: []string{testOrphanKey}}
	objects := &fakeObjects{}

	orphans, missing := ReconcileOnce(ctx, meta, objects, &fakeScanner{}, &fakeRecorder{}, time.Hour, 10)
	if orphans != 0 || missing != 0 {
		t.Fatalf("上下文取消时不应产生统计，实际 orphans=%d missing=%d", orphans, missing)
	}
}

func TestRunReconcileExitsWhenContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan struct{})
	go func() {
		RunReconcile(ctx, &fakeMetaKeys{}, &fakeObjects{}, &fakeScanner{}, &fakeRecorder{},
			time.Hour, time.Hour, 10)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("上下文取消后 RunReconcile 应立即返回")
	}
}

func TestTenantFromObjectKey(t *testing.T) {
	if got := tenantFromObjectKey(testOrphanKey); got != "55555555-5555-5555-5555-555555555555" {
		t.Fatalf("应解析租户标识，实际 %q", got)
	}
	for _, key := range []string{"", "tenant/202611/a", "55555555-5555-5555-5555-555555555555"} {
		if got := tenantFromObjectKey(key); got != "" {
			t.Fatalf("非法对象键 %q 应返回空串，实际 %q", key, got)
		}
	}
}
