package upload

import (
	"context"
	"sync"
	"testing"
	"time"
)

type cleanupStoreStub struct {
	mu       sync.Mutex
	sessions []*ExpiredSession
	status   map[string]string
	order    []string
}

func (s *cleanupStoreStub) Create(context.Context, *Session) error { return nil }
func (s *cleanupStoreStub) Get(context.Context, string, string, string) (*Session, error) {
	return nil, ErrNotFound
}
func (s *cleanupStoreStub) ListParts(context.Context, string, string) ([]*Part, error) {
	return nil, nil
}
func (s *cleanupStoreStub) AddPart(context.Context, string, string, int, int64, string) (bool, string, error) {
	return false, "", nil
}
func (s *cleanupStoreStub) DeletePart(context.Context, string, string, int, string) error {
	return nil
}
func (s *cleanupStoreStub) BeginMerge(context.Context, string, string, string) (*Session, error) {
	return nil, ErrStateConflict
}
func (s *cleanupStoreStub) AbortMerge(context.Context, string, string, string) error { return nil }
func (s *cleanupStoreStub) MarkCompleted(context.Context, string, string, string, string) error {
	return nil
}
func (s *cleanupStoreStub) Cancel(context.Context, string, string, string) error { return nil }

func (s *cleanupStoreStub) ListExpired(context.Context, time.Time, int) ([]*ExpiredSession, error) {
	return append([]*ExpiredSession(nil), s.sessions...), nil
}

func (s *cleanupStoreStub) MarkExpired(_ context.Context, _, uploadID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.order = append(s.order, "mark:"+uploadID)
	if s.status[uploadID] != StatusUploading {
		return false, nil
	}
	s.status[uploadID] = StatusExpired
	return true, nil
}

type cleanupRemoverStub struct {
	mu       sync.Mutex
	order    *[]string
	failOnce map[string]bool
}

func (r *cleanupRemoverStub) RemoveChunks(_ context.Context, _, uploadID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	*r.order = append(*r.order, "remove:"+uploadID)
	if r.failOnce[uploadID] {
		delete(r.failOnce, uploadID)
		return context.DeadlineExceeded
	}
	return nil
}

func TestCleanupOnceMarksBeforeRemovingChunks(t *testing.T) {
	store := &cleanupStoreStub{
		sessions: []*ExpiredSession{{TenantID: testTenant, ID: testUploadID}},
		status:   map[string]string{testUploadID: StatusUploading},
	}
	remover := &cleanupRemoverStub{order: &store.order}

	got := CleanupOnce(context.Background(), store, remover, nil, 10)
	if got != 1 {
		t.Fatalf("应清理 1 个会话, got %d", got)
	}
	if len(store.order) < 2 || store.order[0] != "mark:"+testUploadID || store.order[1] != "remove:"+testUploadID {
		t.Fatalf("必须先标记过期再删分片, order=%v", store.order)
	}
}

func TestCleanupOnceSkipsChunkDeleteWhenClaimLost(t *testing.T) {
	store := &cleanupStoreStub{
		sessions: []*ExpiredSession{{TenantID: testTenant, ID: testUploadID}},
		status:   map[string]string{testUploadID: StatusMerging},
	}
	remover := &cleanupRemoverStub{order: &store.order}

	got := CleanupOnce(context.Background(), store, remover, nil, 10)
	if got != 0 {
		t.Fatalf("未抢占成功时不应计数, got %d", got)
	}
	for _, step := range store.order {
		if step == "remove:"+testUploadID {
			t.Fatalf("未抢占时不得删分片: %v", store.order)
		}
	}
}

func TestCleanupOnceRetriesChunksForExpiredSession(t *testing.T) {
	store := &cleanupStoreStub{
		sessions: []*ExpiredSession{{
			TenantID: testTenant,
			ID:       testUploadID,
			Status:   StatusUploading,
		}},
		status: map[string]string{testUploadID: StatusUploading},
	}
	remover := &cleanupRemoverStub{
		order:    &store.order,
		failOnce: map[string]bool{testUploadID: true},
	}

	if got := CleanupOnce(context.Background(), store, remover, nil, 10); got != 0 {
		t.Fatalf("首次删盘失败不应计为成功, got %d", got)
	}
	store.sessions[0].Status = StatusExpired
	if got := CleanupOnce(context.Background(), store, remover, nil, 10); got != 1 {
		t.Fatalf("已 expired 会话下一轮应重试删盘, got %d", got)
	}

	removes := 0
	for _, step := range store.order {
		if step == "remove:"+testUploadID {
			removes++
		}
	}
	if removes != 2 {
		t.Fatalf("删盘失败后应重试，实际调用 %d 次: %v", removes, store.order)
	}
}
