package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/filemeta"
	"aggrelay/internal/httpx"
	"aggrelay/internal/idempotency"
	"aggrelay/internal/metrics"
	"aggrelay/internal/pagination"
	"aggrelay/internal/storage"
)

const (
	// headerFileName 是携带展示文件名的请求头。
	headerFileName = "X-File-Name"
	// maxFileNameBytes 是展示文件名的字节上限。
	maxFileNameBytes = 255
	// maxContentTypeBytes 是 Content-Type 头的字节上限。
	maxContentTypeBytes = 128
	// defaultContentType 是请求未携带 Content-Type 时的默认值。
	defaultContentType = "application/octet-stream"
	// finishTimeout 是写回或释放幂等记录的独立超时，不受客户端断连影响。
	finishTimeout = 3 * time.Second
	// defaultListLimit 是文件列表未指定 limit 时的默认单页条数。
	defaultListLimit = 50
)

// fileObjects 抽象上传/下载所需的对象存储能力。
// 接口保持最小面，正式接口 storage.Storage 之外仅补充临时对象改名。
type fileObjects interface {
	PutObject(ctx context.Context, key string, r io.Reader, maxBytes int64) (int64, string, error)
	MoveObject(ctx context.Context, srcKey, dstKey string) error
	GetObject(ctx context.Context, key string) (io.ReadSeekCloser, int64, error)
	HeadObject(ctx context.Context, key string) (int64, error)
	DeleteObject(ctx context.Context, key string) error
	// RemoveChunks 删除单个分片上传会话的分片目录，由分片上传处理器与过期清理复用。
	RemoveChunks(ctx context.Context, tenantID, uploadID string) error
}

// fileMetaStore 抽象文件元数据存取。
type fileMetaStore interface {
	Insert(ctx context.Context, m *filemeta.FileMeta) error
	GetByTenantAndID(ctx context.Context, tenantID, id string) (*filemeta.FileMeta, error)
	GetByTenantUploaderAndHash(ctx context.Context, tenantID, uploaderUserID, sha256 string) (*filemeta.FileMeta, error)
	ListByTenant(ctx context.Context, tenantID string, opts filemeta.ListOptions) ([]*filemeta.FileMeta, error)
	MarkDeleted(ctx context.Context, tenantID, id string) error
	Restore(ctx context.Context, tenantID, id string, objectCheck ...func(objectKey string) error) error
}

// FileHandler 提供流式文件上传与下载。
// 上传不复用 idempotency.Middleware：它会缓冲整个请求体且上限 1MiB，
// 与流式语义冲突，因此幂等在 handler 内基于同一 Store 集成。
type FileHandler struct {
	objects        fileObjects
	meta           fileMetaStore
	idempotency    idempotency.Store
	audit          audit.Recorder
	maxUploadBytes int64
	retention      time.Duration
	lease          time.Duration
	now            func() time.Time
}

// NewFileHandler 构造文件处理器。recorder 为空时不写审计。
func NewFileHandler(objects fileObjects, meta fileMetaStore, idem idempotency.Store,
	recorder audit.Recorder, maxUploadBytes int64) (*FileHandler, error) {
	if objects == nil || meta == nil || idem == nil {
		return nil, errors.New("文件处理器依赖不能为空")
	}
	if maxUploadBytes < 1 {
		return nil, errors.New("上传大小上限必须为正数")
	}
	return &FileHandler{
		objects:        objects,
		meta:           meta,
		idempotency:    idem,
		audit:          recorder,
		maxUploadBytes: maxUploadBytes,
		retention:      idempotency.DefaultRetention,
		lease:          idempotency.DefaultLease,
		now:            time.Now,
	}, nil
}

type fileUploadResponse struct {
	ID          string     `json:"id"`
	FileName    string     `json:"file_name"`
	SizeBytes   int64      `json:"size_bytes"`
	SHA256      string     `json:"sha256"`
	ContentType string     `json:"content_type"`
	Status      string     `json:"status,omitempty"`
	CreatedAt   *time.Time `json:"created_at,omitempty"`
}

// fileListResponse 是分页列表响应，回显实际生效的单页条数并提供下一页游标。
type fileListResponse struct {
	Items      []fileUploadResponse `json:"items"`
	Limit      int                  `json:"limit"`
	NextCursor string               `json:"next_cursor"`
}

// normalizeFileName 校验展示文件名：非空、合法 UTF-8、不超过 255 字节、
// 不含 CR/LF 与控制字符。文件名只作展示，绝不参与对象键拼接。
func normalizeFileName(raw string) (string, bool) {
	name := strings.TrimSpace(raw)
	if name == "" || len(name) > maxFileNameBytes || !utf8.ValidString(name) {
		return "", false
	}
	for _, c := range name {
		if c < 0x20 || c == 0x7f {
			return "", false
		}
	}
	return name, true
}

// buildObjectKey 由服务端生成正式对象键：tenant_id/年月/uuid，均为受控组件。
func buildObjectKey(now time.Time, tenantID string) string {
	return tenantID + "/" + now.UTC().Format("200601") + "/" + uuid.NewString()
}

// Upload 处理 POST /api/v1/files：原始请求体即文件内容（非 multipart）。
// 流式写入临时对象并同步计算 SHA-256，随后占位幂等键、改名正式对象、
// 写入元数据并写回响应快照。
func (h *FileHandler) Upload(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}

	fileName, ok := normalizeFileName(r.Header.Get(headerFileName))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_file_name",
			"X-File-Name 必须为 1..255 字节的合法 UTF-8 展示名，且不含换行或控制字符")
		return
	}
	contentType := strings.TrimSpace(r.Header.Get("Content-Type"))
	if contentType == "" {
		contentType = defaultContentType
	}
	if len(contentType) > maxContentTypeBytes {
		writeError(w, http.StatusBadRequest, "invalid_request", "Content-Type 过长")
		return
	}

	key := strings.TrimSpace(r.Header.Get(idempotency.HeaderKey))
	if !idempotency.ValidKey(key) {
		writeError(w, http.StatusBadRequest, "invalid_idempotency_key",
			"Idempotency-Key 必须为 8..128 个可见 ASCII 字符")
		return
	}

	// 流式大小限制：边写临时文件边算 SHA-256，不整体载入内存。
	r.Body = http.MaxBytesReader(w, r.Body, h.maxUploadBytes)
	stagingKey := claims.TenantID + "/staging/" + uuid.NewString()
	size, sha256Hex, err := h.objects.PutObject(r.Context(), stagingKey, r.Body, h.maxUploadBytes)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) || errors.Is(err, storage.ErrTooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "file_size_too_large", "上传文件超过大小上限")
			return
		}
		logx.WithContext(r.Context()).Errorf("写入临时对象失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}

	scope := r.Method + " " + r.URL.Path
	rec := idempotency.Record{
		ID:          uuid.NewString(),
		TenantID:    claims.TenantID,
		Scope:       scope,
		Key:         key,
		RequestHash: sha256Hex,
		Status:      idempotency.StatusInProgress,
		ExpiresAt:   h.now().Add(h.lease),
	}
	existing, created, err := h.idempotency.Claim(r.Context(), rec)
	if err != nil {
		h.cleanupObject(r.Context(), stagingKey)
		logx.WithContext(r.Context()).Errorf("占位上传幂等键失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if !created {
		// 临时对象只为本请求服务，任何幂等分支都不再需要它。
		h.cleanupObject(r.Context(), stagingKey)
		if existing.RequestHash != rec.RequestHash {
			logx.WithContext(r.Context()).Infof("幂等键参数不一致: tenant=%s scope=%s", claims.TenantID, scope)
			metrics.IdempotencyConflict()
			h.recordIdempotencyConflict(r, claims, scope, key)
			writeError(w, http.StatusConflict, "idempotency_key_reused", "幂等键已用于不同请求")
			return
		}
		if existing.Status != idempotency.StatusCompleted {
			w.Header().Set("Retry-After", "1")
			writeError(w, http.StatusConflict, "idempotency_in_progress", "相同幂等键的请求正在处理")
			return
		}
		metrics.IdempotencyReplay()
		replayUploadResponse(w, existing)
		return
	}

	objectKey := buildObjectKey(h.now(), claims.TenantID)
	if err := h.objects.MoveObject(r.Context(), stagingKey, objectKey); err != nil {
		h.releaseClaim(r.Context(), rec.ID)
		h.cleanupObject(r.Context(), stagingKey)
		logx.WithContext(r.Context()).Errorf("落盘正式对象失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}

	meta := &filemeta.FileMeta{
		ID:             uuid.NewString(),
		TenantID:       claims.TenantID,
		UploaderUserID: claims.UserID,
		FileName:       fileName,
		ObjectKey:      objectKey,
		SHA256:         sha256Hex,
		SizeBytes:      size,
		ContentType:    contentType,
		Status:         filemeta.StatusActive,
	}
	if err := h.meta.Insert(r.Context(), meta); err != nil {
		// 元数据失败时对象不存在于任何租户视图，直接清理并释放占位允许重试。
		h.releaseClaim(r.Context(), rec.ID)
		h.cleanupObject(r.Context(), objectKey)
		logx.WithContext(r.Context()).Errorf("写入文件元数据失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}

	body, err := json.Marshal(fileUploadResponse{
		ID:          meta.ID,
		FileName:    meta.FileName,
		SizeBytes:   meta.SizeBytes,
		SHA256:      meta.SHA256,
		ContentType: meta.ContentType,
	})
	if err != nil {
		logx.WithContext(r.Context()).Errorf("序列化上传响应失败: %v", err)
		body = []byte("{}")
	}
	h.completeClaim(r, rec.ID, body)

	h.recordFileAudit(r, claims.TenantID, claims.UserID,
		audit.ActionFileUpload, audit.ResultSuccess, "uploaded_file:"+meta.ID)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write(body)
}

// downloadRecorder 记录 http.ServeContent 实际输出的状态码与是否写失败，
// 用于仅在成功输出内容时写下载审计。
type downloadRecorder struct {
	http.ResponseWriter
	status int
	failed bool
}

// WriteHeader 实现 http.ResponseWriter，只记录首次状态码，避免多次写入覆盖真实结果。
func (d *downloadRecorder) WriteHeader(code int) {
	if d.status == 0 {
		d.status = code
	}
	d.ResponseWriter.WriteHeader(code)
}

// Write 实现 http.ResponseWriter，记录底层写出失败以便下载审计跳过错误响应。
func (d *downloadRecorder) Write(p []byte) (int, error) {
	if d.status == 0 {
		d.status = http.StatusOK
	}
	n, err := d.ResponseWriter.Write(p)
	if err != nil {
		d.failed = true
	}
	return n, err
}

// Download 处理 GET /api/v1/files/{id}：按令牌声明租户查询元数据后流式输出。
// 下载为只读操作，不做幂等；跨租户与不存在的文件统一返回 404，避免存在性探测。
// 使用 http.ServeContent 支持 Range 断点续传：携带合法 Range 时返回 206 与 Content-Range，
// 范围非法返回 416，未携带 Range 时返回 200 全量内容，统一声明 Accept-Ranges。
func (h *FileHandler) Download(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	fileID := pathvar.Vars(r)["id"]
	if _, err := uuid.Parse(fileID); err != nil {
		writeError(w, http.StatusNotFound, "file_not_found", "文件不存在")
		return
	}

	meta, err := h.meta.GetByTenantAndID(r.Context(), claims.TenantID, fileID)
	if err != nil {
		if errors.Is(err, filemeta.ErrNotFound) {
			writeError(w, http.StatusNotFound, "file_not_found", "文件不存在")
			return
		}
		logx.WithContext(r.Context()).Errorf("查询文件元数据失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if meta.Status != filemeta.StatusActive {
		writeError(w, http.StatusNotFound, "file_not_found", "文件不存在")
		return
	}

	reader, _, err := h.objects.GetObject(r.Context(), meta.ObjectKey)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("打开对象失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	defer reader.Close()

	header := w.Header()
	header.Set("Content-Type", meta.ContentType)
	header.Set("Content-Disposition", "attachment; filename*=UTF-8''"+contentDispositionFileName(meta.FileName))
	header.Set("Cache-Control", "no-store")

	recorder := &downloadRecorder{ResponseWriter: w}
	// 文件大小由 Seek 自动推导；零值修改时间表示不输出 Last-Modified / 不处理条件请求。
	http.ServeContent(recorder, r, "", time.Time{}, reader)
	// 仅 200/206 且未写出错误时视为成功；416 等错误分支不写审计。
	if !recorder.failed && (recorder.status == 0 ||
		recorder.status == http.StatusOK || recorder.status == http.StatusPartialContent) {
		h.recordFileAudit(r, claims.TenantID, claims.UserID,
			audit.ActionFileDownload, audit.ResultSuccess, "downloaded_file:"+meta.ID)
	}
}

// Delete 处理 DELETE /api/v1/files/{id}：逻辑删除元数据并尽力清理磁盘对象。
// 先查元数据取得对象键，再以租户条件逻辑删除；影响行数为 0（不存在、跨租户或已删除）
// 统一返回 404，避免存在性探测。对象清理失败只记运行日志，避免把内部存储状态暴露给客户端。
// 该接口为写操作，路由层叠加幂等中间件。
func (h *FileHandler) Delete(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	fileID := pathvar.Vars(r)["id"]
	if _, err := uuid.Parse(fileID); err != nil {
		writeError(w, http.StatusNotFound, "file_not_found", "文件不存在")
		return
	}

	meta, err := h.meta.GetByTenantAndID(r.Context(), claims.TenantID, fileID)
	if err != nil {
		if errors.Is(err, filemeta.ErrNotFound) {
			writeError(w, http.StatusNotFound, "file_not_found", "文件不存在")
			return
		}
		logx.WithContext(r.Context()).Errorf("查询文件元数据失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if meta.Status != filemeta.StatusActive {
		writeError(w, http.StatusNotFound, "file_not_found", "文件不存在")
		return
	}

	if err := h.meta.MarkDeleted(r.Context(), claims.TenantID, meta.ID); err != nil {
		if errors.Is(err, filemeta.ErrNotFound) {
			writeError(w, http.StatusNotFound, "file_not_found", "文件不存在")
			return
		}
		logx.WithContext(r.Context()).Errorf("逻辑删除文件失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}

	// 元数据已不可见；对象清理使用独立超时，失败不改变响应，残留对象由后续对账处理。
	cleanupCtx, cancel := httpx.DetachedContext(r, finishTimeout)
	defer cancel()
	h.cleanupObject(cleanupCtx, meta.ObjectKey)

	h.recordFileAudit(r, claims.TenantID, claims.UserID,
		audit.ActionFileDelete, audit.ResultSuccess, "deleted_file:"+meta.ID)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// Restore 处理 POST /api/v1/files/{id}/restore：撤销逻辑删除。
// 仅 deleted 状态可恢复：已 active 视为幂等成功直接返回 204；保留期清理可能已删除磁盘对象，
// 恢复前用 HeadObject 确认对象仍在，缺失返回 409 file_object_missing，避免出现可见但无法下载的文件。
// 不存在、跨租户、非法标识与非 deleted 状态统一返回 404，避免存在性探测。成功写 file.restore 审计。
// 该接口为写操作，路由层叠加幂等中间件。
func (h *FileHandler) Restore(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	fileID := pathvar.Vars(r)["id"]
	if _, err := uuid.Parse(fileID); err != nil {
		writeError(w, http.StatusNotFound, "file_not_found", "文件不存在")
		return
	}

	meta, err := h.meta.GetByTenantAndID(r.Context(), claims.TenantID, fileID)
	if err != nil {
		if errors.Is(err, filemeta.ErrNotFound) {
			writeError(w, http.StatusNotFound, "file_not_found", "文件不存在")
			return
		}
		logx.WithContext(r.Context()).Errorf("查询文件元数据失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	// 已 active：视为幂等成功，不重复写审计。
	if meta.Status == filemeta.StatusActive {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if meta.Status != filemeta.StatusDeleted {
		writeError(w, http.StatusNotFound, "file_not_found", "文件不存在")
		return
	}

	// 在文件级锁内校验对象并恢复，与物理清理互斥。
	err = h.meta.Restore(r.Context(), claims.TenantID, meta.ID, func(objectKey string) error {
		if _, err := h.objects.HeadObject(r.Context(), objectKey); err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				return filemeta.ErrObjectMissing
			}
			return err
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, filemeta.ErrObjectMissing) {
			writeError(w, http.StatusConflict, "file_object_missing", "文件内容已被清理，无法恢复")
			return
		}
		if errors.Is(err, filemeta.ErrNotFound) {
			writeError(w, http.StatusNotFound, "file_not_found", "文件不存在")
			return
		}
		logx.WithContext(r.Context()).Errorf("恢复文件失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}

	h.recordFileAudit(r, claims.TenantID, claims.UserID,
		audit.ActionFileRestore, audit.ResultSuccess, "restored_file:"+meta.ID)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// List 处理 GET /api/v1/files：按令牌声明租户列出文件元数据。
// 支持 limit、file_name 过滤、status 过滤（active 默认 / deleted 回收站）与键集游标 cursor；
// 列表只读，不写审计。
func (h *FileHandler) List(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	// 游标必须绑定生成它的租户与过滤条件，换条件沿用旧游标会返回错位数据。
	fp := listCursorFingerprint("files", claims.TenantID, claims.UserID, listQueryFilters(r)...)
	if err := assertListCursorBinding(r, fp); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "分页游标与当前查询条件不匹配")
		return
	}
	limit, fileName, status, after, afterID, err := parseListQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"limit 必须为 1..100 的整数，cursor 必须为合法分页游标，file_name 必须为合法 UTF-8，status 仅支持 active 或 deleted")
		return
	}

	metas, err := h.meta.ListByTenant(r.Context(), claims.TenantID, filemeta.ListOptions{
		Limit:    limit,
		FileName: fileName,
		Status:   status,
		After:    after,
		AfterID:  afterID,
	})
	if err != nil {
		logx.WithContext(r.Context()).Errorf("查询文件列表失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	hasMore := len(metas) > limit
	if hasMore {
		metas = metas[:limit]
	}
	items := make([]fileUploadResponse, 0, len(metas))
	for _, m := range metas {
		createdAt := m.CreatedAt
		items = append(items, fileUploadResponse{
			ID:          m.ID,
			FileName:    m.FileName,
			SizeBytes:   m.SizeBytes,
			SHA256:      m.SHA256,
			ContentType: m.ContentType,
			Status:      m.Status,
			CreatedAt:   &createdAt,
		})
	}
	nextCursor := ""
	if hasMore && len(metas) > 0 {
		last := metas[len(metas)-1]
		nextCursor = encodeListCursor(last.CreatedAt, last.ID, fp)
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, fileListResponse{Items: items, Limit: limit, NextCursor: nextCursor})
}

// parseListQuery 解析 limit、file_name、status 与 cursor：缺省 limit=50，
// limit 限定 1..filemeta.MaxListLimit；file_name 去空白后按 1..255 字节合法 UTF-8 校验；
// status 仅支持 active（默认）与 deleted；
// cursor 为空表示首页，由 encodeListCursor 生成的键集游标解码得到时间与文件标识。
func parseListQuery(r *http.Request) (int, string, string, time.Time, string, error) {
	query := r.URL.Query()
	limit := defaultListLimit
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > filemeta.MaxListLimit {
			return 0, "", "", time.Time{}, "", fmt.Errorf("非法 limit: %q", raw)
		}
		limit = value
	}
	fileName := strings.TrimSpace(query.Get("file_name"))
	if fileName != "" {
		if len(fileName) > maxFileNameBytes || !utf8.ValidString(fileName) {
			return 0, "", "", time.Time{}, "", fmt.Errorf("非法 file_name 过滤")
		}
		for _, c := range fileName {
			if c < 0x20 || c == 0x7f {
				return 0, "", "", time.Time{}, "", fmt.Errorf("file_name 过滤包含控制字符")
			}
		}
	}
	status := strings.TrimSpace(query.Get("status"))
	if status != "" && status != filemeta.ListStatusActive && status != filemeta.ListStatusDeleted {
		return 0, "", "", time.Time{}, "", fmt.Errorf("非法 status 过滤")
	}
	after, afterID, err := decodeListCursor(strings.TrimSpace(query.Get("cursor")))
	if err != nil {
		return 0, "", "", time.Time{}, "", err
	}
	return limit, fileName, status, after, afterID, nil
}

// encodeListCursor 把排序位置编码为不透明 v2 游标，时间归一到 PG 微秒精度。
// fingerprint 为空时生成未绑定游标（仅供历史兼容与测试）；生产列表必须传入
// listCursorFingerprint 的结果，防止「换了筛选条件却沿用旧游标」。
func encodeListCursor(createdAt time.Time, id string, fingerprint ...string) string {
	fp := ""
	if len(fingerprint) > 0 {
		fp = fingerprint[0]
	}
	return pagination.Encode(createdAt, id, fp)
}

// decodeListCursor 严格解析游标：空值表示首页；传入 fingerprint 时校验查询条件绑定。
func decodeListCursor(raw string, fingerprint ...string) (time.Time, string, error) {
	fp := ""
	if len(fingerprint) > 0 {
		fp = fingerprint[0]
	}
	created, id, _, err := pagination.Decode(raw, fp)
	return created, id, err
}

// listQueryFilters 收集所有列表 API 支持的过滤参数，供游标指纹统一绑定。
// 参数顺序固定；某接口不支持的参数恒为空字符串，不影响指纹稳定性。
func listQueryFilters(r *http.Request) []string {
	q := r.URL.Query()
	return []string{
		strings.TrimSpace(q.Get("status")),
		strings.TrimSpace(q.Get("q")),
		strings.TrimSpace(q.Get("title")),
		strings.TrimSpace(q.Get("file_name")),
	}
}

// listCursorFingerprint 生成游标绑定的查询条件指纹。
// 显式接收租户与用户标识，避免依赖中间件隐式注入的 context（便于测试与派生平台复用）。
// **不绑定 limit**——键集游标是绝对位置，翻页途中改变单页条数不会造成漏数。
func listCursorFingerprint(scope, tenantID, userID string, filters ...string) string {
	parts := []string{scope, tenantID, userID}
	parts = append(parts, filters...)
	return pagination.Fingerprint(parts...)
}

// assertListCursorBinding 在列表入口校验游标与当前查询条件一致。
// v1 历史游标不携带指纹，保持兼容；v2 指纹不符直接拒绝，避免跨条件翻页漏数。
func assertListCursorBinding(r *http.Request, fingerprint string) error {
	raw := strings.TrimSpace(r.URL.Query().Get("cursor"))
	if raw == "" {
		return nil
	}
	_, _, _, err := pagination.Decode(raw, fingerprint)
	return err
}

// LookupByHash 处理 GET /api/v1/files/by-hash/{sha256}：秒传查询。
// 仅在令牌声明的租户与上传者范围内按内容摘要查询既有文件，只返回元数据、不读取对象内容，
// 因此不要求幂等键，也不写审计；跨用户与不存在统一返回 404，避免存在性探测。
func (h *FileHandler) LookupByHash(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	digest, err := filemeta.NormalizeSHA256(pathvar.Vars(r)["sha256"])
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_file_hash", "sha256 必须为 64 位十六进制")
		return
	}

	meta, err := h.meta.GetByTenantUploaderAndHash(r.Context(), claims.TenantID, claims.UserID, digest)
	if err != nil {
		if errors.Is(err, filemeta.ErrNotFound) {
			writeError(w, http.StatusNotFound, "file_hash_not_found", "同内容文件不存在")
			return
		}
		logx.WithContext(r.Context()).Errorf("按摘要查询文件元数据失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if meta.Status != filemeta.StatusActive {
		writeError(w, http.StatusNotFound, "file_hash_not_found", "同内容文件不存在")
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, fileUploadResponse{
		ID:          meta.ID,
		FileName:    meta.FileName,
		SizeBytes:   meta.SizeBytes,
		SHA256:      meta.SHA256,
		ContentType: meta.ContentType,
	})
}

// contentDispositionFileName 按 RFC 5987 percent-encode 文件名，
// CR/LF 等任何非安全字符都会被编码，避免响应头注入。
func contentDispositionFileName(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9'),
			c == '.', c == '-', c == '_':
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// replayUploadResponse 重放首次上传的响应快照，与幂等中间件语义一致。
func replayUploadResponse(w http.ResponseWriter, rec *idempotency.Record) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set(idempotency.ReplayHeader, "true")
	if rec.ResponseContentType != "" {
		w.Header().Set("Content-Type", rec.ResponseContentType)
	}
	status := rec.ResponseStatus
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	if len(rec.ResponseBody) > 0 {
		_, _ = w.Write(rec.ResponseBody)
	}
}

// cleanupObject 删除临时或残留对象；失败只记运行日志，不改变主流程响应。
func (h *FileHandler) cleanupObject(ctx context.Context, key string) {
	if err := h.objects.DeleteObject(ctx, key); err != nil && !errors.Is(err, storage.ErrNotFound) {
		logx.WithContext(ctx).Errorf("清理对象 %s 失败: %v", key, err)
	}
}

// completeClaim 用独立超时写回响应快照；写回失败保留占位直到租约过期。
func (h *FileHandler) completeClaim(r *http.Request, id string, body []byte) {
	ctx, cancel := httpx.DetachedContext(r, finishTimeout)
	defer cancel()
	if err := h.idempotency.Complete(ctx, id, http.StatusCreated,
		"application/json; charset=utf-8", body, h.now().Add(h.retention)); err != nil {
		logx.WithContext(r.Context()).Errorf("写回上传幂等结果失败: %v", err)
	}
}

// releaseClaim 用独立超时释放处理中占位，允许客户端用同一键重试。
func (h *FileHandler) releaseClaim(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(ctx, finishTimeout)
	defer cancel()
	if err := h.idempotency.Release(ctx, id); err != nil {
		logx.WithContext(ctx).Errorf("释放上传幂等记录失败: %v", err)
	}
}

// recordIdempotencyConflict 复用现有 idempotency.conflict 审计动作记录键复用。
func (h *FileHandler) recordIdempotencyConflict(r *http.Request, claims *auth.Claims, scope, key string) {
	if h.audit == nil {
		return
	}
	ctx, cancel := httpx.DetachedContext(r, 2*time.Second)
	defer cancel()
	event := audit.Event{
		TenantID:  claims.TenantID,
		UserID:    claims.UserID,
		Action:    audit.ActionIdempotencyConflict,
		Resource:  audit.ResourceIdempotency,
		Result:    audit.ResultFailure,
		Reason:    "scope:" + scope + " key:" + key,
		ClientIP:  clientIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := h.audit.Record(ctx, event); err != nil {
		logx.WithContext(r.Context()).Errorf("写入幂等冲突审计失败: %v", err)
	}
}

// recordFileAudit 记录上传/下载审计；失败只记运行日志，不影响响应。
func (h *FileHandler) recordFileAudit(r *http.Request, tenantID, userID, action, result, reason string) {
	if h.audit == nil {
		return
	}
	ctx, cancel := httpx.DetachedContext(r, 2*time.Second)
	defer cancel()
	event := audit.Event{
		TenantID:  tenantID,
		UserID:    userID,
		Action:    action,
		Resource:  audit.ResourceFile,
		Result:    result,
		Reason:    reason,
		ClientIP:  clientIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := h.audit.Record(ctx, event); err != nil {
		logx.WithContext(r.Context()).Errorf("写入文件审计失败: %v", err)
	}
}
