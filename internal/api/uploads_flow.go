package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/filemeta"
	"aggrelay/internal/idempotency"
	"aggrelay/internal/metrics"
	"aggrelay/internal/storage"
	"aggrelay/internal/upload"
)

// parsePartRequest 校验认证、分片编号与幂等键，返回请求上下文中的关键参数。
func (h *UploadHandler) parsePartRequest(w http.ResponseWriter, r *http.Request) (*auth.Claims, string, int, string, bool) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return nil, "", 0, "", false
	}
	uploadID, ok := parseUploadID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "upload_not_found", "上传会话不存在")
		return nil, "", 0, "", false
	}
	index, ok := parsePartIndex(pathvar.Vars(r)["index"])
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_upload_request", "分片编号必须为十进制非负整数")
		return nil, "", 0, "", false
	}
	key := strings.TrimSpace(r.Header.Get(idempotency.HeaderKey))
	if !idempotency.ValidKey(key) {
		writeError(w, http.StatusBadRequest, "invalid_idempotency_key",
			"Idempotency-Key 必须为 8..128 个可见 ASCII 字符")
		return nil, "", 0, "", false
	}
	return claims, uploadID, index, key, true
}

// stagePart 以流式写入 staging 临时对象并校验摘要与大小。
func (h *UploadHandler) stagePart(w http.ResponseWriter, r *http.Request, claims *auth.Claims,
	session *upload.Session, index int, rollback func(string, string)) (string, int64, string, bool) {
	expectedSize := expectedPartSize(session, index)
	r.Body = http.MaxBytesReader(w, r.Body, session.ChunkSize)
	stagingKey := claims.TenantID + "/staging/" + uuid.NewString()
	size, digest, err := h.objects.PutObject(r.Context(), stagingKey, r.Body, expectedSize)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) || errors.Is(err, storage.ErrTooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "file_size_too_large", "分片超过预期大小")
			return "", 0, "", false
		}
		logx.WithContext(r.Context()).Errorf("写入分片临时对象失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return "", 0, "", false
	}
	if declared := strings.TrimSpace(r.Header.Get(headerChunkSHA256)); declared != "" {
		normalized, err := filemeta.NormalizeSHA256(declared)
		if err != nil || normalized != digest {
			rollback("", stagingKey)
			writeError(w, http.StatusBadRequest, "invalid_chunk_hash", "X-Chunk-SHA256 必须与分片内容一致")
			return "", 0, "", false
		}
	}
	if size != expectedSize {
		rollback("", stagingKey)
		writeError(w, http.StatusBadRequest, "upload_size_mismatch", "分片大小与声明不一致")
		return "", 0, "", false
	}
	return stagingKey, size, digest, true
}

// claimPart 占位幂等键并处理重复提交（重放、冲突或处理中）。
func (h *UploadHandler) claimPart(w http.ResponseWriter, r *http.Request, claims *auth.Claims,
	key, digest, stagingKey string, rollback func(string, string)) (idempotency.Record, bool) {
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
		rollback("", stagingKey)
		logx.WithContext(r.Context()).Errorf("占位分片幂等键失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return idempotency.Record{}, false
	}
	if !created {
		rollback("", stagingKey)
		if existing.RequestHash != rec.RequestHash {
			metrics.IdempotencyConflict()
			h.recordIdempotencyConflict(r, claims, scope, key)
			writeError(w, http.StatusConflict, "idempotency_key_reused", "幂等键已用于不同请求")
			return idempotency.Record{}, false
		}
		if existing.Status != idempotency.StatusCompleted {
			w.Header().Set("Retry-After", "1")
			writeError(w, http.StatusConflict, "idempotency_in_progress", "相同幂等键的请求正在处理")
			return idempotency.Record{}, false
		}
		metrics.IdempotencyReplay()
		replayUploadResponse(w, existing)
		return idempotency.Record{}, false
	}
	return rec, true
}

// commitPart 登记分片、原子改名落盘，复核会话权威状态后完成幂等占位与审计。
func (h *UploadHandler) commitPart(w http.ResponseWriter, r *http.Request, claims *auth.Claims,
	uploadID string, index int, size int64, digest, stagingKey string,
	rec idempotency.Record, rollback func(string, string)) {
	inserted, existingSHA, err := h.sessions.AddPart(r.Context(), claims.TenantID, uploadID, index, size, digest)
	if err != nil {
		rollback(rec.ID, stagingKey)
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
		rollback(rec.ID, stagingKey)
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
		rollback(rec.ID, stagingKey)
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
