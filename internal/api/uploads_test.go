package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/idempotency"
	"aggrelay/internal/storage"
	"aggrelay/internal/upload"
)

// stubUploadStore 是分片会话存储的进程内桩实现，覆盖处理器的状态与幂等分支。
type stubUploadStore struct {
	mu       sync.Mutex
	sessions map[string]*upload.Session
	parts    map[string]map[int]*upload.Part
}

func newStubUploadStore() *stubUploadStore {
	return &stubUploadStore{
		sessions: make(map[string]*upload.Session),
		parts:    make(map[string]map[int]*upload.Part),
	}
}

func (s *stubUploadStore) Create(_ context.Context, session *upload.Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sessions[session.ID]; ok {
		return upload.ErrStateConflict
	}
	copied := *session
	s.sessions[session.ID] = &copied
	s.parts[session.ID] = make(map[int]*upload.Part)
	return nil
}

func (s *stubUploadStore) Get(_ context.Context, tenantID, uploaderUserID, uploadID string) (*upload.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[uploadID]
	if !ok || session.TenantID != tenantID || session.UploaderUserID != uploaderUserID {
		return nil, upload.ErrNotFound
	}
	copied := *session
	return &copied, nil
}

func (s *stubUploadStore) ListParts(_ context.Context, tenantID, uploadID string) ([]*upload.Part, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[uploadID]
	if !ok || session.TenantID != tenantID {
		return nil, upload.ErrNotFound
	}
	stored := s.parts[uploadID]
	parts := make([]*upload.Part, 0, len(stored))
	for index := 0; index < session.ChunkCount; index++ {
		if part, ok := stored[index]; ok {
			copied := *part
			parts = append(parts, &copied)
		}
	}
	return parts, nil
}

func (s *stubUploadStore) AddPart(_ context.Context, tenantID, uploadID string,
	index int, size int64, sha256 string) (bool, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[uploadID]
	if !ok || session.TenantID != tenantID {
		return false, "", upload.ErrNotFound
	}
	if existing, ok := s.parts[uploadID][index]; ok {
		return false, existing.SHA256, nil
	}
	s.parts[uploadID][index] = &upload.Part{
		UploadID:  uploadID,
		PartIndex: index,
		SizeBytes: size,
		SHA256:    sha256,
		CreatedAt: time.Now(),
	}
	return true, "", nil
}

func (s *stubUploadStore) DeletePart(_ context.Context, tenantID, uploadID string, index int, sha256 string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[uploadID]
	if !ok || session.TenantID != tenantID {
		return upload.ErrNotFound
	}
	if part, ok := s.parts[uploadID][index]; ok && part.SHA256 == sha256 {
		delete(s.parts[uploadID], index)
	}
	return nil
}

func (s *stubUploadStore) BeginMerge(_ context.Context, tenantID, uploaderUserID, uploadID string) (*upload.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[uploadID]
	if !ok || session.TenantID != tenantID || session.UploaderUserID != uploaderUserID {
		return nil, upload.ErrNotFound
	}
	if !session.ExpiresAt.After(time.Now()) {
		return nil, upload.ErrExpired
	}
	if session.Status != upload.StatusUploading {
		return nil, upload.ErrStateConflict
	}
	session.Status = upload.StatusMerging
	copied := *session
	return &copied, nil
}

func (s *stubUploadStore) AbortMerge(_ context.Context, tenantID, uploaderUserID, uploadID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[uploadID]
	if !ok || session.TenantID != tenantID || session.UploaderUserID != uploaderUserID {
		return upload.ErrNotFound
	}
	if session.Status == upload.StatusMerging {
		session.Status = upload.StatusUploading
	}
	return nil
}

func (s *stubUploadStore) MarkCompleted(_ context.Context, tenantID, uploaderUserID, uploadID, fileID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[uploadID]
	if !ok || session.TenantID != tenantID || session.UploaderUserID != uploaderUserID {
		return upload.ErrNotFound
	}
	if session.Status != upload.StatusMerging {
		return upload.ErrStateConflict
	}
	session.Status = upload.StatusCompleted
	session.CompletedFileID = fileID
	return nil
}

func (s *stubUploadStore) Cancel(_ context.Context, tenantID, uploaderUserID, uploadID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[uploadID]
	if !ok || session.TenantID != tenantID || session.UploaderUserID != uploaderUserID {
		return upload.ErrNotFound
	}
	if session.Status != upload.StatusUploading {
		return upload.ErrStateConflict
	}
	session.Status = upload.StatusCanceled
	return nil
}

func (s *stubUploadStore) ListExpired(_ context.Context, before time.Time, limit int) ([]*upload.ExpiredSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	expired := make([]*upload.ExpiredSession, 0, limit)
	for id, session := range s.sessions {
		if len(expired) >= limit {
			break
		}
		if session.Status == upload.StatusUploading && !session.ExpiresAt.After(before) {
			expired = append(expired, &upload.ExpiredSession{TenantID: session.TenantID, ID: id})
		}
	}
	return expired, nil
}

func (s *stubUploadStore) MarkExpired(_ context.Context, tenantID, uploadID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[uploadID]
	if !ok || session.TenantID != tenantID {
		return false, upload.ErrNotFound
	}
	if session.Status != upload.StatusUploading {
		return false, nil
	}
	session.Status = upload.StatusExpired
	return true, nil
}

func (s *stubUploadStore) put(session *upload.Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	copied := *session
	s.sessions[session.ID] = &copied
	if _, ok := s.parts[session.ID]; !ok {
		s.parts[session.ID] = make(map[int]*upload.Part)
	}
}

type uploadFixture struct {
	handler  *UploadHandler
	create   http.HandlerFunc
	get      http.HandlerFunc
	putPart  http.HandlerFunc
	complete http.HandlerFunc
	cancel   http.HandlerFunc
	objects  *storage.LocalStorage
	sessions *stubUploadStore
	meta     *stubMetaStore
	recorder *stubRecorder
}

// expiringObjectStore 在分片改名成功后立即把会话改为 expired，
// 固定“落盘完成与最终状态复核之间”的清理竞态。
type expiringObjectStore struct {
	*storage.LocalStorage
	sessions *stubUploadStore
	uploadID string
}

func (s *expiringObjectStore) MoveObject(ctx context.Context, srcKey, dstKey string) error {
	if err := s.LocalStorage.MoveObject(ctx, srcKey, dstKey); err != nil {
		return err
	}
	s.sessions.mu.Lock()
	s.sessions.sessions[s.uploadID].Status = upload.StatusExpired
	s.sessions.mu.Unlock()
	return nil
}

func newUploadFixture(t *testing.T, chunkSize int64) *uploadFixture {
	t.Helper()
	objects, err := storage.NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("构造本地存储失败: %v", err)
	}
	sessions := newStubUploadStore()
	meta := newStubMetaStore()
	recorder := &stubRecorder{}
	handler, err := NewUploadHandler(sessions, objects, meta, newStubIdemStore(), recorder,
		chunkSize, 1<<20, time.Hour)
	if err != nil {
		t.Fatalf("构造分片上传处理器失败: %v", err)
	}
	wrap := auth.RequireAuth(stubVerifier{claims: &auth.Claims{
		TenantID: testTenantID,
		UserID:   testAdminID,
	}})
	return &uploadFixture{
		handler:  handler,
		create:   wrap(handler.Create),
		get:      wrap(handler.Get),
		putPart:  wrap(handler.PutPart),
		complete: wrap(handler.Complete),
		cancel:   wrap(handler.Cancel),
		objects:  objects,
		sessions: sessions,
		meta:     meta,
		recorder: recorder,
	}
}

func newCreateRequest(payload string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/files/uploads", strings.NewReader(payload))
	r.Header.Set("Authorization", "Bearer test-token")
	return r
}

func newPartRequest(uploadID string, index int, content []byte, key string) *http.Request {
	r := httptest.NewRequest(http.MethodPut,
		"/api/v1/files/uploads/"+uploadID+"/parts/"+itoa(index), bytes.NewReader(content))
	r = pathvar.WithVars(r, map[string]string{"upload_id": uploadID, "index": itoa(index)})
	r.Header.Set("Authorization", "Bearer test-token")
	if key != "" {
		r.Header.Set(idempotency.HeaderKey, key)
	}
	return r
}

func newSessionRequest(method, uploadID, suffix, key string) *http.Request {
	r := httptest.NewRequest(method, "/api/v1/files/uploads/"+uploadID+suffix, nil)
	r = pathvar.WithVars(r, map[string]string{"upload_id": uploadID})
	r.Header.Set("Authorization", "Bearer test-token")
	if key != "" {
		r.Header.Set(idempotency.HeaderKey, key)
	}
	return r
}

func itoa(value int) string {
	return formatInt(value)
}

func formatInt(value int) string {
	if value == 0 {
		return "0"
	}
	digits := make([]byte, 0, 10)
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}

func createUpload(t *testing.T, fx *uploadFixture, size int64, sha256 string) string {
	t.Helper()
	payload := `{"file_name":"report.bin","size_bytes":` + formatInt(int(size)) + ``
	if sha256 != "" {
		payload += `,"sha256":"` + sha256 + `"`
	}
	payload += `}`
	rec := httptest.NewRecorder()
	fx.create(rec, newCreateRequest(payload))
	if rec.Code != http.StatusCreated {
		t.Fatalf("创建会话应返回 201，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var resp uploadCreateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析创建响应失败: %v", err)
	}
	return resp.UploadID
}

func TestCreateUploadClampsDefaultChunkSize(t *testing.T) {
	fx := newUploadFixture(t, 8)
	rec := httptest.NewRecorder()
	fx.create(rec, newCreateRequest(`{"file_name":"a.txt","size_bytes":3}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("创建会话应返回 201，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var resp uploadCreateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if resp.ChunkSize != 3 || resp.ChunkCount != 1 {
		t.Fatalf("小文件应按实际大小切分，实际 chunk_size=%d count=%d", resp.ChunkSize, resp.ChunkCount)
	}
}

func TestCreateUploadRejectsInvalidRequests(t *testing.T) {
	fx := newUploadFixture(t, 4)
	cases := []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"非法 JSON", `{`, http.StatusBadRequest, "invalid_upload_request"},
		{"空文件名", `{"file_name":"  ","size_bytes":4}`, http.StatusBadRequest, "invalid_file_name"},
		{"非正大小", `{"file_name":"a","size_bytes":0}`, http.StatusBadRequest, "invalid_upload_request"},
		{"超过上传上限", `{"file_name":"a","size_bytes":2097152}`, http.StatusRequestEntityTooLarge, "file_size_too_large"},
		{"显式分片过小", `{"file_name":"a","size_bytes":1048576,"chunk_size":1024}`, http.StatusBadRequest, "invalid_upload_request"},
		{"显式分片大于文件", `{"file_name":"a","size_bytes":1048576,"chunk_size":2097152}`, http.StatusBadRequest, "invalid_upload_request"},
		{"非法摘要", `{"file_name":"a","size_bytes":4,"sha256":"xyz"}`, http.StatusBadRequest, "invalid_upload_request"},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		fx.create(rec, newCreateRequest(tc.body))
		if rec.Code != tc.status {
			t.Fatalf("%s: 状态码应为 %d，实际 %d: %s", tc.name, tc.status, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), tc.code) {
			t.Fatalf("%s: 错误码应为 %s，实际 %s", tc.name, tc.code, rec.Body.String())
		}
	}
}

func TestUploadPartsAndComplete(t *testing.T) {
	fx := newUploadFixture(t, 4)
	content := []byte("abcdef")
	uploadID := createUpload(t, fx, int64(len(content)), "")

	rec := httptest.NewRecorder()
	fx.putPart(rec, newPartRequest(uploadID, 0, content[:4], "chunk-key-0001"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("分片 0 应返回 204，实际 %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	fx.putPart(rec, newPartRequest(uploadID, 1, content[4:], "chunk-key-0002"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("分片 1 应返回 204，实际 %d: %s", rec.Code, rec.Body.String())
	}

	// 同片同内容、不同幂等键：幂等成功，不覆盖。
	rec = httptest.NewRecorder()
	fx.putPart(rec, newPartRequest(uploadID, 0, content[:4], "chunk-key-0003"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("重复相同分片应返回 204，实际 %d", rec.Code)
	}
	// 同片不同内容：冲突。
	rec = httptest.NewRecorder()
	fx.putPart(rec, newPartRequest(uploadID, 0, []byte("zzzz"), "chunk-key-0004"))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "chunk_conflict") {
		t.Fatalf("不同内容分片应返回 409 chunk_conflict，实际 %d: %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	fx.complete(rec, newSessionRequest(http.MethodPost, uploadID, "/complete", "complete-key-0001"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("合并应返回 201，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var resp fileUploadResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析合并响应失败: %v", err)
	}
	if resp.SizeBytes != int64(len(content)) || resp.SHA256 != contentHash(content) {
		t.Fatalf("合并结果不匹配: %+v", resp)
	}
	if fx.meta.insertCount() != 1 {
		t.Fatalf("应写入 1 条文件元数据，实际 %d", fx.meta.insertCount())
	}

	actions := map[string]int{}
	for _, event := range fx.recorder.events {
		actions[event.Action]++
	}
	if actions[audit.ActionFileUploadCreate] != 1 || actions[audit.ActionFileUploadChunk] != 2 ||
		actions[audit.ActionFileUpload] != 1 {
		t.Fatalf("审计动作计数不匹配: %+v", actions)
	}

	// 会话完成后再次合并按幂等成功返回 201。
	rec = httptest.NewRecorder()
	fx.complete(rec, newSessionRequest(http.MethodPost, uploadID, "/complete", "complete-key-0002"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("已完成会话再次合并应返回 201，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get(idempotency.ReplayHeader) != "true" {
		t.Fatal("已完成会话应标记为重放")
	}
}

func TestPutPartReplaysSameIdempotencyKey(t *testing.T) {
	fx := newUploadFixture(t, 4)
	uploadID := createUpload(t, fx, 3, "")

	rec := httptest.NewRecorder()
	fx.putPart(rec, newPartRequest(uploadID, 0, []byte("abc"), "chunk-key-0001"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("分片上传应返回 204，实际 %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	fx.putPart(rec, newPartRequest(uploadID, 0, []byte("abc"), "chunk-key-0001"))
	if rec.Code != http.StatusNoContent || rec.Header().Get(idempotency.ReplayHeader) != "true" {
		t.Fatalf("相同幂等键应重放 204，实际 %d header=%q", rec.Code, rec.Header().Get(idempotency.ReplayHeader))
	}
	rec = httptest.NewRecorder()
	fx.putPart(rec, newPartRequest(uploadID, 0, []byte("abd"), "chunk-key-0001"))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "idempotency_key_reused") {
		t.Fatalf("同键不同内容应返回 409，实际 %d: %s", rec.Code, rec.Body.String())
	}
}

func TestPutPartRejectsWrongSizeAndHash(t *testing.T) {
	fx := newUploadFixture(t, 4)
	uploadID := createUpload(t, fx, 6, "")

	rec := httptest.NewRecorder()
	fx.putPart(rec, newPartRequest(uploadID, 0, []byte("abc"), "chunk-key-0001"))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "upload_size_mismatch") {
		t.Fatalf("分片大小不符应返回 400，实际 %d: %s", rec.Code, rec.Body.String())
	}

	req := newPartRequest(uploadID, 0, []byte("abcd"), "chunk-key-0002")
	req.Header.Set(headerChunkSHA256, strings.Repeat("0", 64))
	rec = httptest.NewRecorder()
	fx.putPart(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_chunk_hash") {
		t.Fatalf("分片摘要不符应返回 400，实际 %d: %s", rec.Code, rec.Body.String())
	}
}

func TestPutPartCompensatesWhenSessionExpiresAfterMove(t *testing.T) {
	fx := newUploadFixture(t, 4)
	uploadID := createUpload(t, fx, 4, "")
	fx.handler.objects = &expiringObjectStore{
		LocalStorage: fx.objects,
		sessions:     fx.sessions,
		uploadID:     uploadID,
	}

	rec := httptest.NewRecorder()
	fx.putPart(rec, newPartRequest(uploadID, 0, []byte("abcd"), "chunk-race-0001"))
	if rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), "upload_expired") {
		t.Fatalf("落盘后会话过期应返回 410，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := fx.objects.HeadObject(context.Background(),
		chunkObjectKey(testTenantID, uploadID, 0)); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("竞态落盘对象必须被补偿删除，实际错误: %v", err)
	}
	parts, err := fx.sessions.ListParts(context.Background(), testTenantID, uploadID)
	if err != nil {
		t.Fatalf("查询分片记录失败: %v", err)
	}
	if len(parts) != 0 {
		t.Fatalf("竞态登记记录必须被补偿删除: %+v", parts)
	}
}

func TestCompleteRejectsIncompleteAndChecksumMismatch(t *testing.T) {
	fx := newUploadFixture(t, 4)
	uploadID := createUpload(t, fx, 6, "")

	rec := httptest.NewRecorder()
	fx.complete(rec, newSessionRequest(http.MethodPost, uploadID, "/complete", "complete-key-0001"))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "upload_incomplete") {
		t.Fatalf("缺少分片应返回 409，实际 %d: %s", rec.Code, rec.Body.String())
	}

	uploadID = createUpload(t, fx, 6, strings.Repeat("0", 64))
	for index, chunk := range [][]byte{[]byte("abcd"), []byte("ef")} {
		rec = httptest.NewRecorder()
		fx.putPart(rec, newPartRequest(uploadID, index, chunk, "chunk-key-"+formatInt(index)+"0000"))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("分片 %d 应返回 204，实际 %d", index, rec.Code)
		}
	}
	rec = httptest.NewRecorder()
	fx.complete(rec, newSessionRequest(http.MethodPost, uploadID, "/complete", "complete-key-0002"))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "upload_checksum_mismatch") {
		t.Fatalf("摘要不符应返回 409，实际 %d: %s", rec.Code, rec.Body.String())
	}
	session, err := fx.sessions.Get(context.Background(), testTenantID, testAdminID, uploadID)
	if err != nil {
		t.Fatalf("查询会话失败: %v", err)
	}
	if session.Status != upload.StatusUploading {
		t.Fatalf("摘要不符后会话应回到 uploading，实际 %s", session.Status)
	}
}

func TestUploadSessionExpiredAndNotFound(t *testing.T) {
	fx := newUploadFixture(t, 4)
	expiredID := "44444444-4444-4444-4444-444444444444"
	fx.sessions.put(&upload.Session{
		ID:             expiredID,
		TenantID:       testTenantID,
		UploaderUserID: testAdminID,
		FileName:       "old.bin",
		ContentType:    "application/octet-stream",
		SizeBytes:      4,
		ChunkSize:      4,
		ChunkCount:     1,
		Status:         upload.StatusUploading,
		ExpiresAt:      time.Now().Add(-time.Hour),
	})

	rec := httptest.NewRecorder()
	fx.get(rec, newSessionRequest(http.MethodGet, expiredID, "", ""))
	if rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), "upload_expired") {
		t.Fatalf("过期会话应返回 410，实际 %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	fx.putPart(rec, newPartRequest(expiredID, 0, []byte("abcd"), "chunk-key-0001"))
	if rec.Code != http.StatusGone {
		t.Fatalf("过期会话上传分片应返回 410，实际 %d", rec.Code)
	}

	missingID := "55555555-5555-5555-5555-555555555555"
	rec = httptest.NewRecorder()
	fx.get(rec, newSessionRequest(http.MethodGet, missingID, "", ""))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "upload_not_found") {
		t.Fatalf("不存在会话应返回 404，实际 %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	fx.get(rec, newSessionRequest(http.MethodGet, "not-a-uuid", "", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("非法会话标识应返回 404，实际 %d", rec.Code)
	}
}

func TestCancelUploadIsIdempotent(t *testing.T) {
	fx := newUploadFixture(t, 4)
	uploadID := createUpload(t, fx, 4, "")

	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		fx.cancel(rec, newSessionRequest(http.MethodDelete, uploadID, "", "cancel-key-000"+formatInt(i)))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("第 %d 次取消应返回 204，实际 %d: %s", i+1, rec.Code, rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	fx.complete(rec, newSessionRequest(http.MethodPost, uploadID, "/complete", "complete-key-0001"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("已取消会话合并应返回 409，实际 %d", rec.Code)
	}
	cancels := 0
	for _, event := range fx.recorder.events {
		if event.Action == audit.ActionFileUploadCancel {
			cancels++
		}
	}
	if cancels != 1 {
		t.Fatalf("取消只应写 1 条审计，实际 %d", cancels)
	}
}

func TestUploadGetSkipsMissingChunkObjects(t *testing.T) {
	fx := newUploadFixture(t, 4)
	uploadID := createUpload(t, fx, 6, "")

	// 直接登记记录但不落盘，模拟磁盘分片缺失。
	if _, _, err := fx.sessions.AddPart(context.Background(), testTenantID, uploadID, 0, 4,
		contentHash([]byte("abcd"))); err != nil {
		t.Fatalf("登记分片失败: %v", err)
	}
	rec := httptest.NewRecorder()
	fx.get(rec, newSessionRequest(http.MethodGet, uploadID, "", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("查询会话应返回 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var resp uploadSessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if len(resp.UploadedParts) != 0 {
		t.Fatalf("磁盘缺失的分片不应返回，实际 %+v", resp.UploadedParts)
	}
}

func TestUploadHandlerRequiresDependencies(t *testing.T) {
	if _, err := NewUploadHandler(nil, nil, nil, nil, nil, 4, 8, time.Hour); err == nil {
		t.Fatal("依赖为空应构造失败")
	}
	objects, err := storage.NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("构造本地存储失败: %v", err)
	}
	if _, err := NewUploadHandler(newStubUploadStore(), objects, newStubMetaStore(),
		newStubIdemStore(), nil, 0, 8, time.Hour); err == nil {
		t.Fatal("分片大小为零应构造失败")
	}
	if _, err := NewUploadHandler(newStubUploadStore(), objects, newStubMetaStore(),
		newStubIdemStore(), nil, 4, 8, 0); err == nil {
		t.Fatal("会话有效期为非正数应构造失败")
	}
}
