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

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/filemeta"
	"aggrelay/internal/httpx"
	"aggrelay/internal/idempotency"
	"aggrelay/internal/metrics"
	"aggrelay/internal/storage"
	"aggrelay/internal/upload"
)

const (
	// headerChunkSHA256 是客户端声明的分片内容摘要请求头，可为空。
	headerChunkSHA256 = "X-Chunk-SHA256"
	// uploadRequestMaxBytes 是创建上传会话 JSON 请求体的上限。
	uploadRequestMaxBytes = 4096
	// maxUploadChunkCount 是单个会话的分片数上限。
	maxUploadChunkCount = 1024
	// maxChunkSizeBytes 是显式指定分片大小的上限。
	maxChunkSizeBytes = 64 << 20
	// minChunkSizeBytes 是显式指定分片大小的下限。
	minChunkSizeBytes = 1 << 20
)

// UploadHandler 提供文件分片上传与断点续传。
// 创建、完成、取消复用幂等中间件；分片上传请求体可达 64MiB，
// 与中间件 1MiB 缓冲冲突，因此在处理器内基于同一 idempotency.Store 集成，
// 请求摘要取分片内容 SHA-256（流式计算）。
type UploadHandler struct {
	sessions       upload.Store
	objects        fileObjects
	meta           fileMetaStore
	idempotency    idempotency.Store
	audit          audit.Recorder
	chunkSize      int64
	sessionTTL     time.Duration
	maxUploadBytes int64
	retention      time.Duration
	lease          time.Duration
	now            func() time.Time
}

// NewUploadHandler 构造分片上传处理器。recorder 为空时不写审计。
func NewUploadHandler(sessions upload.Store, objects fileObjects, meta fileMetaStore,
	idem idempotency.Store, recorder audit.Recorder, chunkSize, maxUploadBytes int64,
	sessionTTL time.Duration) (*UploadHandler, error) {
	if sessions == nil || objects == nil || meta == nil || idem == nil {
		return nil, errors.New("分片上传处理器依赖不能为空")
	}
	if chunkSize < 1 || maxUploadBytes < 1 || sessionTTL <= 0 {
		return nil, errors.New("分片大小、上传上限与会话有效期必须为正数")
	}
	return &UploadHandler{
		sessions:       sessions,
		objects:        objects,
		meta:           meta,
		idempotency:    idem,
		audit:          recorder,
		chunkSize:      chunkSize,
		sessionTTL:     sessionTTL,
		maxUploadBytes: maxUploadBytes,
		retention:      idempotency.DefaultRetention,
		lease:          idempotency.DefaultLease,
		now:            time.Now,
	}, nil
}

type uploadCreateRequest struct {
	FileName    string `json:"file_name"`
	SizeBytes   int64  `json:"size_bytes"`
	ChunkSize   int64  `json:"chunk_size"`
	SHA256      string `json:"sha256"`
	ContentType string `json:"content_type"`
}

type uploadCreateResponse struct {
	UploadID      string `json:"upload_id"`
	Status        string `json:"status"`
	ChunkSize     int64  `json:"chunk_size"`
	ChunkCount    int    `json:"chunk_count"`
	UploadedParts []int  `json:"uploaded_parts"`
	ExpiresAt     string `json:"expires_at"`
}

type uploadSessionResponse struct {
	UploadID      string `json:"upload_id"`
	Status        string `json:"status"`
	FileName      string `json:"file_name"`
	ContentType   string `json:"content_type"`
	SizeBytes     int64  `json:"size_bytes"`
	ChunkSize     int64  `json:"chunk_size"`
	ChunkCount    int    `json:"chunk_count"`
	SHA256        string `json:"sha256,omitempty"`
	UploadedParts []int  `json:"uploaded_parts"`
	ExpiresAt     string `json:"expires_at"`
}

// Create 处理 POST /api/v1/files/uploads：创建上传会话。
// 租户与上传者只取令牌声明；分片大小缺省取配置值，显式指定时校验范围且不得大于文件大小。
func (h *UploadHandler) Create(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, uploadRequestMaxBytes)
	var req uploadCreateRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_upload_request", "请求体必须为合法 JSON 且不超过 4KB")
		return
	}

	fileName, ok := normalizeFileName(req.FileName)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_file_name",
			"file_name 必须为 1..255 字节的合法 UTF-8 展示名，且不含换行或控制字符")
		return
	}
	contentType := strings.TrimSpace(req.ContentType)
	if contentType == "" {
		contentType = defaultContentType
	}
	if len(contentType) > maxContentTypeBytes {
		writeError(w, http.StatusBadRequest, "invalid_upload_request", "content_type 过长")
		return
	}
	if req.SizeBytes < 1 {
		writeError(w, http.StatusBadRequest, "invalid_upload_request", "size_bytes 必须为正数")
		return
	}
	if req.SizeBytes > h.maxUploadBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "file_size_too_large", "文件超过大小上限")
		return
	}

	chunkSize := h.chunkSize
	if req.ChunkSize != 0 {
		if req.ChunkSize < minChunkSizeBytes || req.ChunkSize > maxChunkSizeBytes ||
			req.ChunkSize > req.SizeBytes {
			writeError(w, http.StatusBadRequest, "invalid_upload_request",
				"chunk_size 必须为 1MiB～64MiB 且不得大于 size_bytes")
			return
		}
		chunkSize = req.ChunkSize
	} else if chunkSize > req.SizeBytes {
		// 默认分片大于文件时按文件大小切分，避免小文件生成空分片。
		chunkSize = req.SizeBytes
	}
	chunkCount := int((req.SizeBytes + chunkSize - 1) / chunkSize)
	if chunkCount < 1 || chunkCount > maxUploadChunkCount {
		writeError(w, http.StatusBadRequest, "invalid_upload_request",
			fmt.Sprintf("分片数必须在 1..%d 之间，请调整 chunk_size", maxUploadChunkCount))
		return
	}

	expectedSHA := strings.ToLower(strings.TrimSpace(req.SHA256))
	if expectedSHA != "" {
		normalized, err := filemeta.NormalizeSHA256(expectedSHA)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_upload_request", "sha256 必须为 64 位十六进制")
			return
		}
		expectedSHA = normalized
	}

	session := &upload.Session{
		ID:             uuid.NewString(),
		TenantID:       claims.TenantID,
		UploaderUserID: claims.UserID,
		FileName:       fileName,
		ContentType:    contentType,
		SizeBytes:      req.SizeBytes,
		ChunkSize:      chunkSize,
		ChunkCount:     chunkCount,
		ExpectedSHA256: expectedSHA,
		Status:         upload.StatusUploading,
		ExpiresAt:      h.now().Add(h.sessionTTL),
	}
	if err := h.sessions.Create(r.Context(), session); err != nil {
		logx.WithContext(r.Context()).Errorf("创建上传会话失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}

	h.recordUploadAudit(r, claims, audit.ActionFileUploadCreate, "created_upload:"+session.ID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, uploadCreateResponse{
		UploadID:      session.ID,
		Status:        session.Status,
		ChunkSize:     session.ChunkSize,
		ChunkCount:    session.ChunkCount,
		UploadedParts: []int{},
		ExpiresAt:     session.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

// Get 处理 GET /api/v1/files/uploads/{upload_id}：返回会话状态与已上传分片编号，用于断点续传。
// 记录存在但磁盘分片缺失的编号不返回给客户端（视为需补传），并尽力清理对应记录。
func (h *UploadHandler) Get(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	uploadID, ok := parseUploadID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "upload_not_found", "上传会话不存在")
		return
	}

	session, err := h.loadSession(r, claims, uploadID)
	if err != nil {
		h.writeSessionError(w, r, err)
		return
	}
	parts, err := h.sessions.ListParts(r.Context(), claims.TenantID, uploadID)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("查询分片记录失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}

	uploaded := make([]int, 0, len(parts))
	for _, part := range parts {
		if _, err := h.objects.HeadObject(r.Context(), chunkObjectKey(claims.TenantID, uploadID, part.PartIndex)); err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				// 记录在而分片缺失：不返回该编号，客户端会补传。
				h.deletePartRecord(r.Context(), claims.TenantID, uploadID, part.PartIndex, part.SHA256)
				continue
			}
			logx.WithContext(r.Context()).Errorf("检查分片对象失败: %v", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
		uploaded = append(uploaded, part.PartIndex)
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, uploadSessionResponse{
		UploadID:      session.ID,
		Status:        session.Status,
		FileName:      session.FileName,
		ContentType:   session.ContentType,
		SizeBytes:     session.SizeBytes,
		ChunkSize:     session.ChunkSize,
		ChunkCount:    session.ChunkCount,
		SHA256:        session.ExpectedSHA256,
		UploadedParts: uploaded,
		ExpiresAt:     session.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

// PutPart 处理 PUT /api/v1/files/uploads/{upload_id}/parts/{index}：上传单个分片。
// 分片先以流式写入 staging 临时对象并同步计算 SHA-256，幂等占位成功后再改名到分片目录；
// 同片同摘要幂等返回 204，不同摘要返回 409 chunk_conflict，绝不覆盖已存在分片。
func (h *UploadHandler) PutPart(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	uploadID, ok := parseUploadID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "upload_not_found", "上传会话不存在")
		return
	}
	index, ok := parsePartIndex(pathvar.Vars(r)["index"])
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_upload_request", "分片编号必须为十进制非负整数")
		return
	}
	key := strings.TrimSpace(r.Header.Get(idempotency.HeaderKey))
	if !idempotency.ValidKey(key) {
		writeError(w, http.StatusBadRequest, "invalid_idempotency_key",
			"Idempotency-Key 必须为 8..128 个可见 ASCII 字符")
		return
	}

	session, err := h.loadSession(r, claims, uploadID)
	if err != nil {
		h.writeSessionError(w, r, err)
		return
	}
	if session.Status != upload.StatusUploading {
		writeError(w, http.StatusConflict, "upload_state_conflict", "当前会话状态不允许上传分片")
		return
	}
	if index >= session.ChunkCount {
		writeError(w, http.StatusBadRequest, "invalid_upload_request", "分片编号超出 chunk_count 范围")
		return
	}
	expectedSize := expectedPartSize(session, index)

	r.Body = http.MaxBytesReader(w, r.Body, session.ChunkSize)
	stagingKey := claims.TenantID + "/staging/" + uuid.NewString()
	size, digest, err := h.objects.PutObject(r.Context(), stagingKey, r.Body, expectedSize)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) || errors.Is(err, storage.ErrTooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "file_size_too_large", "分片超过预期大小")
			return
		}
		logx.WithContext(r.Context()).Errorf("写入分片临时对象失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if declared := strings.TrimSpace(r.Header.Get(headerChunkSHA256)); declared != "" {
		normalized, err := filemeta.NormalizeSHA256(declared)
		if err != nil || normalized != digest {
			h.cleanupObject(r.Context(), stagingKey)
			writeError(w, http.StatusBadRequest, "invalid_chunk_hash", "X-Chunk-SHA256 必须与分片内容一致")
			return
		}
	}
	if size != expectedSize {
		h.cleanupObject(r.Context(), stagingKey)
		writeError(w, http.StatusBadRequest, "upload_size_mismatch", "分片大小与声明不一致")
		return
	}

	scope := r.Method + " " + r.URL.Path
	rec := idempotency.Record{
		ID:          uuid.NewString(),
		TenantID:    claims.TenantID,
		Scope:       scope,
		Key:         key,
		RequestHash: digest,
		Status:      idempotency.StatusInProgress,
		ExpiresAt:   h.now().Add(h.lease),
	}
	existing, created, err := h.idempotency.Claim(r.Context(), rec)
	if err != nil {
		h.cleanupObject(r.Context(), stagingKey)
		logx.WithContext(r.Context()).Errorf("占位分片幂等键失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if !created {
		h.cleanupObject(r.Context(), stagingKey)
		if existing.RequestHash != rec.RequestHash {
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

	inserted, existingSHA, err := h.sessions.AddPart(r.Context(), claims.TenantID, uploadID, index, size, digest)
	if err != nil {
		h.releaseClaim(r.Context(), rec.ID)
		h.cleanupObject(r.Context(), stagingKey)
		if errors.Is(err, upload.ErrNotFound) || errors.Is(err, upload.ErrExpired) ||
			errors.Is(err, upload.ErrStateConflict) {
			h.writeSessionError(w, r, err)
			return
		}
		logx.WithContext(r.Context()).Errorf("登记分片失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if !inserted {
		h.releaseClaim(r.Context(), rec.ID)
		h.cleanupObject(r.Context(), stagingKey)
		if existingSHA != digest {
			writeError(w, http.StatusConflict, "chunk_conflict", "该分片编号已上传不同内容")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
		return
	}

	chunkKey := chunkObjectKey(claims.TenantID, uploadID, index)
	if err := h.objects.MoveObject(r.Context(), stagingKey, chunkKey); err != nil {
		h.deletePartRecord(r.Context(), claims.TenantID, uploadID, index, digest)
		h.releaseClaim(r.Context(), rec.ID)
		h.cleanupObject(r.Context(), stagingKey)
		logx.WithContext(r.Context()).Errorf("分片落盘失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}

	// 改名落盘后必须重新读取权威状态。清理或取消可能恰好发生在 AddPart 与 MoveObject
	// 之间；此时补偿删除对象与登记，不能让终态会话残留一个“成功”分片。
	current, err := h.loadSession(r, claims, uploadID)
	if err != nil || current.Status != upload.StatusUploading {
		h.cleanupObject(r.Context(), chunkKey)
		h.deletePartRecord(r.Context(), claims.TenantID, uploadID, index, digest)
		h.releaseClaim(r.Context(), rec.ID)
		if err != nil {
			h.writeSessionError(w, r, err)
			return
		}
		if current.Status == upload.StatusExpired {
			h.writeSessionError(w, r, upload.ErrExpired)
			return
		}
		h.writeSessionError(w, r, upload.ErrStateConflict)
		return
	}

	h.completeClaim(r, rec.ID, http.StatusNoContent, "", nil)
	h.recordUploadAudit(r, claims, audit.ActionFileUploadChunk,
		fmt.Sprintf("upload_chunk:%s:%d", uploadID, index))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// Complete 处理 POST /api/v1/files/uploads/{upload_id}/complete：校验并流式合并分片。
// 合并全程单次缓冲有界，临时对象落盘后改名为正式对象，再写文件元数据并标记会话完成。
func (h *UploadHandler) Complete(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	uploadID, ok := parseUploadID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "upload_not_found", "上传会话不存在")
		return
	}

	session, err := h.loadSession(r, claims, uploadID)
	if err != nil {
		h.writeSessionError(w, r, err)
		return
	}
	if session.Status == upload.StatusCompleted {
		h.replayCompleted(w, r, claims, session)
		return
	}
	if session.Status != upload.StatusUploading {
		writeError(w, http.StatusConflict, "upload_state_conflict", "当前会话状态不允许合并")
		return
	}

	parts, err := h.sessions.ListParts(r.Context(), claims.TenantID, uploadID)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("查询分片记录失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if !partsComplete(session, parts) {
		writeError(w, http.StatusConflict, "upload_incomplete", "分片未全部上传")
		return
	}

	merging, err := h.sessions.BeginMerge(r.Context(), claims.TenantID, claims.UserID, uploadID)
	if err != nil {
		h.writeSessionError(w, r, err)
		return
	}

	readers := make([]io.Reader, 0, len(parts))
	for i := 0; i < merging.ChunkCount; i++ {
		reader, _, err := h.objects.GetObject(r.Context(), chunkObjectKey(claims.TenantID, uploadID, i))
		if err != nil {
			closeReaders(readers)
			h.abortMerge(r.Context(), claims, uploadID)
			if errors.Is(err, storage.ErrNotFound) {
				writeError(w, http.StatusConflict, "upload_incomplete", "分片未全部上传")
				return
			}
			logx.WithContext(r.Context()).Errorf("打开分片对象失败: %v", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
		readers = append(readers, reader)
	}

	mergeKey := claims.TenantID + "/staging/" + uuid.NewString()
	size, digest, err := h.objects.PutObject(r.Context(), mergeKey, io.MultiReader(readers...), merging.SizeBytes)
	closeReaders(readers)
	if err != nil {
		h.abortMerge(r.Context(), claims, uploadID)
		h.cleanupObject(r.Context(), mergeKey)
		if errors.Is(err, storage.ErrTooLarge) {
			writeError(w, http.StatusConflict, "upload_size_mismatch", "合并后大小与声明不一致")
			return
		}
		logx.WithContext(r.Context()).Errorf("合并分片失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if size != merging.SizeBytes {
		h.abortMerge(r.Context(), claims, uploadID)
		h.cleanupObject(r.Context(), mergeKey)
		writeError(w, http.StatusConflict, "upload_size_mismatch", "合并后大小与声明不一致")
		return
	}
	if merging.ExpectedSHA256 != "" && merging.ExpectedSHA256 != digest {
		h.abortMerge(r.Context(), claims, uploadID)
		h.cleanupObject(r.Context(), mergeKey)
		writeError(w, http.StatusConflict, "upload_checksum_mismatch", "合并后摘要与声明不一致")
		return
	}

	objectKey := buildObjectKey(h.now(), claims.TenantID)
	if err := h.objects.MoveObject(r.Context(), mergeKey, objectKey); err != nil {
		h.abortMerge(r.Context(), claims, uploadID)
		h.cleanupObject(r.Context(), mergeKey)
		logx.WithContext(r.Context()).Errorf("合并对象落盘失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}

	meta := &filemeta.FileMeta{
		ID:             uuid.NewString(),
		TenantID:       claims.TenantID,
		UploaderUserID: claims.UserID,
		FileName:       merging.FileName,
		ObjectKey:      objectKey,
		SHA256:         digest,
		SizeBytes:      size,
		ContentType:    merging.ContentType,
		Status:         filemeta.StatusActive,
	}
	if err := h.meta.Insert(r.Context(), meta); err != nil {
		h.abortMerge(r.Context(), claims, uploadID)
		h.cleanupObject(r.Context(), objectKey)
		logx.WithContext(r.Context()).Errorf("写入文件元数据失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if err := h.sessions.MarkCompleted(r.Context(), claims.TenantID, claims.UserID, uploadID, meta.ID); err != nil {
		// 文件已可用；会话状态异常只记日志，由人工或后续补偿处理。
		logx.WithContext(r.Context()).Errorf("标记上传会话完成失败 upload=%s: %v", uploadID, err)
	}
	h.removeChunks(r.Context(), claims.TenantID, uploadID)
	h.recordUploadAudit(r, claims, audit.ActionFileUpload, "uploaded_file:"+meta.ID)

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, fileUploadResponse{
		ID:          meta.ID,
		FileName:    meta.FileName,
		SizeBytes:   meta.SizeBytes,
		SHA256:      meta.SHA256,
		ContentType: meta.ContentType,
	})
}

// Cancel 处理 DELETE /api/v1/files/uploads/{upload_id}：取消会话并尽力清理分片目录。
func (h *UploadHandler) Cancel(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	uploadID, ok := parseUploadID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "upload_not_found", "上传会话不存在")
		return
	}

	session, err := h.loadSession(r, claims, uploadID)
	if err != nil {
		h.writeSessionError(w, r, err)
		return
	}
	// 已取消按幂等成功处理，不重复写审计。
	if session.Status == upload.StatusCanceled {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if session.Status != upload.StatusUploading {
		writeError(w, http.StatusConflict, "upload_state_conflict", "当前会话状态不允许取消")
		return
	}
	if err := h.sessions.Cancel(r.Context(), claims.TenantID, claims.UserID, uploadID); err != nil {
		if errors.Is(err, upload.ErrStateConflict) {
			writeError(w, http.StatusConflict, "upload_state_conflict", "当前会话状态不允许取消")
			return
		}
		logx.WithContext(r.Context()).Errorf("取消上传会话失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}

	h.removeChunks(r.Context(), claims.TenantID, uploadID)
	h.recordUploadAudit(r, claims, audit.ActionFileUploadCancel, "canceled_upload:"+uploadID)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// loadSession 读取会话并把过期状态统一转为 ErrExpired，避免调用方重复判断。
func (h *UploadHandler) loadSession(r *http.Request, claims *auth.Claims, uploadID string) (*upload.Session, error) {
	session, err := h.sessions.Get(r.Context(), claims.TenantID, claims.UserID, uploadID)
	if err != nil {
		return nil, err
	}
	if (session.Status == upload.StatusUploading || session.Status == upload.StatusMerging) &&
		!session.ExpiresAt.After(h.now()) {
		return nil, upload.ErrExpired
	}
	return session, nil
}

// writeSessionError 把存储层会话错误映射为统一错误响应。
// 跨租户、跨用户与不存在均为 404；过期返回 410；其余状态冲突返回 409。
func (h *UploadHandler) writeSessionError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, upload.ErrNotFound):
		writeError(w, http.StatusNotFound, "upload_not_found", "上传会话不存在")
	case errors.Is(err, upload.ErrExpired):
		writeError(w, http.StatusGone, "upload_expired", "上传会话已过期")
	case errors.Is(err, upload.ErrStateConflict):
		writeError(w, http.StatusConflict, "upload_state_conflict", "上传会话状态冲突")
	case errors.Is(err, upload.ErrInvalidArgument):
		writeError(w, http.StatusNotFound, "upload_not_found", "上传会话不存在")
	default:
		logx.WithContext(r.Context()).Errorf("上传会话操作失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// replayCompleted 在会话已完成时返回既有文件元数据，实现 complete 的幂等成功。
func (h *UploadHandler) replayCompleted(w http.ResponseWriter, r *http.Request, claims *auth.Claims, session *upload.Session) {
	if session.CompletedFileID == "" {
		writeError(w, http.StatusConflict, "upload_state_conflict", "上传会话状态冲突")
		return
	}
	meta, err := h.meta.GetByTenantAndID(r.Context(), claims.TenantID, session.CompletedFileID)
	if err != nil {
		if errors.Is(err, filemeta.ErrNotFound) {
			writeError(w, http.StatusConflict, "upload_state_conflict", "上传会话状态冲突")
			return
		}
		logx.WithContext(r.Context()).Errorf("查询已完成上传的文件失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set(idempotency.ReplayHeader, "true")
	writeJSON(w, http.StatusCreated, fileUploadResponse{
		ID:          meta.ID,
		FileName:    meta.FileName,
		SizeBytes:   meta.SizeBytes,
		SHA256:      meta.SHA256,
		ContentType: meta.ContentType,
	})
}

// expectedPartSize 返回指定分片的预期字节数：仅最后一片可小于 chunk_size。
func expectedPartSize(session *upload.Session, index int) int64 {
	if index == session.ChunkCount-1 {
		return session.SizeBytes - session.ChunkSize*int64(session.ChunkCount-1)
	}
	return session.ChunkSize
}

// partsComplete 校验分片数量、编号连续且大小与声明一致。
func partsComplete(session *upload.Session, parts []*upload.Part) bool {
	if len(parts) != session.ChunkCount {
		return false
	}
	for i, part := range parts {
		if part.PartIndex != i || part.SizeBytes != expectedPartSize(session, i) {
			return false
		}
	}
	return true
}

// chunkObjectKey 生成服务端受控的分片对象键：tenant/chunks/upload_id/index。
func chunkObjectKey(tenantID, uploadID string, index int) string {
	return tenantID + "/chunks/" + uploadID + "/" + strconv.Itoa(index)
}

// parseUploadID 解析并校验路径中的会话标识，非法值与不存在同样按 404 处理。
func parseUploadID(r *http.Request) (string, bool) {
	raw := pathvar.Vars(r)["upload_id"]
	if _, err := uuid.Parse(raw); err != nil {
		return "", false
	}
	return raw, true
}

// parsePartIndex 只接受纯十进制数字，拒绝符号、空白与超长输入。
func parsePartIndex(raw string) (int, bool) {
	if raw == "" || len(raw) > 10 {
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, false
		}
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 {
		return 0, false
	}
	return value, true
}

// closeReaders 关闭全部分片读句柄，忽略单个关闭错误。
func closeReaders(readers []io.Reader) {
	for _, reader := range readers {
		if closer, ok := reader.(io.Closer); ok {
			_ = closer.Close()
		}
	}
}

// abortMerge 把 merging 回退为 uploading，失败只记运行日志。
func (h *UploadHandler) abortMerge(ctx context.Context, claims *auth.Claims, uploadID string) {
	if err := h.sessions.AbortMerge(ctx, claims.TenantID, claims.UserID, uploadID); err != nil {
		logx.WithContext(ctx).Errorf("回退合并状态失败 upload=%s: %v", uploadID, err)
	}
}

// removeChunks 删除会话分片目录；失败只记运行日志，残留由过期清理兜底。
func (h *UploadHandler) removeChunks(ctx context.Context, tenantID, uploadID string) {
	if err := h.objects.RemoveChunks(ctx, tenantID, uploadID); err != nil {
		logx.WithContext(ctx).Errorf("删除分片目录失败 upload=%s: %v", uploadID, err)
	}
}

// deletePartRecord 删除磁盘分片缺失的记录，失败只记运行日志。
func (h *UploadHandler) deletePartRecord(ctx context.Context, tenantID, uploadID string, index int, sha256 string) {
	if err := h.sessions.DeletePart(ctx, tenantID, uploadID, index, sha256); err != nil {
		logx.WithContext(ctx).Errorf("清理缺失分片记录失败 upload=%s index=%d: %v", uploadID, index, err)
	}
}

// cleanupObject 删除临时对象；失败只记运行日志，不改变主流程响应。
func (h *UploadHandler) cleanupObject(ctx context.Context, key string) {
	if err := h.objects.DeleteObject(ctx, key); err != nil && !errors.Is(err, storage.ErrNotFound) {
		logx.WithContext(ctx).Errorf("清理对象 %s 失败: %v", key, err)
	}
}

// completeClaim 用独立超时写回分片幂等结果。
func (h *UploadHandler) completeClaim(r *http.Request, id string, status int, contentType string, body []byte) {
	ctx, cancel := httpx.DetachedContext(r, finishTimeout)
	defer cancel()
	if err := h.idempotency.Complete(ctx, id, status, contentType, body, h.now().Add(h.retention)); err != nil {
		logx.WithContext(r.Context()).Errorf("写回分片幂等结果失败: %v", err)
	}
}

// releaseClaim 用独立超时释放处理中占位，允许客户端用同一键重试。
func (h *UploadHandler) releaseClaim(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(ctx, finishTimeout)
	defer cancel()
	if err := h.idempotency.Release(ctx, id); err != nil {
		logx.WithContext(ctx).Errorf("释放分片幂等记录失败: %v", err)
	}
}

// recordIdempotencyConflict 记录幂等键复用审计。
func (h *UploadHandler) recordIdempotencyConflict(r *http.Request, claims *auth.Claims, scope, key string) {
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

// recordUploadAudit 记录分片上传相关审计；失败只记运行日志，不影响响应。
func (h *UploadHandler) recordUploadAudit(r *http.Request, claims *auth.Claims, action, reason string) {
	if h.audit == nil {
		return
	}
	ctx, cancel := httpx.DetachedContext(r, 2*time.Second)
	defer cancel()
	event := audit.Event{
		TenantID:  claims.TenantID,
		UserID:    claims.UserID,
		Action:    action,
		Resource:  audit.ResourceFile,
		Result:    audit.ResultSuccess,
		Reason:    reason,
		ClientIP:  clientIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := h.audit.Record(ctx, event); err != nil {
		logx.WithContext(r.Context()).Errorf("写入分片上传审计失败: %v", err)
	}
}
