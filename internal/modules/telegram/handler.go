package telegram

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/auth"
)

const maxBodyBytes = 32 << 10

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"code": code, "message": message})
}

func decodeBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		return false
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF && err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		return false
	}
	return true
}

func claimsOf(w http.ResponseWriter, r *http.Request) (*auth.Claims, bool) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return nil, false
	}
	return claims, true
}

// GetSettingsHandler GET /api/v1/telegram/settings
func (s *Service) GetSettingsHandler(w http.ResponseWriter, r *http.Request) {
	claims, ok := claimsOf(w, r)
	if !ok {
		return
	}
	view, err := s.GetSettings(r.Context(), claims.TenantID)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("读取 Telegram 配置失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// PutSettingsHandler PUT /api/v1/telegram/settings
func (s *Service) PutSettingsHandler(w http.ResponseWriter, r *http.Request) {
	claims, ok := claimsOf(w, r)
	if !ok {
		return
	}
	var in SettingsInput
	if !decodeBody(w, r, &in) {
		return
	}
	view, err := s.SaveSettings(r.Context(), claims.TenantID, claims.UserID, in)
	if errors.Is(err, ErrInvalidArgument) {
		writeError(w, http.StatusBadRequest, "invalid_request", "Telegram 配置参数不合法")
		return
	}
	if err != nil {
		logx.WithContext(r.Context()).Errorf("保存 Telegram 配置失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// GetRulesHandler GET /api/v1/telegram/rules
func (s *Service) GetRulesHandler(w http.ResponseWriter, r *http.Request) {
	claims, ok := claimsOf(w, r)
	if !ok {
		return
	}
	items, err := s.ListRules(r.Context(), claims.TenantID)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("读取 Telegram 规则失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

type rulesInput struct {
	Items []Rule `json:"items"`
}

// PutRulesHandler PUT /api/v1/telegram/rules
func (s *Service) PutRulesHandler(w http.ResponseWriter, r *http.Request) {
	claims, ok := claimsOf(w, r)
	if !ok {
		return
	}
	var in rulesInput
	if !decodeBody(w, r, &in) {
		return
	}
	items, err := s.SaveRules(r.Context(), claims.TenantID, in.Items)
	if errors.Is(err, ErrInvalidArgument) {
		writeError(w, http.StatusBadRequest, "invalid_request", "Telegram 操作规则不合法")
		return
	}
	if err != nil {
		logx.WithContext(r.Context()).Errorf("保存 Telegram 规则失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// GetLogsHandler GET /api/v1/telegram/logs
func (s *Service) GetLogsHandler(w http.ResponseWriter, r *http.Request) {
	claims, ok := claimsOf(w, r)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := s.ListLogs(r.Context(), claims.TenantID, limit)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("读取 Telegram 投递记录失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// TestHandler POST /api/v1/telegram/test
func (s *Service) TestHandler(w http.ResponseWriter, r *http.Request) {
	claims, ok := claimsOf(w, r)
	if !ok {
		return
	}
	if r.Body != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, maxBodyBytes))
	}
	err := s.SendTest(r.Context(), claims.TenantID)
	if err != nil {
		msg := err.Error()
		if errors.Is(err, ErrNotReady) {
			writeError(w, http.StatusBadRequest, "invalid_request", "请先保存机器人令牌和会话 ID")
			return
		}
		if strings.Contains(msg, "总开关已关闭") {
			writeError(w, http.StatusConflict, "conflict", "Telegram 通知总开关已关闭")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request", msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
