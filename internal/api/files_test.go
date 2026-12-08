package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/filemeta"
	"aggrelay/internal/idempotency"
	"aggrelay/internal/storage"
)

const uploadTestKey = "upload-20261127-0001"

// stubIdemStore 是幂等 Store 的进程内桩实现，覆盖上传 handler 的幂等分支。
type stubIdemStore struct {
	mu      sync.Mutex
	records map[string]*idempotency.Record
}

func newStubIdemStore() *stubIdemStore {
	return &stubIdemStore{records: make(map[string]*idempotency.Record)}
}

func recordMapKey(tenantID, scope, key string) string {
	return tenantID + "|" + scope + "|" + key
}

func (s *stubIdemStore) Claim(_ context.Context, rec idempotency.Record) (*idempotency.Record, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mapKey := recordMapKey(rec.TenantID, rec.Scope, rec.Key)
	if existing, ok := s.records[mapKey]; ok {
		return existing, false, nil
	}
	stored := rec
	s.records[mapKey] = &stored
	return nil, true, nil
}

func (s *stubIdemStore) Complete(_ context.Context, id string, status int, contentType string, body []byte, expiresAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for mapKey, rec := range s.records {
		if rec.ID != id {
			continue
		}
		rec.Status = idempotency.StatusCompleted
		rec.ResponseStatus = status
		rec.ResponseContentType = contentType
		rec.ResponseBody = append([]byte(nil), body...)
		rec.ExpiresAt = expiresAt
		s.records[mapKey] = rec
		return nil
	}
	return errors.New("记录不存在")
}

func (s *stubIdemStore) Release(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for mapKey, rec := range s.records {
		if rec.ID == id {
			delete(s.records, mapKey)
			return nil
		}
	}
	return nil
}

func (s *stubIdemStore) DeleteExpired(context.Context, time.Time, int) (int64, error) {
	return 0, nil
}

// stubMetaStore 是文件元数据存取的进程内桩实现。
type stubMetaStore struct {
	mu         sync.Mutex
	inserted   []*filemeta.FileMeta
	insertErr  error
	lookupErr  error
	listErr    error
	deleteErr  error
	restoreErr error
	byID       map[string]*filemeta.FileMeta
}

func newStubMetaStore() *stubMetaStore {
	return &stubMetaStore{byID: make(map[string]*filemeta.FileMeta)}
}

func (s *stubMetaStore) Insert(_ context.Context, m *filemeta.FileMeta) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.insertErr != nil {
		return s.insertErr
	}
	s.inserted = append(s.inserted, m)
	s.byID[m.ID] = m
	return nil
}

func (s *stubMetaStore) GetByTenantAndID(_ context.Context, tenantID, id string) (*filemeta.FileMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.byID[id]
	if !ok || m.TenantID != tenantID {
		return nil, filemeta.ErrNotFound
	}
	return m, nil
}

func (s *stubMetaStore) GetByTenantUploaderAndHash(_ context.Context,
	tenantID, uploaderUserID, sha256 string) (*filemeta.FileMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lookupErr != nil {
		return nil, s.lookupErr
	}
	for _, m := range s.byID {
		if m.TenantID == tenantID && m.UploaderUserID == uploaderUserID &&
			m.SHA256 == sha256 && m.Status == filemeta.StatusActive {
			return m, nil
		}
	}
	return nil, filemeta.ErrNotFound
}

func (s *stubMetaStore) ListByTenant(_ context.Context, tenantID string, opts filemeta.ListOptions) ([]*filemeta.FileMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listErr != nil {
		return nil, s.listErr
	}
	keyword := strings.ToLower(opts.FileName)
	matched := make([]*filemeta.FileMeta, 0, len(s.byID))
	for _, m := range s.byID {
		if m.TenantID != tenantID || m.Status != filemeta.StatusActive {
			continue
		}
		if keyword != "" && !strings.Contains(strings.ToLower(m.FileName), keyword) {
			continue
		}
		// 键集语义：仅保留严格位于游标位置（含）之后的行。
		if !opts.After.IsZero() {
			if m.CreatedAt.After(opts.After) {
				continue
			}
			if m.CreatedAt.Equal(opts.After) && m.ID >= opts.AfterID {
				continue
			}
		}
		matched = append(matched, m)
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].CreatedAt.Equal(matched[j].CreatedAt) {
			return matched[i].ID > matched[j].ID
		}
		return matched[i].CreatedAt.After(matched[j].CreatedAt)
	})
	// 与真实存储一致，多取一条供处理器判断是否还有下一页。
	fetch := opts.Limit + 1
	if len(matched) > fetch {
		matched = matched[:fetch]
	}
	return matched, nil
}

func (s *stubMetaStore) MarkDeleted(_ context.Context, tenantID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleteErr != nil {
		return s.deleteErr
	}
	m, ok := s.byID[id]
	if !ok || m.TenantID != tenantID || m.Status != filemeta.StatusActive {
		return filemeta.ErrNotFound
	}
	m.Status = filemeta.StatusDeleted
	return nil
}

func (s *stubMetaStore) Restore(_ context.Context, tenantID, id string, objectCheck ...func(objectKey string) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.restoreErr != nil {
		return s.restoreErr
	}
	m, ok := s.byID[id]
	if !ok || m.TenantID != tenantID || m.Status != filemeta.StatusDeleted {
		return filemeta.ErrNotFound
	}
	if len(objectCheck) > 0 && objectCheck[0] != nil {
		if err := objectCheck[0](m.ObjectKey); err != nil {
			return err
		}
	}
	m.Status = filemeta.StatusActive
	return nil
}

func (s *stubMetaStore) insertCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.inserted)
}

type fileHandlerFixture struct {
	upload   http.HandlerFunc
	download http.HandlerFunc
	lookup   http.HandlerFunc
	list     http.HandlerFunc
	remove   http.HandlerFunc
	restore  http.HandlerFunc
	rawMeta  *FileHandler
	objects  *storage.LocalStorage
	meta     *stubMetaStore
	idem     *stubIdemStore
	recorder *stubRecorder
	root     string
}

func newFileFixture(t *testing.T, recorder *stubRecorder, maxUploadBytes int64) *fileHandlerFixture {
	t.Helper()
	objects, err := storage.NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("构造本地存储失败: %v", err)
	}
	meta := newStubMetaStore()
	handler, err := NewFileHandler(objects, meta, newStubIdemStore(), recorder, maxUploadBytes)
	if err != nil {
		t.Fatalf("构造文件处理器失败: %v", err)
	}
	wrap := auth.RequireAuth(stubVerifier{claims: &auth.Claims{
		TenantID: testTenantID,
		UserID:   testAdminID,
	}})
	return &fileHandlerFixture{
		upload:   wrap(handler.Upload),
		download: wrap(handler.Download),
		lookup:   wrap(handler.LookupByHash),
		list:     wrap(handler.List),
		remove:   wrap(handler.Delete),
		restore:  wrap(handler.Restore),
		rawMeta:  handler,
		objects:  objects,
		meta:     meta,
		idem:     handler.idempotency.(*stubIdemStore),
		recorder: recorder,
		root:     objects.Root(),
	}
}

func newUploadRequest(content []byte, key, fileName, contentType string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/files", bytes.NewReader(content))
	r.Header.Set("Authorization", "Bearer test-token")
	if key != "" {
		r.Header.Set(idempotency.HeaderKey, key)
	}
	if fileName != "" {
		r.Header.Set(headerFileName, fileName)
	}
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	return r
}

func contentHash(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func TestUploadFileSuccess(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)
	content := []byte("aggrelay 阶段5 文件内容")

	rec := httptest.NewRecorder()
	fx.upload(rec, newUploadRequest(content, uploadTestKey, "设计图.png", "image/png"))

	if rec.Code != http.StatusCreated {
		t.Fatalf("上传应返回 201，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("上传响应必须禁止缓存，实际 %q", got)
	}

	var resp fileUploadResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if resp.FileName != "设计图.png" || resp.ContentType != "image/png" ||
		resp.SizeBytes != int64(len(content)) || resp.SHA256 != contentHash(content) {
		t.Fatalf("响应字段不匹配: %+v", resp)
	}

	if fx.meta.insertCount() != 1 {
		t.Fatalf("应写入 1 条元数据，实际 %d", fx.meta.insertCount())
	}
	inserted := fx.meta.inserted[0]
	if inserted.ID != resp.ID || inserted.TenantID != testTenantID || inserted.UploaderUserID != testAdminID {
		t.Fatalf("元数据租户与上传者必须来自认证声明: %+v", inserted)
	}
	if inserted.ObjectKey != strings.ToLower(inserted.ObjectKey) ||
		strings.Contains(inserted.ObjectKey, "..") || strings.Contains(inserted.ObjectKey, "设计图") {
		t.Fatalf("对象键必须由服务端受控生成: %q", inserted.ObjectKey)
	}
	size, err := fx.objects.HeadObject(context.Background(), inserted.ObjectKey)
	if err != nil || size != int64(len(content)) {
		t.Fatalf("正式对象应已落盘: size=%d err=%v", size, err)
	}

	// 临时目录不得遗留 staging 对象。
	stagingDir := filepath.Join(fx.root, testTenantID, "staging")
	if entries, err := os.ReadDir(stagingDir); err == nil && len(entries) > 0 {
		t.Fatalf("staging 目录应被清空，实际 %d 项", len(entries))
	}

	uploads := 0
	for _, event := range fx.recorder.events {
		if event.Action == audit.ActionFileUpload && event.Result == audit.ResultSuccess &&
			event.TenantID == testTenantID && event.Reason == "uploaded_file:"+resp.ID {
			uploads++
		}
	}
	if uploads != 1 {
		t.Fatalf("上传成功应写 1 条 file.upload 审计，实际 %d", uploads)
	}
}

func TestUploadReplaysCompletedRecord(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)
	content := []byte("same content")
	first := httptest.NewRecorder()
	fx.upload(first, newUploadRequest(content, uploadTestKey, "a.txt", "text/plain"))
	if first.Code != http.StatusCreated {
		t.Fatalf("首次上传应返回 201，实际 %d", first.Code)
	}

	second := httptest.NewRecorder()
	fx.upload(second, newUploadRequest(content, uploadTestKey, "a.txt", "text/plain"))
	if second.Code != http.StatusCreated {
		t.Fatalf("重放应返回 201，实际 %d: %s", second.Code, second.Body.String())
	}
	if got := second.Header().Get(idempotency.ReplayHeader); got != "true" {
		t.Fatalf("重放必须标记 %s，实际 %q", idempotency.ReplayHeader, got)
	}
	if second.Body.String() != first.Body.String() {
		t.Fatalf("重放响应体必须与首次一致:\n首次 %s\n重放 %s", first.Body.String(), second.Body.String())
	}
	if fx.meta.insertCount() != 1 {
		t.Fatalf("重放不得重复写元数据，实际 %d", fx.meta.insertCount())
	}
}

func TestUploadConflictOnDifferentContent(t *testing.T) {
	recorder := &stubRecorder{}
	fx := newFileFixture(t, recorder, 1<<20)

	first := httptest.NewRecorder()
	fx.upload(first, newUploadRequest([]byte("content-one"), uploadTestKey, "a.txt", "text/plain"))
	if first.Code != http.StatusCreated {
		t.Fatalf("首次上传应返回 201，实际 %d", first.Code)
	}

	second := httptest.NewRecorder()
	fx.upload(second, newUploadRequest([]byte("content-two"), uploadTestKey, "a.txt", "text/plain"))
	if second.Code != http.StatusConflict {
		t.Fatalf("同键不同内容应返回 409，实际 %d: %s", second.Code, second.Body.String())
	}
	assertLoginError(t, second, http.StatusConflict, "idempotency_key_reused")
	if fx.meta.insertCount() != 1 {
		t.Fatalf("冲突请求不得写元数据，实际 %d", fx.meta.insertCount())
	}

	conflicts := 0
	for _, event := range recorder.events {
		if event.Action == audit.ActionIdempotencyConflict && event.Result == audit.ResultFailure {
			conflicts++
		}
	}
	if conflicts != 1 {
		t.Fatalf("冲突应写 1 条幂等冲突审计，实际 %d", conflicts)
	}
}

func TestUploadInProgressReturnsConflict(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)
	content := []byte("in flight content")
	existing := &idempotency.Record{
		ID:          "44444444-4444-4444-4444-444444444444",
		TenantID:    testTenantID,
		Scope:       "POST /api/v1/files",
		Key:         uploadTestKey,
		RequestHash: contentHash(content),
		Status:      idempotency.StatusInProgress,
	}
	fx.idem.records[recordMapKey(testTenantID, existing.Scope, uploadTestKey)] = existing

	rec := httptest.NewRecorder()
	fx.upload(rec, newUploadRequest(content, uploadTestKey, "a.txt", "text/plain"))

	if rec.Code != http.StatusConflict {
		t.Fatalf("处理中应返回 409，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "1" {
		t.Fatalf("处理中必须返回 Retry-After: 1，实际 %q", got)
	}
	if fx.meta.insertCount() != 0 {
		t.Fatalf("处理中冲突不得写元数据，实际 %d", fx.meta.insertCount())
	}
}

func TestUploadRejectsOversizedBody(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 16)
	content := bytes.Repeat([]byte("x"), 32)

	rec := httptest.NewRecorder()
	fx.upload(rec, newUploadRequest(content, uploadTestKey, "a.bin", ""))

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("超限应返回 413，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "file_size_too_large") {
		t.Fatalf("超限错误码应为 file_size_too_large: %s", rec.Body.String())
	}
	if fx.meta.insertCount() != 0 {
		t.Fatalf("超限请求不得写元数据，实际 %d", fx.meta.insertCount())
	}
}

func TestUploadRejectsMissingOrInvalidKey(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)
	content := []byte("payload")

	cases := map[string]*http.Request{
		"缺少幂等键": newUploadRequest(content, "", "a.txt", "text/plain"),
		"键过短":   newUploadRequest(content, "short", "a.txt", "text/plain"),
		"键含空格":  newUploadRequest(content, "key with space", "a.txt", "text/plain"),
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			fx.upload(rec, req)
			assertLoginError(t, rec, http.StatusBadRequest, "invalid_idempotency_key")
			if fx.meta.insertCount() != 0 {
				t.Fatal("非法幂等键不得写元数据")
			}
		})
	}
}

func TestUploadRejectsInvalidFileName(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)
	content := []byte("payload")

	cases := map[string]*http.Request{
		"缺少文件名":   newUploadRequest(content, uploadTestKey, "", "text/plain"),
		"文件名含回车":  newUploadRequest(content, uploadTestKey, "a\rb.txt", "text/plain"),
		"文件名含换行":  newUploadRequest(content, uploadTestKey, "a\nb.txt", "text/plain"),
		"文件名含控制符": newUploadRequest(content, uploadTestKey, "a\x01b.txt", "text/plain"),
		"文件名超长":   newUploadRequest(content, uploadTestKey, strings.Repeat("名", 128)+"x", "text/plain"),
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			fx.upload(rec, req)
			assertLoginError(t, rec, http.StatusBadRequest, "invalid_file_name")
			if fx.meta.insertCount() != 0 {
				t.Fatal("非法文件名不得写元数据")
			}
		})
	}
}

func TestUploadMetadataFailureCleansUp(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)
	fx.meta.insertErr = errors.New("connection reset")

	rec := httptest.NewRecorder()
	fx.upload(rec, newUploadRequest([]byte("content"), uploadTestKey, "a.txt", "text/plain"))

	assertLoginError(t, rec, http.StatusInternalServerError, "internal_error")
	// 占位应被释放，对象应被清理：根目录内不应残留任何文件。
	var found []string
	_ = filepath.WalkDir(fx.root, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			found = append(found, path)
		}
		return nil
	})
	if len(found) != 0 {
		t.Fatalf("元数据失败后不应残留对象: %v", found)
	}
}

func TestDownloadFileSuccess(t *testing.T) {
	recorder := &stubRecorder{}
	fx := newFileFixture(t, recorder, 1<<20)
	content := []byte("下载内容 bytes")
	meta := &filemeta.FileMeta{
		ID:             "55555555-5555-5555-5555-555555555555",
		TenantID:       testTenantID,
		UploaderUserID: testAdminID,
		FileName:       "设计图.png",
		ObjectKey:      testTenantID + "/202611/66666666-6666-6666-6666-666666666666",
		SHA256:         contentHash(content),
		SizeBytes:      int64(len(content)),
		ContentType:    "image/png",
		Status:         filemeta.StatusActive,
	}
	if _, _, err := fx.objects.PutObject(context.Background(), meta.ObjectKey, bytes.NewReader(content), 1<<20); err != nil {
		t.Fatalf("准备对象失败: %v", err)
	}
	fx.meta.byID[meta.ID] = meta

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+meta.ID, nil)
	req = pathvar.WithVars(req, map[string]string{"id": meta.ID})
	req.Header.Set("Authorization", "Bearer test-token")
	fx.download(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("下载应返回 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("Content-Type 不匹配: %q", got)
	}
	if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(content)) {
		t.Fatalf("Content-Length 不匹配: %q 期望 %q", got, strconv.Itoa(len(content)))
	}
	wantDisposition := "attachment; filename*=UTF-8''%E8%AE%BE%E8%AE%A1%E5%9B%BE.png"
	if got := rec.Header().Get("Content-Disposition"); got != wantDisposition {
		t.Fatalf("Content-Disposition 不匹配:\n期望 %s\n实际 %s", wantDisposition, got)
	}
	if !bytes.Equal(rec.Body.Bytes(), content) {
		t.Fatalf("下载内容不匹配: %q", rec.Body.String())
	}

	downloads := 0
	for _, event := range recorder.events {
		if event.Action == audit.ActionFileDownload && event.Result == audit.ResultSuccess &&
			event.Reason == "downloaded_file:"+meta.ID {
			downloads++
		}
	}
	if downloads != 1 {
		t.Fatalf("下载成功应写 1 条 file.download 审计，实际 %d", downloads)
	}
}

func TestDownloadSupportsRange(t *testing.T) {
	recorder := &stubRecorder{}
	fx := newFileFixture(t, recorder, 1<<20)
	content := []byte("0123456789abcdef")
	meta := &filemeta.FileMeta{
		ID:             "55555555-5555-5555-5555-555555555555",
		TenantID:       testTenantID,
		UploaderUserID: testAdminID,
		FileName:       "range.txt",
		ObjectKey:      testTenantID + "/202611/66666666-6666-6666-6666-666666666666",
		SHA256:         contentHash(content),
		SizeBytes:      int64(len(content)),
		ContentType:    "text/plain",
		Status:         filemeta.StatusActive,
	}
	if _, _, err := fx.objects.PutObject(context.Background(), meta.ObjectKey, bytes.NewReader(content), 1<<20); err != nil {
		t.Fatalf("准备对象失败: %v", err)
	}
	fx.meta.byID[meta.ID] = meta

	newRequest := func(rangeHeader string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+meta.ID, nil)
		req = pathvar.WithVars(req, map[string]string{"id": meta.ID})
		req.Header.Set("Authorization", "Bearer test-token")
		if rangeHeader != "" {
			req.Header.Set("Range", rangeHeader)
		}
		return req
	}

	countDownloads := func() int {
		cnt := 0
		for _, event := range recorder.events {
			if event.Action == audit.ActionFileDownload && event.Result == audit.ResultSuccess &&
				event.Reason == "downloaded_file:"+meta.ID {
				cnt++
			}
		}
		return cnt
	}

	t.Run("命中字节范围返回206", func(t *testing.T) {
		rec := httptest.NewRecorder()
		fx.download(rec, newRequest("bytes=4-7"))

		if rec.Code != http.StatusPartialContent {
			t.Fatalf("Range 命中应返回 206，实际 %d: %s", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Range"); got != "bytes 4-7/16" {
			t.Fatalf("Content-Range 不匹配: %q", got)
		}
		if got := rec.Header().Get("Accept-Ranges"); got != "bytes" {
			t.Fatalf("应声明 Accept-Ranges，实际 %q", got)
		}
		if !bytes.Equal(rec.Body.Bytes(), content[4:8]) {
			t.Fatalf("部分内容不匹配: %q", rec.Body.String())
		}
		if countDownloads() != 1 {
			t.Fatalf("206 成功应写 1 条 file.download 审计，实际 %d", countDownloads())
		}
	})

	t.Run("范围越界返回416且不写审计", func(t *testing.T) {
		rec := httptest.NewRecorder()
		fx.download(rec, newRequest("bytes=99-120"))

		if rec.Code != http.StatusRequestedRangeNotSatisfiable {
			t.Fatalf("非法范围应返回 416，实际 %d: %s", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Range"); got != "bytes */16" {
			t.Fatalf("416 应回显总长度，实际 %q", got)
		}
		if countDownloads() != 1 {
			t.Fatalf("416 不应新增下载审计，实际 %d", countDownloads())
		}
	})

	t.Run("无Range返回200全量", func(t *testing.T) {
		rec := httptest.NewRecorder()
		fx.download(rec, newRequest(""))

		if rec.Code != http.StatusOK {
			t.Fatalf("无 Range 应返回 200，实际 %d: %s", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Length"); got != strconv.Itoa(len(content)) {
			t.Fatalf("Content-Length 不匹配: %q", got)
		}
		if !bytes.Equal(rec.Body.Bytes(), content) {
			t.Fatalf("全量内容不匹配: %q", rec.Body.String())
		}
		if countDownloads() != 2 {
			t.Fatalf("200 成功应再写 1 条下载审计，实际 %d", countDownloads())
		}
	})
}

func TestDownloadRejectsCrossTenantAndMissing(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)
	meta := &filemeta.FileMeta{
		ID:             "55555555-5555-5555-5555-555555555555",
		TenantID:       testTenantID,
		UploaderUserID: testAdminID,
		FileName:       "a.txt",
		ObjectKey:      testTenantID + "/202611/66666666-6666-6666-6666-666666666666",
		SHA256:         contentHash([]byte("abc")),
		SizeBytes:      3,
		ContentType:    "text/plain",
		Status:         filemeta.StatusActive,
	}
	fx.meta.byID[meta.ID] = meta

	cases := []struct {
		name   string
		claims *auth.Claims
		id     string
		status string
	}{
		{name: "跨租户访问", claims: &auth.Claims{TenantID: "99999999-9999-9999-9999-999999999999", UserID: testAdminID}, id: meta.ID},
		{name: "文件不存在", claims: &auth.Claims{TenantID: testTenantID, UserID: testAdminID}, id: "77777777-7777-7777-7777-777777777777"},
		{name: "非 active 状态", claims: &auth.Claims{TenantID: testTenantID, UserID: testAdminID}, id: meta.ID, status: "deleted"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := meta
			if tc.status != "" {
				copyMeta := *meta
				copyMeta.Status = tc.status
				fx.meta.byID[meta.ID] = &copyMeta
				defer func() { fx.meta.byID[meta.ID] = target }()
			}
			// 直接包装裸处理器，避免内层认证中间件用默认租户覆盖声明。
			wrap := auth.RequireAuth(stubVerifier{claims: tc.claims})(fx.rawMeta.Download)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+tc.id, nil)
			req = pathvar.WithVars(req, map[string]string{"id": tc.id})
			req.Header.Set("Authorization", "Bearer test-token")
			wrap(rec, req)
			assertLoginError(t, rec, http.StatusNotFound, "file_not_found")
		})
	}

	// 非法 UUID 一律按不存在处理，避免存在性探测。
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/files/../../etc/passwd", nil)
	req = pathvar.WithVars(req, map[string]string{"id": "../../etc/passwd"})
	req.Header.Set("Authorization", "Bearer test-token")
	fx.download(rec, req)
	assertLoginError(t, rec, http.StatusNotFound, "file_not_found")
}

func TestDownloadObjectFailureReturns500(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)
	meta := &filemeta.FileMeta{
		ID:             "55555555-5555-5555-5555-555555555555",
		TenantID:       testTenantID,
		UploaderUserID: testAdminID,
		FileName:       "a.txt",
		ObjectKey:      testTenantID + "/202611/66666666-6666-6666-6666-666666666666",
		SHA256:         contentHash([]byte("abc")),
		SizeBytes:      3,
		ContentType:    "text/plain",
		Status:         filemeta.StatusActive,
	}
	fx.meta.byID[meta.ID] = meta

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+meta.ID, nil)
	req = pathvar.WithVars(req, map[string]string{"id": meta.ID})
	req.Header.Set("Authorization", "Bearer test-token")
	fx.download(rec, req)

	assertLoginError(t, rec, http.StatusInternalServerError, "internal_error")
}

func newLookupRequest(sha256 string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/files/by-hash/"+sha256, nil)
	req = pathvar.WithVars(req, map[string]string{"sha256": sha256})
	req.Header.Set("Authorization", "Bearer test-token")
	return req
}

func TestLookupByHashSuccess(t *testing.T) {
	recorder := &stubRecorder{}
	fx := newFileFixture(t, recorder, 1<<20)
	content := []byte("秒传内容")
	digest := contentHash(content)
	meta := &filemeta.FileMeta{
		ID:             "55555555-5555-5555-5555-555555555555",
		TenantID:       testTenantID,
		UploaderUserID: testAdminID,
		FileName:       "a.txt",
		ObjectKey:      testTenantID + "/202611/66666666-6666-6666-6666-666666666666",
		SHA256:         digest,
		SizeBytes:      int64(len(content)),
		ContentType:    "text/plain",
		Status:         filemeta.StatusActive,
	}
	fx.meta.byID[meta.ID] = meta

	rec := httptest.NewRecorder()
	fx.lookup(rec, newLookupRequest(digest))

	if rec.Code != http.StatusOK {
		t.Fatalf("秒传查询应返回 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("秒传响应必须禁止缓存，实际 %q", got)
	}
	var resp fileUploadResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if resp.ID != meta.ID || resp.SHA256 != digest || resp.FileName != meta.FileName ||
		resp.SizeBytes != meta.SizeBytes || resp.ContentType != meta.ContentType {
		t.Fatalf("响应字段不匹配: %+v", resp)
	}
	if len(recorder.events) != 0 {
		t.Fatalf("秒传查询只读元数据，不应写审计，实际 %d 条", len(recorder.events))
	}

	// 大写摘要应被归一化为小写后命中同一文件。
	upper := httptest.NewRecorder()
	fx.lookup(upper, newLookupRequest(strings.ToUpper(digest)))
	if upper.Code != http.StatusOK {
		t.Fatalf("大写摘要应归一化后命中，实际 %d: %s", upper.Code, upper.Body.String())
	}
}

func TestLookupByHashRejectsInvalidDigest(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)

	cases := map[string]string{
		"空摘要":   "",
		"过短":    "abc",
		"非十六进制": strings.Repeat("g", 64),
		"过长":    strings.Repeat("a", 65),
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			fx.lookup(rec, newLookupRequest(value))
			assertLoginError(t, rec, http.StatusBadRequest, "invalid_file_hash")
		})
	}
}

func TestLookupByHashIsolatesTenantAndUploader(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)
	digest := contentHash([]byte("abc"))
	meta := &filemeta.FileMeta{
		ID:             "55555555-5555-5555-5555-555555555555",
		TenantID:       testTenantID,
		UploaderUserID: testAdminID,
		FileName:       "a.txt",
		ObjectKey:      testTenantID + "/202611/66666666-6666-6666-6666-666666666666",
		SHA256:         digest,
		SizeBytes:      3,
		ContentType:    "text/plain",
		Status:         filemeta.StatusActive,
	}
	fx.meta.byID[meta.ID] = meta

	cases := []struct {
		name   string
		claims *auth.Claims
	}{
		{name: "跨租户", claims: &auth.Claims{TenantID: "99999999-9999-9999-9999-999999999999", UserID: testAdminID}},
		{name: "跨用户", claims: &auth.Claims{TenantID: testTenantID, UserID: "88888888-8888-8888-8888-888888888888"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 直接包装裸处理器，避免内层认证中间件用默认声明覆盖。
			wrap := auth.RequireAuth(stubVerifier{claims: tc.claims})(fx.rawMeta.LookupByHash)
			rec := httptest.NewRecorder()
			wrap(rec, newLookupRequest(digest))
			assertLoginError(t, rec, http.StatusNotFound, "file_hash_not_found")
		})
	}

	// 摘要未命中。
	missing := contentHash([]byte("not-stored"))
	rec := httptest.NewRecorder()
	fx.lookup(rec, newLookupRequest(missing))
	assertLoginError(t, rec, http.StatusNotFound, "file_hash_not_found")
}

func TestLookupByHashStoreFailureReturns500(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)
	fx.meta.lookupErr = errors.New("connection reset")

	rec := httptest.NewRecorder()
	fx.lookup(rec, newLookupRequest(contentHash([]byte("abc"))))
	assertLoginError(t, rec, http.StatusInternalServerError, "internal_error")
}

func newListRequest(query string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/files"+query, nil)
	req.Header.Set("Authorization", "Bearer test-token")
	return req
}

func listedMeta(id, digest string, created time.Time) *filemeta.FileMeta {
	return &filemeta.FileMeta{
		ID:             id,
		TenantID:       testTenantID,
		UploaderUserID: testAdminID,
		FileName:       id + ".txt",
		ObjectKey:      testTenantID + "/202611/" + id,
		SHA256:         digest,
		SizeBytes:      3,
		ContentType:    "text/plain",
		Status:         filemeta.StatusActive,
		CreatedAt:      created,
	}
}

func TestListFilesSuccess(t *testing.T) {
	recorder := &stubRecorder{}
	fx := newFileFixture(t, recorder, 1<<20)
	older := listedMeta("55555555-5555-5555-5555-555555555555",
		contentHash([]byte("old")), time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC))
	newer := listedMeta("66666666-6666-6666-6666-666666666666",
		contentHash([]byte("new")), time.Date(2026, 11, 27, 11, 0, 0, 0, time.UTC))
	fx.meta.byID[older.ID] = older
	fx.meta.byID[newer.ID] = newer

	rec := httptest.NewRecorder()
	fx.list(rec, newListRequest(""))

	if rec.Code != http.StatusOK {
		t.Fatalf("列表应返回 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("列表响应必须禁止缓存，实际 %q", got)
	}
	var resp fileListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if resp.Limit != 50 || resp.NextCursor != "" {
		t.Fatalf("未指定分页时应回显默认值且无下一页，实际 limit=%d cursor=%q",
			resp.Limit, resp.NextCursor)
	}
	if len(resp.Items) != 2 || resp.Items[0].ID != newer.ID || resp.Items[1].ID != older.ID {
		t.Fatalf("列表应按创建时间倒序，实际 %+v", resp.Items)
	}
	if len(recorder.events) != 0 {
		t.Fatalf("列表只读元数据，不应写审计，实际 %d 条", len(recorder.events))
	}
}

func TestListFilesPagination(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)
	older := listedMeta("55555555-5555-5555-5555-555555555555",
		contentHash([]byte("old")), time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC))
	newer := listedMeta("66666666-6666-6666-6666-666666666666",
		contentHash([]byte("new")), time.Date(2026, 11, 27, 11, 0, 0, 0, time.UTC))
	fx.meta.byID[older.ID] = older
	fx.meta.byID[newer.ID] = newer

	// 第一页：只取 1 条，应返回较新文件并给出下一页游标。
	firstRec := httptest.NewRecorder()
	fx.list(firstRec, newListRequest("?limit=1"))
	if firstRec.Code != http.StatusOK {
		t.Fatalf("首页应返回 200，实际 %d: %s", firstRec.Code, firstRec.Body.String())
	}
	var first fileListResponse
	if err := json.Unmarshal(firstRec.Body.Bytes(), &first); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if first.Limit != 1 || len(first.Items) != 1 || first.Items[0].ID != newer.ID {
		t.Fatalf("首页应只含较新文件，实际 limit=%d items=%+v", first.Limit, first.Items)
	}
	if first.NextCursor == "" {
		t.Fatal("还有下一页时 next_cursor 不得为空")
	}

	// 第二页：用服务端游标续读，应只剩较旧文件且无下一页。
	secondRec := httptest.NewRecorder()
	fx.list(secondRec, newListRequest("?limit=1&cursor="+first.NextCursor))
	if secondRec.Code != http.StatusOK {
		t.Fatalf("次页应返回 200，实际 %d: %s", secondRec.Code, secondRec.Body.String())
	}
	var second fileListResponse
	if err := json.Unmarshal(secondRec.Body.Bytes(), &second); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if len(second.Items) != 1 || second.Items[0].ID != older.ID {
		t.Fatalf("次页应只含较旧文件，实际 %+v", second.Items)
	}
	if second.NextCursor != "" {
		t.Fatalf("末页 next_cursor 必须为空，实际 %q", second.NextCursor)
	}
}

func TestListFilesFiltersByFileName(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)
	design := listedMeta("55555555-5555-5555-5555-555555555555",
		contentHash([]byte("design")), time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC))
	design.FileName = "Design-2026.png"
	report := listedMeta("66666666-6666-6666-6666-666666666666",
		contentHash([]byte("report")), time.Date(2026, 11, 27, 11, 0, 0, 0, time.UTC))
	report.FileName = "annual-report.pdf"
	fx.meta.byID[design.ID] = design
	fx.meta.byID[report.ID] = report

	rec := httptest.NewRecorder()
	// 过滤应为大小写不敏感的子串匹配。
	fx.list(rec, newListRequest("?file_name=REPORT"))

	if rec.Code != http.StatusOK {
		t.Fatalf("过滤列表应返回 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var resp fileListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if len(resp.Items) != 1 || resp.Items[0].ID != report.ID {
		t.Fatalf("应只返回文件名匹配的文件，实际 %+v", resp.Items)
	}
	if resp.NextCursor != "" {
		t.Fatalf("单页结果不应有下一页，实际 %q", resp.NextCursor)
	}
}

func TestListFilesEmptyReturnsArray(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)

	rec := httptest.NewRecorder()
	fx.list(rec, newListRequest(""))

	if rec.Code != http.StatusOK {
		t.Fatalf("空列表应返回 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("空列表 items 必须为数组而非 null: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"next_cursor":""`) {
		t.Fatalf("空列表 next_cursor 必须为空字符串: %s", rec.Body.String())
	}
}

func TestListFilesRejectsInvalidPagination(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)

	queries := []string{
		"?limit=0",
		"?limit=101",
		"?limit=abc",
		"?cursor=bad-cursor",
		"?file_name=" + strings.Repeat("a", 256),
	}
	for _, query := range queries {
		t.Run(query, func(t *testing.T) {
			rec := httptest.NewRecorder()
			fx.list(rec, newListRequest(query))
			assertLoginError(t, rec, http.StatusBadRequest, "invalid_request")
		})
	}
}

func TestListFilesStoreFailureReturns500(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)
	fx.meta.listErr = errors.New("connection reset")

	rec := httptest.NewRecorder()
	fx.list(rec, newListRequest(""))
	assertLoginError(t, rec, http.StatusInternalServerError, "internal_error")
}

func newDeleteRequest(id string) *http.Request {
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/files/"+id, nil)
	req = pathvar.WithVars(req, map[string]string{"id": id})
	req.Header.Set("Authorization", "Bearer test-token")
	return req
}

func TestDeleteFileSuccess(t *testing.T) {
	recorder := &stubRecorder{}
	fx := newFileFixture(t, recorder, 1<<20)
	content := []byte("待删除内容")
	meta := listedMeta("55555555-5555-5555-5555-555555555555",
		contentHash(content), time.Date(2026, 11, 27, 15, 0, 0, 0, time.UTC))
	if _, _, err := fx.objects.PutObject(context.Background(), meta.ObjectKey,
		bytes.NewReader(content), 1<<20); err != nil {
		t.Fatalf("准备对象失败: %v", err)
	}
	fx.meta.byID[meta.ID] = meta

	rec := httptest.NewRecorder()
	fx.remove(rec, newDeleteRequest(meta.ID))

	if rec.Code != http.StatusNoContent {
		t.Fatalf("删除应返回 204，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("删除响应必须禁止缓存，实际 %q", got)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("204 响应不得带响应体，实际 %q", rec.Body.String())
	}
	if fx.meta.byID[meta.ID].Status != filemeta.StatusDeleted {
		t.Fatalf("元数据应转为 deleted，实际 %q", fx.meta.byID[meta.ID].Status)
	}
	if _, err := fx.objects.HeadObject(context.Background(), meta.ObjectKey); err == nil {
		t.Fatal("磁盘对象应被清理")
	}

	deletes := 0
	for _, event := range recorder.events {
		if event.Action == audit.ActionFileDelete && event.Result == audit.ResultSuccess &&
			event.Reason == "deleted_file:"+meta.ID {
			deletes++
		}
	}
	if deletes != 1 {
		t.Fatalf("删除成功应写 1 条 file.delete 审计，实际 %d", deletes)
	}

	// 重复删除按不存在处理。
	second := httptest.NewRecorder()
	fx.remove(second, newDeleteRequest(meta.ID))
	assertLoginError(t, second, http.StatusNotFound, "file_not_found")
}

func TestDeleteRejectsCrossTenantAndMissing(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)
	content := []byte("abc")
	meta := listedMeta("55555555-5555-5555-5555-555555555555",
		contentHash(content), time.Date(2026, 11, 27, 15, 0, 0, 0, time.UTC))
	if _, _, err := fx.objects.PutObject(context.Background(), meta.ObjectKey,
		bytes.NewReader(content), 1<<20); err != nil {
		t.Fatalf("准备对象失败: %v", err)
	}
	fx.meta.byID[meta.ID] = meta

	cases := []struct {
		name   string
		claims *auth.Claims
		id     string
	}{
		{name: "跨租户", claims: &auth.Claims{TenantID: "99999999-9999-9999-9999-999999999999", UserID: testAdminID}, id: meta.ID},
		{name: "文件不存在", claims: &auth.Claims{TenantID: testTenantID, UserID: testAdminID}, id: "77777777-7777-7777-7777-777777777777"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wrap := auth.RequireAuth(stubVerifier{claims: tc.claims})(fx.rawMeta.Delete)
			rec := httptest.NewRecorder()
			wrap(rec, newDeleteRequest(tc.id))
			assertLoginError(t, rec, http.StatusNotFound, "file_not_found")
		})
	}

	if fx.meta.byID[meta.ID].Status != filemeta.StatusActive {
		t.Fatal("越权与不存在的删除请求不得改变元数据状态")
	}
	if _, err := fx.objects.HeadObject(context.Background(), meta.ObjectKey); err != nil {
		t.Fatalf("越权与不存在的删除请求不得清理对象: %v", err)
	}

	// 已删除文件再次删除按不存在处理。
	copyMeta := *meta
	copyMeta.Status = filemeta.StatusDeleted
	fx.meta.byID[meta.ID] = &copyMeta
	rec := httptest.NewRecorder()
	fx.remove(rec, newDeleteRequest(meta.ID))
	assertLoginError(t, rec, http.StatusNotFound, "file_not_found")

	// 非法 UUID 一律按不存在处理。
	bad := httptest.NewRecorder()
	fx.remove(bad, newDeleteRequest("../../etc/passwd"))
	assertLoginError(t, bad, http.StatusNotFound, "file_not_found")
}

func TestDeleteStoreFailureReturns500(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)
	content := []byte("abc")
	meta := listedMeta("55555555-5555-5555-5555-555555555555",
		contentHash(content), time.Date(2026, 11, 27, 15, 0, 0, 0, time.UTC))
	if _, _, err := fx.objects.PutObject(context.Background(), meta.ObjectKey,
		bytes.NewReader(content), 1<<20); err != nil {
		t.Fatalf("准备对象失败: %v", err)
	}
	fx.meta.byID[meta.ID] = meta
	fx.meta.deleteErr = errors.New("connection reset")

	rec := httptest.NewRecorder()
	fx.remove(rec, newDeleteRequest(meta.ID))

	assertLoginError(t, rec, http.StatusInternalServerError, "internal_error")
	if fx.meta.byID[meta.ID].Status != filemeta.StatusActive {
		t.Fatal("删除失败不得改变元数据状态")
	}
	if _, err := fx.objects.HeadObject(context.Background(), meta.ObjectKey); err != nil {
		t.Fatalf("删除失败不得清理对象: %v", err)
	}
}

func newRestoreRequest(id string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/files/"+id+"/restore", nil)
	req = pathvar.WithVars(req, map[string]string{"id": id})
	req.Header.Set("Authorization", "Bearer test-token")
	return req
}

func TestRestoreFileSuccess(t *testing.T) {
	recorder := &stubRecorder{}
	fx := newFileFixture(t, recorder, 1<<20)
	content := []byte("待恢复内容")
	meta := listedMeta("55555555-5555-5555-5555-555555555555",
		contentHash(content), time.Date(2026, 11, 27, 15, 0, 0, 0, time.UTC))
	meta.Status = filemeta.StatusDeleted
	if _, _, err := fx.objects.PutObject(context.Background(), meta.ObjectKey,
		bytes.NewReader(content), 1<<20); err != nil {
		t.Fatalf("准备对象失败: %v", err)
	}
	fx.meta.byID[meta.ID] = meta

	rec := httptest.NewRecorder()
	fx.restore(rec, newRestoreRequest(meta.ID))

	if rec.Code != http.StatusNoContent {
		t.Fatalf("恢复应返回 204，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("恢复响应必须禁止缓存，实际 %q", got)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("204 响应不得带响应体，实际 %q", rec.Body.String())
	}
	if fx.meta.byID[meta.ID].Status != filemeta.StatusActive {
		t.Fatalf("元数据应恢复为 active，实际 %q", fx.meta.byID[meta.ID].Status)
	}
	if _, err := fx.objects.HeadObject(context.Background(), meta.ObjectKey); err != nil {
		t.Fatalf("恢复不得删除磁盘对象: %v", err)
	}

	restores := 0
	for _, event := range recorder.events {
		if event.Action == audit.ActionFileRestore && event.Result == audit.ResultSuccess &&
			event.Reason == "restored_file:"+meta.ID {
			restores++
		}
	}
	if restores != 1 {
		t.Fatalf("恢复成功应写 1 条 file.restore 审计，实际 %d", restores)
	}

	// 已 active 再恢复视为幂等成功，且不重复写审计。
	second := httptest.NewRecorder()
	fx.restore(second, newRestoreRequest(meta.ID))
	if second.Code != http.StatusNoContent {
		t.Fatalf("重复恢复应返回 204，实际 %d: %s", second.Code, second.Body.String())
	}
	if len(recorder.events) != restores {
		t.Fatalf("幂等恢复不应重复写审计，实际 %d 条", len(recorder.events))
	}
}

func TestRestoreRejectsMissingObject(t *testing.T) {
	recorder := &stubRecorder{}
	fx := newFileFixture(t, recorder, 1<<20)
	meta := listedMeta("55555555-5555-5555-5555-555555555555",
		contentHash([]byte("abc")), time.Date(2026, 11, 27, 15, 0, 0, 0, time.UTC))
	meta.Status = filemeta.StatusDeleted
	// 不落盘对象，模拟保留期清理已删除磁盘内容。
	fx.meta.byID[meta.ID] = meta

	rec := httptest.NewRecorder()
	fx.restore(rec, newRestoreRequest(meta.ID))

	assertLoginError(t, rec, http.StatusConflict, "file_object_missing")
	if fx.meta.byID[meta.ID].Status != filemeta.StatusDeleted {
		t.Fatal("对象缺失时不得改变元数据状态")
	}
	if len(recorder.events) != 0 {
		t.Fatalf("恢复失败不得写审计，实际 %d 条", len(recorder.events))
	}
}

func TestRestoreRejectsCrossTenantAndMissing(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)
	content := []byte("abc")
	meta := listedMeta("55555555-5555-5555-5555-555555555555",
		contentHash(content), time.Date(2026, 11, 27, 15, 0, 0, 0, time.UTC))
	meta.Status = filemeta.StatusDeleted
	if _, _, err := fx.objects.PutObject(context.Background(), meta.ObjectKey,
		bytes.NewReader(content), 1<<20); err != nil {
		t.Fatalf("准备对象失败: %v", err)
	}
	fx.meta.byID[meta.ID] = meta

	cases := []struct {
		name   string
		claims *auth.Claims
		id     string
	}{
		{name: "跨租户", claims: &auth.Claims{TenantID: "99999999-9999-9999-9999-999999999999", UserID: testAdminID}, id: meta.ID},
		{name: "文件不存在", claims: &auth.Claims{TenantID: testTenantID, UserID: testAdminID}, id: "77777777-7777-7777-7777-777777777777"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wrap := auth.RequireAuth(stubVerifier{claims: tc.claims})(fx.rawMeta.Restore)
			rec := httptest.NewRecorder()
			wrap(rec, newRestoreRequest(tc.id))
			assertLoginError(t, rec, http.StatusNotFound, "file_not_found")
		})
	}

	if fx.meta.byID[meta.ID].Status != filemeta.StatusDeleted {
		t.Fatal("越权与不存在的恢复请求不得改变元数据状态")
	}

	// 非法 UUID 一律按不存在处理。
	bad := httptest.NewRecorder()
	fx.restore(bad, newRestoreRequest("../../etc/passwd"))
	assertLoginError(t, bad, http.StatusNotFound, "file_not_found")
}

func TestRestoreStoreFailureReturns500(t *testing.T) {
	fx := newFileFixture(t, &stubRecorder{}, 1<<20)
	content := []byte("abc")
	meta := listedMeta("55555555-5555-5555-5555-555555555555",
		contentHash(content), time.Date(2026, 11, 27, 15, 0, 0, 0, time.UTC))
	meta.Status = filemeta.StatusDeleted
	if _, _, err := fx.objects.PutObject(context.Background(), meta.ObjectKey,
		bytes.NewReader(content), 1<<20); err != nil {
		t.Fatalf("准备对象失败: %v", err)
	}
	fx.meta.byID[meta.ID] = meta
	fx.meta.restoreErr = errors.New("connection reset")

	rec := httptest.NewRecorder()
	fx.restore(rec, newRestoreRequest(meta.ID))

	assertLoginError(t, rec, http.StatusInternalServerError, "internal_error")
	if fx.meta.byID[meta.ID].Status != filemeta.StatusDeleted {
		t.Fatal("恢复失败不得改变元数据状态")
	}
}

func TestContentDispositionEncodesUnsafeBytes(t *testing.T) {
	if got := contentDispositionFileName("plain-name_1.0.txt"); got != "plain-name_1.0.txt" {
		t.Fatalf("安全字符不应被编码: %q", got)
	}
	if got := contentDispositionFileName("a\r\nb c"); got != "a%0D%0Ab%20c" {
		t.Fatalf("CR/LF 与空格必须被编码: %q", got)
	}
}

func TestFileHandlerRequiresDependencies(t *testing.T) {
	objects, err := storage.NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("构造本地存储失败: %v", err)
	}
	meta := newStubMetaStore()
	if _, err := NewFileHandler(nil, meta, newStubIdemStore(), nil, 1024); err == nil {
		t.Fatal("缺少对象存储应构造失败")
	}
	if _, err := NewFileHandler(objects, nil, newStubIdemStore(), nil, 1024); err == nil {
		t.Fatal("缺少元数据存储应构造失败")
	}
	if _, err := NewFileHandler(objects, meta, nil, nil, 1024); err == nil {
		t.Fatal("缺少幂等存储应构造失败")
	}
	if _, err := NewFileHandler(objects, meta, newStubIdemStore(), nil, 0); err == nil {
		t.Fatal("上传上限为 0 应构造失败")
	}
}
