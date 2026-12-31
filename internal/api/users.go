package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/httpx"
	"aggrelay/internal/rbac"
	"aggrelay/internal/user"
)

const (
	maxCreateUserBodyBytes = 4096
	minPasswordRunes       = 8
	// defaultUserListLimit 是用户列表未指定 limit 时的默认单页条数。
	defaultUserListLimit = 50
)

// CreateUserStore 抽象用户写入。
type CreateUserStore interface {
	Create(ctx context.Context, u *user.User) error
}

type createUserWithRolesStore interface {
	CreateUserWithRoles(ctx context.Context, u *user.User, in rbac.UserInput,
		roles []string, ch rbac.Change) (*rbac.UserSettings, error)
	RoleDefined(ctx context.Context, tenantID, name string) (bool, error)
}

// CreateUserHandler 由管理员在当前租户内创建用户。
type CreateUserHandler struct {
	store  CreateUserStore
	audit  audit.Recorder
	reload PolicyReloader
}

// NewCreateUserHandler 构造用户创建处理器。recorder 为空时不写审计。
func NewCreateUserHandler(store CreateUserStore, recorder audit.Recorder) (*CreateUserHandler, error) {
	if store == nil {
		return nil, errors.New("创建用户处理器依赖不能为空")
	}
	return &CreateUserHandler{store: store, audit: recorder}, nil
}

// WithPolicyReloader 配置角色写入后的授权策略重载器。
func (h *CreateUserHandler) WithPolicyReloader(reloader PolicyReloader) {
	h.reload = reloader
}

type createUserRequest struct {
	Username    string   `json:"username"`
	Password    string   `json:"password"`
	DisplayName string   `json:"display_name"`
	Email       string   `json:"email"`
	Roles       []string `json:"roles"`
}

type createUserResponse struct {
	TenantID string `json:"tenant_id"`
	UserID   string `json:"user_id"`
	Username string `json:"username"`
	Status   string `json:"status"`
}

// Create 在认证声明的租户内创建 active 用户，不接受客户端传入租户标识。
func (h *CreateUserHandler) Create(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxCreateUserBodyBytes)
	var req createUserRequest
	if err := httpx.DecodeBody(w, r, maxCreateUserBodyBytes, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		return
	}

	username, ok := user.NormalizeUsername(req.Username)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"用户名必须为 3..128 字节，且仅含小写字母、数字、点、下划线或连字符")
		return
	}
	if utf8.RuneCountInString(req.Password) < minPasswordRunes || len(req.Password) > maxPasswordLength {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"密码至少 8 个字符且不超过 1024 字节")
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("创建用户时生成密码哈希失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}

	u := &user.User{
		ID:           uuid.NewString(),
		TenantID:     claims.TenantID,
		Username:     username,
		PasswordHash: hash,
		Status:       user.StatusActive,
	}
	integrated := false
	var createErr error
	if store, ok := h.store.(createUserWithRolesStore); ok {
		roles, valid := normalizeCreateRoles(r.Context(), store, claims.TenantID, req.Roles)
		if !valid {
			writeError(w, http.StatusBadRequest, "invalid_request", "角色未登记、已停用或数量超限")
			return
		}
		settings := rbac.UserInput{
			DisplayName: strings.TrimSpace(req.DisplayName),
			Email:       strings.TrimSpace(req.Email),
			Locale:      "zh-CN",
			Timezone:    "UTC",
			Status:      user.StatusActive,
		}
		ch := rbac.Change{
			ActorTenant: claims.TenantID, ActorID: claims.UserID, ActorUsername: claims.Username,
			Action: audit.ActionUserCreate, Resource: audit.ResourceUser,
			Reason: "created_user:" + u.ID, RequestID: httpx.RequestIDFromContext(r.Context()),
		}
		_, createErr = store.CreateUserWithRoles(r.Context(), u, settings, roles, ch)
		integrated = createErr == nil
	} else {
		createErr = h.store.Create(r.Context(), u)
	}
	if createErr != nil {
		if errors.Is(createErr, user.ErrClosedIdentity) || errors.Is(createErr, rbac.ErrClosedIdentity) {
			h.record(r, claims.TenantID, claims.UserID, audit.ResultFailure, "closed_identity")
			writeError(w, http.StatusConflict, "closed_identity", "该用户名或邮箱属于已注销账户，不能再次注册")
			return
		}
		if errors.Is(createErr, user.ErrConflict) || errors.Is(createErr, rbac.ErrConflict) {
			logx.WithContext(r.Context()).Infof("创建用户冲突: tenant=%s username=%s", claims.TenantID, username)
			h.record(r, claims.TenantID, claims.UserID, audit.ResultFailure, "username_exists")
			writeError(w, http.StatusConflict, "username_exists", "用户名已存在")
			return
		}
		logx.WithContext(r.Context()).Errorf("创建用户失败: %v", createErr)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}

	if integrated {
		if h.reload != nil && len(req.Roles) > 0 {
			if err := h.reload.Reload(r.Context()); err != nil {
				logx.WithContext(r.Context()).Errorf("创建用户后重载授权策略失败: %v", err)
			}
		}
	} else {
		h.record(r, claims.TenantID, claims.UserID, audit.ResultSuccess, "created_user:"+u.ID)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, createUserResponse{
		TenantID: u.TenantID,
		UserID:   u.ID,
		Username: u.Username,
		Status:   u.Status,
	})
}

func normalizeCreateRoles(ctx context.Context, store createUserWithRolesStore,
	tenantID string, input []string) ([]string, bool) {
	if len(input) > 32 {
		return nil, false
	}
	seen := make(map[string]struct{}, len(input))
	roles := make([]string, 0, len(input))
	for _, raw := range input {
		role := strings.ToLower(strings.TrimSpace(raw))
		if role == "" {
			continue
		}
		if _, exists := seen[role]; exists {
			continue
		}
		defined, err := store.RoleDefined(ctx, tenantID, role)
		if err != nil || !defined {
			return nil, false
		}
		seen[role] = struct{}{}
		roles = append(roles, role)
	}
	return roles, true
}

// record 同步写审计；失败只记运行日志，不影响用户创建响应。
func (h *CreateUserHandler) record(r *http.Request, tenantID, userID, result, reason string) {
	if h.audit == nil {
		return
	}
	ctx, cancel := httpx.DetachedAuditContext(r)
	defer cancel()
	event := audit.Event{
		TenantID:  tenantID,
		UserID:    userID,
		Action:    audit.ActionUserCreate,
		Resource:  audit.ResourceUser,
		Result:    result,
		Reason:    reason,
		ClientIP:  clientIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := h.audit.Record(ctx, event); err != nil {
		logx.WithContext(r.Context()).Errorf("写入审计日志失败: %v", err)
	}
}

// UserListStore 抽象租户用户列表查询。
type UserListStore interface {
	ListByTenant(ctx context.Context, tenantID string, opts user.ListOptions) ([]user.Summary, error)
}

// UserAllListStore 返回包含已注销账户在内的全量用户摘要。
type UserAllListStore interface {
	ListAllByTenant(ctx context.Context, tenantID string, opts user.ListOptions) ([]user.Summary, error)
}

// UserListHandler 返回当前租户的用户摘要与在线状态。
type UserListHandler struct {
	store    UserListStore
	sessions SessionStore
}

// NewUserListHandler 构造用户列表处理器。
func NewUserListHandler(store UserListStore) (*UserListHandler, error) {
	if store == nil {
		return nil, errors.New("用户列表处理器依赖不能为空")
	}
	return &UserListHandler{store: store}, nil
}

// WithPresence 注入会话存储，使用户列表附带在线状态与最近活跃信息。
func (h *UserListHandler) WithPresence(sessions SessionStore) {
	h.sessions = sessions
}

type userView struct {
	ID                  string        `json:"id"`
	Username            string        `json:"username"`
	DisplayName         string        `json:"display_name"`
	Email               string        `json:"email"`
	Status              string        `json:"status"`
	CreatedAt           string        `json:"created_at"`
	SubjectType         string        `json:"subject_type"`
	FailedLoginAttempts int           `json:"failed_login_attempts"`
	LockedUntil         string        `json:"locked_until,omitempty"`
	LoginLocked         bool          `json:"login_locked"`
	LastLoginAt         string        `json:"last_login_at,omitempty"`
	SecurityEpoch       int64         `json:"security_epoch"`
	StatusReason        string        `json:"status_reason,omitempty"`
	Presence            user.Presence `json:"presence"`
	Online              bool          `json:"online"`
}

type userListResponse struct {
	Items      []userView `json:"items"`
	Limit      int        `json:"limit"`
	NextCursor string     `json:"next_cursor"`
}

// List 返回当前租户用户列表，租户只取令牌声明。
// 支持 limit、q 用户名子串过滤与键集游标 cursor，默认 limit=50、上限 500。
func (h *UserListHandler) List(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	fp := listCursorFingerprint("users", claims.TenantID, claims.UserID, listQueryFilters(r)...)
	if err := assertListCursorBinding(r, fp); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "分页游标与当前查询条件不匹配")
		return
	}
	query := r.URL.Query()
	limit := defaultUserListLimit
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > user.MaxListLimit {
			writeError(w, http.StatusBadRequest, "invalid_request", "limit 取值不合法")
			return
		}
		limit = parsed
	}
	q := strings.TrimSpace(query.Get("q"))
	if len(q) > user.MaxUsernameLength || !utf8.ValidString(q) {
		writeError(w, http.StatusBadRequest, "invalid_request", "用户名过滤必须为不超过 128 字节的合法 UTF-8")
		return
	}
	// 状态筛选在服务端执行（原先只有前端当前页过滤），并已进入游标指纹，
	// 翻页途中改变筛选条件会被 assertListCursorBinding 拒绝，避免跨页漏数。
	status := strings.TrimSpace(query.Get("status"))
	switch status {
	case "", "active", "pending", "frozen", "disabled", "closing", "closed", "locked":
	default:
		writeError(w, http.StatusBadRequest, "invalid_request", "状态过滤值不受支持")
		return
	}
	after, afterID, err := decodeListCursor(strings.TrimSpace(query.Get("cursor")))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "cursor 必须为合法分页游标")
		return
	}

	opts := user.ListOptions{
		Limit:    limit,
		Username: q,
		Status:   status,
		After:    after,
		AfterID:  afterID,
	}
	var items []user.Summary
	if allStore, ok := h.store.(UserAllListStore); ok {
		items, err = allStore.ListAllByTenant(r.Context(), claims.TenantID, opts)
	} else {
		items, err = h.store.ListByTenant(r.Context(), claims.TenantID, opts)
	}
	if err != nil {
		if errors.Is(err, user.ErrInvalidArgument) {
			writeError(w, http.StatusBadRequest, "invalid_request", "用户列表查询参数不合法")
			return
		}
		logx.WithContext(r.Context()).Errorf("查询用户列表失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	now := time.Now().UTC()
	presence := map[string]user.Presence{}
	if h.sessions != nil && len(items) > 0 {
		ids := make([]string, 0, len(items))
		for _, item := range items {
			ids = append(ids, item.ID)
		}
		presence, err = h.sessions.Presence(r.Context(), claims.TenantID, ids, now, user.DefaultOnlineWindow)
		if err != nil {
			logx.WithContext(r.Context()).Errorf("查询用户在线状态失败: %v", err)
			presence = map[string]user.Presence{}
		}
	}
	views := make([]userView, 0, len(items))
	for _, item := range items {
		info := presence[item.ID]
		view := userView{
			ID:                  item.ID,
			Username:            item.Username,
			DisplayName:         item.DisplayName,
			Email:               item.Email,
			Status:              item.Status,
			CreatedAt:           item.CreatedAt.UTC().Format(time.RFC3339),
			SubjectType:         item.SubjectType,
			FailedLoginAttempts: item.FailedLoginAttempts,
			LoginLocked:         item.LockedUntil != nil && item.LockedUntil.After(now),
			LastLoginAt:         formatOptionalTime(item.LastLoginAt),
			SecurityEpoch:       item.SecurityEpoch,
			StatusReason:        item.StatusReason,
			Presence:            info,
			Online:              info.Online,
		}
		if item.LockedUntil != nil {
			view.LockedUntil = item.LockedUntil.UTC().Format(time.RFC3339)
		}
		views = append(views, view)
	}
	nextCursor := ""
	if hasMore && len(items) > 0 {
		nextCursor = encodeListCursor(items[len(items)-1].CreatedAt, items[len(items)-1].ID, fp)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, userListResponse{Items: views, Limit: limit, NextCursor: nextCursor})
}

func formatOptionalTime(value *time.Time) string {
	if value == nil {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}
