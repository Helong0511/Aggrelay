package api

import (
	"context"
	"errors"
	"io"
	"net"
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
	"aggrelay/internal/authz"
	"aggrelay/internal/httpx"
	"aggrelay/internal/registration"
	"aggrelay/internal/tenant"
	"aggrelay/internal/user"
)

const (
	maxRegisterBodyBytes = 4096
	minRegisterPassword  = 8
	maxEmailBytes        = 254
)

// RegistrationUserStore 抽象注册与审批所需的用户查询与补偿禁用。
type RegistrationUserStore interface {
	FindByUsername(ctx context.Context, tenantID, username string) (*user.User, error)
	FindByID(ctx context.Context, tenantID, id string) (*user.User, error)
	Disable(ctx context.Context, tenantID, id string) error
	ClosedIdentityTaken(ctx context.Context, tenantID, username, email string) (bool, error)
}

// RoleGranter 抽象审批通过后的角色绑定。
type RoleGranter interface {
	GrantRole(tenantID, userID, role string) error
}

// RegistrationHandler 处理注册申请与审核。
type RegistrationHandler struct {
	store   registration.Store
	users   RegistrationUserStore
	tenants TenantResolver
	roles   RoleGranter
	audit   audit.Recorder
	now     func() time.Time
}

// NewRegistrationHandler 构造注册处理器。
func NewRegistrationHandler(store registration.Store, users RegistrationUserStore,
	tenants TenantResolver, roles RoleGranter, recorder audit.Recorder) (*RegistrationHandler, error) {
	if store == nil || users == nil || tenants == nil {
		return nil, errors.New("注册处理器依赖不能为空")
	}
	return &RegistrationHandler{
		store:   store,
		users:   users,
		tenants: tenants,
		roles:   roles,
		audit:   recorder,
		now:     time.Now,
	}, nil
}

type registerRequest struct {
	Username   string `json:"username"`
	Email      string `json:"email"`
	Password   string `json:"password"`
	TenantSlug string `json:"tenant_slug"`
}

type registerResponse struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

// Register 接收公开注册申请，仅落库为待审核，不直接创建账号。
func (h *RegistrationHandler) Register(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRegisterBodyBytes)
	var req registerRequest
	if err := httpx.DecodeBody(w, r, maxRegisterBodyBytes, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		return
	}

	username, ok := user.NormalizeUsername(req.Username)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"用户名必须为 3..128 字节，且仅含小写字母、数字、点、下划线或连字符")
		return
	}
	if utf8.RuneCountInString(req.Password) < minRegisterPassword || len(req.Password) > maxPasswordLength {
		writeError(w, http.StatusBadRequest, "invalid_request", "密码至少 8 个字符且不超过 1024 字节")
		return
	}
	email := strings.TrimSpace(req.Email)
	if len(email) > maxEmailBytes || (email != "" && !validEmail(email)) {
		writeError(w, http.StatusBadRequest, "invalid_request", "邮箱格式不正确")
		return
	}

	tenantID, err := h.resolveTenant(r, req.TenantSlug)
	if err != nil {
		switch {
		case errors.Is(err, tenant.ErrAmbiguous):
			writeError(w, http.StatusBadRequest, "invalid_request", "存在多个可用组织，请提供组织代码")
		case errors.Is(err, tenant.ErrNotFound):
			writeError(w, http.StatusServiceUnavailable, "tenant_unavailable", "当前未开放注册")
		default:
			logx.WithContext(r.Context()).Errorf("注册解析组织失败: %v", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		}
		return
	}

	if existing, err := h.users.FindByUsername(r.Context(), tenantID, username); err == nil && existing != nil {
		// 与待审冲突统一文案，避免公开接口枚举已占用用户名。
		writeError(w, http.StatusConflict, "registration_unavailable", "暂时无法接受该注册申请")
		return
	} else if err != nil && !errors.Is(err, user.ErrNotFound) {
		logx.WithContext(r.Context()).Errorf("注册查询用户失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	closedTaken, err := h.users.ClosedIdentityTaken(r.Context(), tenantID, username, email)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("注册查询已注销账户失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if closedTaken {
		writeError(w, http.StatusConflict, "registration_unavailable", "暂时无法接受该注册申请")
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("注册生成密码哈希失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}

	request := &registration.Request{
		ID:           uuid.NewString(),
		TenantID:     tenantID,
		Username:     username,
		Email:        email,
		PasswordHash: hash,
		SubmittedIP:  auditIP(r),
		UserAgent:    truncate(r.UserAgent(), 500),
	}
	if err := h.store.Create(r.Context(), request); err != nil {
		if errors.Is(err, registration.ErrPendingExists) {
			writeError(w, http.StatusConflict, "registration_unavailable", "暂时无法接受该注册申请")
			return
		}
		logx.WithContext(r.Context()).Errorf("创建注册申请失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}

	h.record(r, tenantID, "", audit.ActionRegistrationSubmit, audit.ResultSuccess, "username:"+username)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusAccepted, registerResponse{
		Status:  "pending",
		Message: "注册申请已提交，等待管理员审核",
	})
}

func (h *RegistrationHandler) resolveTenant(r *http.Request, slug string) (string, error) {
	if strings.TrimSpace(slug) == "" {
		found, err := h.tenants.Default(r.Context())
		if err != nil {
			return "", err
		}
		return found.ID, nil
	}
	found, err := h.tenants.GetBySlug(r.Context(), slug)
	if err != nil {
		return "", err
	}
	return found.ID, nil
}

type registrationView struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	Email        string `json:"email"`
	Status       string `json:"status"`
	SubmittedAt  string `json:"submitted_at"`
	SubmittedIP  string `json:"submitted_ip"`
	UserAgent    string `json:"user_agent"`
	ReviewedBy   string `json:"reviewed_by"`
	ReviewerName string `json:"reviewer_name"`
	ReviewedAt   string `json:"reviewed_at,omitempty"`
	ReviewNote   string `json:"review_note"`
}

// registrationListResponse 是分页列表响应，回显实际生效的单页条数并提供下一页游标。
type registrationListResponse struct {
	Items      []registrationView `json:"items"`
	Limit      int                `json:"limit"`
	NextCursor string             `json:"next_cursor"`
}

// List 返回当前租户的注册申请，支持状态过滤与键集游标分页。
func (h *RegistrationHandler) List(w http.ResponseWriter, r *http.Request) {
	claims, ok := authzClaims(w, r)
	if !ok {
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	switch status {
	case "", registration.StatusPending, registration.StatusApproved, registration.StatusRejected:
	default:
		writeError(w, http.StatusBadRequest, "invalid_request", "status 取值不合法")
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(query) > 128 {
		writeError(w, http.StatusBadRequest, "invalid_request", "查询内容不能超过 128 字")
		return
	}
	fp := listCursorFingerprint("registrations", claims.TenantID, claims.UserID, listQueryFilters(r)...)
	if err := assertListCursorBinding(r, fp); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "分页游标与当前查询条件不匹配")
		return
	}
	limit := 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > registration.MaxListLimit {
			writeError(w, http.StatusBadRequest, "invalid_request", "limit 取值不合法")
			return
		}
		limit = parsed
	}
	after, afterID, err := decodeListCursor(strings.TrimSpace(r.URL.Query().Get("cursor")))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "cursor 必须为合法分页游标")
		return
	}

	items, err := h.store.List(r.Context(), claims.TenantID, registration.ListOptions{
		Status:  status,
		Limit:   limit,
		After:   after,
		AfterID: afterID,
		Query:   query,
	})
	if err != nil {
		logx.WithContext(r.Context()).Errorf("查询注册申请失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	// limit 未指定时存储层按 DefaultListLimit 多取一条，这里统一截断并生成游标。
	effectiveLimit := limit
	if effectiveLimit <= 0 {
		effectiveLimit = registration.DefaultListLimit
	}
	hasMore := len(items) > effectiveLimit
	if hasMore {
		items = items[:effectiveLimit]
	}

	views := make([]registrationView, 0, len(items))
	names := make(map[string]string)
	for _, item := range items {
		view := registrationView{
			ID:          item.ID,
			Username:    item.Username,
			Email:       item.Email,
			Status:      item.Status,
			SubmittedAt: item.SubmittedAt.UTC().Format(time.RFC3339),
			SubmittedIP: item.SubmittedIP,
			UserAgent:   item.UserAgent,
			ReviewedBy:  item.ReviewedBy,
			ReviewNote:  item.ReviewNote,
		}
		if item.ReviewedAt != nil {
			view.ReviewedAt = item.ReviewedAt.UTC().Format(time.RFC3339)
		}
		if item.ReviewedBy != "" {
			if name, ok := names[item.ReviewedBy]; ok {
				view.ReviewerName = name
			} else if reviewer, err := h.users.FindByID(r.Context(), claims.TenantID, item.ReviewedBy); err == nil {
				names[item.ReviewedBy] = reviewer.Username
				view.ReviewerName = reviewer.Username
			}
		}
		views = append(views, view)
	}
	nextCursor := ""
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		nextCursor = encodeListCursor(last.SubmittedAt, last.ID, fp)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, registrationListResponse{Items: views, Limit: effectiveLimit, NextCursor: nextCursor})
}

type approveRequest struct {
	Role string `json:"role"`
}

// Approve 审批通过注册申请并创建账号，默认绑定 customer（客户）角色。
func (h *RegistrationHandler) Approve(w http.ResponseWriter, r *http.Request) {
	claims, ok := authzClaims(w, r)
	if !ok {
		return
	}
	id, ok := parsePathUUID(w, r, "id")
	if !ok {
		return
	}

	var req approveRequest
	if !decodeOptionalJSON(w, r, &req) {
		return
	}
	role, ok := authz.NormalizeRole(req.Role)
	if req.Role == "" {
		role, ok = authz.RoleCustomer, true
	}
	// 注册审批不得直接赋予超级管理员；其余内置业务角色可选。
	allowed := role == authz.RoleCustomer || role == authz.RoleAgent ||
		role == authz.RoleOperator || role == authz.RoleFinance ||
		role == authz.RoleOperations || role == authz.RoleManager
	if !ok || !allowed {
		writeError(w, http.StatusBadRequest, "invalid_request", "role 仅支持 客户/代理/操作员/财务/营运/管理员")
		return
	}

	approved, err := h.store.Approve(r.Context(), claims.TenantID, id, claims.UserID, h.now())
	if err != nil {
		switch {
		case errors.Is(err, registration.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "注册申请不存在")
		case errors.Is(err, registration.ErrNotPending):
			writeError(w, http.StatusConflict, "registration_not_pending", "该申请已被处理")
		case errors.Is(err, registration.ErrClosedIdentity):
			writeError(w, http.StatusConflict, "closed_identity", "该用户名或邮箱属于已注销账户，不能再次注册")
		case errors.Is(err, registration.ErrUsernameTaken):
			writeError(w, http.StatusConflict, "username_exists", "用户名已被占用，无法通过")
		default:
			logx.WithContext(r.Context()).Errorf("审批注册申请失败: %v", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		}
		return
	}

	if h.roles != nil {
		if err := h.roles.GrantRole(claims.TenantID, approved.ID, role); err != nil {
			logx.WithContext(r.Context()).Errorf("审批后绑定角色失败: %v", err)
			// 角色绑定失败时禁用刚创建的账号，避免出现 active 且无角色的可登录用户。
			if disableErr := h.users.Disable(r.Context(), claims.TenantID, approved.ID); disableErr != nil {
				logx.WithContext(r.Context()).Errorf("审批补偿禁用用户失败: user=%s err=%v", approved.ID, disableErr)
			}
			h.record(r, claims.TenantID, claims.UserID, audit.ActionRegistrationApprove,
				audit.ResultFailure, "role_grant_failed:"+approved.Username)
			writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
	}
	h.record(r, claims.TenantID, claims.UserID, audit.ActionRegistrationApprove,
		audit.ResultSuccess, "username:"+approved.Username+" role:"+role)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, map[string]any{
		"user_id":  approved.ID,
		"username": approved.Username,
		"status":   "active",
		"role":     role,
	})
}

type rejectRequest struct {
	Note string `json:"note"`
}

// Reject 驳回注册申请并记录原因。
func (h *RegistrationHandler) Reject(w http.ResponseWriter, r *http.Request) {
	claims, ok := authzClaims(w, r)
	if !ok {
		return
	}
	id, ok := parsePathUUID(w, r, "id")
	if !ok {
		return
	}
	var req rejectRequest
	if !decodeOptionalJSON(w, r, &req) {
		return
	}
	note := strings.TrimSpace(req.Note)
	if utf8.RuneCountInString(note) > 200 {
		writeError(w, http.StatusBadRequest, "invalid_request", "驳回原因不能超过 200 字")
		return
	}
	if err := h.store.Reject(r.Context(), claims.TenantID, id, claims.UserID, note, h.now()); err != nil {
		if errors.Is(err, registration.ErrNotPending) {
			writeError(w, http.StatusConflict, "registration_not_pending", "该申请已被处理")
			return
		}
		logx.WithContext(r.Context()).Errorf("驳回注册申请失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	h.record(r, claims.TenantID, claims.UserID, audit.ActionRegistrationReject, audit.ResultSuccess, note)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func (h *RegistrationHandler) record(r *http.Request, tenantID, userID, action, result, reason string) {
	if h.audit == nil {
		return
	}
	ctx, cancel := httpx.DetachedContext(r, 2*time.Second)
	defer cancel()
	event := audit.Event{
		TenantID:  tenantID,
		UserID:    userID,
		Action:    action,
		Resource:  audit.ResourceUser,
		Result:    result,
		Reason:    truncate(reason, 200),
		ClientIP:  auditIP(r),
		UserAgent: truncate(r.UserAgent(), 500),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := h.audit.Record(ctx, event); err != nil {
		logx.WithContext(r.Context()).Errorf("写入审计日志失败: %v", err)
	}
}

// decodeOptionalJSON 允许空请求体，非空时必须是合法 JSON。
func decodeOptionalJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxRegisterBodyBytes)
	if err := httpx.DecodeBody(w, r, maxRegisterBodyBytes, dst); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, httpx.ErrEmptyBody) {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		return false
	}
	return true
}

// parsePathUUID 从路径参数解析 UUID，失败写 400。
func parsePathUUID(w http.ResponseWriter, r *http.Request, name string) (string, bool) {
	parsed, err := uuid.Parse(strings.TrimSpace(pathvar.Vars(r)[name]))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", name+" 必须为 UUID")
		return "", false
	}
	return parsed.String(), true
}

func validEmail(email string) bool {
	at := strings.IndexByte(email, '@')
	return at > 0 && at < len(email)-1 && !strings.ContainsAny(email, " \t\r\n")
}

func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit]
}

// auditIP 在直连为回环地址时信任 X-Real-IP，避免反向代理后审计只剩 127.0.0.1。
func auditIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if forwarded := strings.TrimSpace(r.Header.Get("X-Real-IP")); forwarded != "" {
			if parsed := net.ParseIP(forwarded); parsed != nil {
				return parsed.String()
			}
		}
	}
	return host
}
