package fileretention

import (
	"context"
	"errors"
	"testing"
	"time"

	"aggrelay/internal/audit"
	"aggrelay/internal/filemeta"
	"aggrelay/internal/storage"
)

const (
	testTenant    = "11111111-1111-1111-1111-111111111111"
	testFileID    = "33333333-3333-3333-3333-333333333333"
	testObjectKey = "11111111-1111-1111-1111-111111111111/202611/44444444-4444-4444-4444-444444444444"
)

type fakeStore struct {
	candidates []*filemeta.PurgedFile
	listErr    error
	deleteErr  error
	listCalls  int
	deleteIDs  []string
}

func (f *fakeStore) ListPurgeCandidates(_ context.Context, _ time.Time, _ int) ([]*filemeta.PurgedFile, error) {
	f.listCalls++
	if f.listErr != nil {
		return nil, f.listErr
	}
	out := f.candidates
	f.candidates = nil
	return out, nil
}

func (f *fakeStore) PurgeOne(_ context.Context, _ string, id string,
	deleteObject func(context.Context, string) error) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	if deleteObject != nil {
		if err := deleteObject(context.Background(), testObjectKey); err != nil {
			return err
		}
	}
	f.deleteIDs = append(f.deleteIDs, id)
	return nil
}

type fakeObjects struct {
	err     error
	deleted []string
}

func (f *fakeObjects) DeleteObject(_ context.Context, key string) error {
	if f.err != nil {
		return f.err
	}
	f.deleted = append(f.deleted, key)
	return nil
}

type fakeRecorder struct {
	events []audit.Event
	err    error
}

func (f *fakeRecorder) Record(_ context.Context, e audit.Event) error {
	f.events = append(f.events, e)
	return f.err
}

func candidate() []*filemeta.PurgedFile {
	return []*filemeta.PurgedFile{{ID: testFileID, TenantID: testTenant, ObjectKey: testObjectKey}}
}

func TestPurgeOnceRemovesExpiredFile(t *testing.T) {
	store := &fakeStore{candidates: candidate()}
	objects := &fakeObjects{}
	recorder := &fakeRecorder{}

	removed := PurgeOnce(context.Background(), store, objects, recorder, time.Now(), 10)
	if removed != 1 {
		t.Fatalf("应物理清理 1 个文件，实际 %d", removed)
	}
	if len(objects.deleted) != 1 || objects.deleted[0] != testObjectKey {
		t.Fatalf("应删除对象 %s，实际 %v", testObjectKey, objects.deleted)
	}
	if len(store.deleteIDs) != 1 || store.deleteIDs[0] != testFileID {
		t.Fatalf("应物理删除元数据 %s，实际 %v", testFileID, store.deleteIDs)
	}
	if len(recorder.events) != 1 || recorder.events[0].Action != audit.ActionFilePurge ||
		recorder.events[0].TenantID != testTenant {
		t.Fatalf("应写入 file.purge 审计，实际 %+v", recorder.events)
	}
}

func TestPurgeOnceKeepsMetadataWhenObjectDeletionFails(t *testing.T) {
	store := &fakeStore{candidates: candidate()}
	objects := &fakeObjects{err: errors.New("disk unavailable")}
	recorder := &fakeRecorder{}

	removed := PurgeOnce(context.Background(), store, objects, recorder, time.Now(), 10)
	if removed != 0 || len(store.deleteIDs) != 0 || len(recorder.events) != 0 {
		t.Fatalf("对象删除失败时应保留元数据，实际 removed=%d ids=%v", removed, store.deleteIDs)
	}
}

func TestPurgeOnceTreatsMissingObjectAsPurged(t *testing.T) {
	store := &fakeStore{candidates: candidate()}
	objects := &fakeObjects{err: storage.ErrNotFound}
	recorder := &fakeRecorder{}

	removed := PurgeOnce(context.Background(), store, objects, recorder, time.Now(), 10)
	if removed != 1 || len(store.deleteIDs) != 1 {
		t.Fatalf("对象已不存在仍应物理删除元数据，实际 removed=%d", removed)
	}
}

func TestPurgeOnceSkipsMissingMetadataWithoutAudit(t *testing.T) {
	store := &fakeStore{candidates: candidate(), deleteErr: filemeta.ErrNotFound}
	recorder := &fakeRecorder{}

	removed := PurgeOnce(context.Background(), store, &fakeObjects{}, recorder, time.Now(), 10)
	if removed != 0 || len(recorder.events) != 0 {
		t.Fatalf("元数据已不存在时不应计数或写审计，实际 removed=%d", removed)
	}
}

func TestPurgeOncePropagatesListFailure(t *testing.T) {
	store := &fakeStore{listErr: errors.New("connection reset")}
	removed := PurgeOnce(context.Background(), store, &fakeObjects{}, &fakeRecorder{}, time.Now(), 10)
	if removed != 0 {
		t.Fatalf("查询失败时应返回 0，实际 %d", removed)
	}
}

func TestPurgeOnceReturnsZeroWhenNoCandidates(t *testing.T) {
	store := &fakeStore{}
	removed := PurgeOnce(context.Background(), store, &fakeObjects{}, &fakeRecorder{}, time.Now(), 10)
	if removed != 0 || store.listCalls != 1 {
		t.Fatalf("无候选时应查询一次并返回 0，实际 removed=%d calls=%d", removed, store.listCalls)
	}
}

func TestPurgeOnceStopsOnCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	store := &fakeStore{candidates: candidate()}

	if removed := PurgeOnce(ctx, store, &fakeObjects{}, &fakeRecorder{}, time.Now(), 10); removed != 0 {
		t.Fatalf("上下文已取消时不应清理，实际 %d", removed)
	}
	if store.listCalls != 0 {
		t.Fatalf("上下文已取消时不应查询，实际 %d", store.listCalls)
	}
}

func TestRunExitsWhenContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan struct{})
	go func() {
		Run(ctx, &fakeStore{}, &fakeObjects{}, &fakeRecorder{}, time.Hour, time.Hour, 10)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("上下文取消后 Run 应立即返回")
	}
}

type fakePruner struct {
	removed int
	err     error
	calls   int
	cutoff  time.Time
}

func (f *fakePruner) PruneStaging(_ context.Context, olderThan time.Time) (int, error) {
	f.calls++
	f.cutoff = olderThan
	return f.removed, f.err
}

func TestRunStagingCleanupPrunesBeforeExit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	pruner := &fakePruner{removed: 2}

	done := make(chan struct{})
	go func() {
		RunStagingCleanup(ctx, pruner, time.Hour, time.Hour)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("上下文取消后 RunStagingCleanup 应立即返回")
	}
	if pruner.calls != 1 {
		t.Fatalf("上下文取消前应先执行一轮清理，实际调用 %d 次", pruner.calls)
	}
}

func TestRunStagingCleanupIgnoresNilPruner(t *testing.T) {
	RunStagingCleanup(context.Background(), nil, time.Hour, time.Hour)
}
