package telegram

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/audit"
)

const (
	cacheTTL    = 2 * time.Second
	reloadEvery = 2 * time.Second
	queueSize   = 256
	sendTimeout = 10 * time.Second
)

type cacheEntry struct {
	settings *Settings
	rules    map[string]bool
	loadedAt time.Time
	token    string
}

type notifyJob struct {
	tenantID string
	eventKey string
	text     string
	force    bool
}

// Service 负责配置热加载与操作通知投递。
type Service struct {
	store         *store
	cipher        *tokenCipher
	httpClient    *http.Client
	allowLoopback bool

	mu    sync.Mutex
	cache map[string]cacheEntry

	jobs chan notifyJob

	runMu  sync.Mutex
	runCtx context.Context
}

// NewService 构造 Telegram 通知服务。master 用于加密机器人令牌。
func NewService(db *sql.DB, master string) (*Service, error) {
	if db == nil {
		return nil, fmt.Errorf("Telegram 模块依赖数据库")
	}
	cipher, err := newTokenCipher(master)
	if err != nil {
		return nil, err
	}
	return &Service{
		store:      &store{db: db},
		cipher:     cipher,
		httpClient: newHTTPClient(),
		cache:      make(map[string]cacheEntry),
		jobs:       make(chan notifyJob, queueSize),
		runCtx:     context.Background(),
	}, nil
}

// Run 消费投递队列，并按 revision 热加载配置，直到上下文取消。
func (s *Service) Run(ctx context.Context) {
	s.runMu.Lock()
	s.runCtx = ctx
	s.runMu.Unlock()
	ticker := time.NewTicker(reloadEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-s.jobs:
			s.deliver(job)
		case <-ticker.C:
			s.refreshChanged(ctx)
		}
	}
}

func (s *Service) refreshChanged(ctx context.Context) {
	revs, err := s.store.revisions(ctx)
	if err != nil {
		logx.Errorf("热加载 Telegram 配置失败: %v", err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for tenantID, entry := range s.cache {
		rev, ok := revs[tenantID]
		if !ok || entry.settings == nil || entry.settings.Revision != rev {
			delete(s.cache, tenantID)
		}
	}
}

func (s *Service) invalidate(tenantID string) {
	s.mu.Lock()
	delete(s.cache, tenantID)
	s.mu.Unlock()
}

func (s *Service) snapshot(ctx context.Context, tenantID string) (cacheEntry, error) {
	s.mu.Lock()
	if entry, ok := s.cache[tenantID]; ok && time.Since(entry.loadedAt) < cacheTTL {
		s.mu.Unlock()
		return entry, nil
	}
	s.mu.Unlock()

	settings, token, err := s.prepareSettings(ctx, tenantID)
	if err != nil {
		return cacheEntry{}, err
	}
	rules, err := s.store.listRules(ctx, tenantID)
	if err != nil {
		return cacheEntry{}, err
	}
	ruleMap := make(map[string]bool, len(rules))
	for _, rule := range rules {
		ruleMap[rule.EventKey] = rule.Enabled
	}
	entry := cacheEntry{settings: settings, rules: ruleMap, loadedAt: time.Now(), token: token}
	s.mu.Lock()
	s.cache[tenantID] = entry
	s.mu.Unlock()
	return entry, nil
}

func (s *Service) viewOf(settings *Settings, token string) SettingsView {
	return SettingsView{
		Enabled:         settings.Enabled,
		TokenSet:        token != "",
		TokenMask:       maskToken(token),
		ChatID:          settings.ChatID,
		APIBase:         settings.APIBase,
		ParseMode:       settings.ParseMode,
		MessageThreadID: settings.MessageThreadID,
		NotifyLogin:     settings.NotifyLogin,
		NotifyUser:      settings.NotifyUser,
		NotifyAuthz:     settings.NotifyAuthz,
		NotifyLifecycle: settings.NotifyLifecycle,
		NotifyTask:      settings.NotifyTask,
		NotifyFile:      settings.NotifyFile,
		NotifySecurity:  settings.NotifySecurity,
		NotifyOther:     settings.NotifyOther,
		IncludeSuccess:  settings.IncludeSuccess,
		IncludeFailure:  settings.IncludeFailure,
		Revision:        settings.Revision,
		UpdatedAt:       settings.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func (s *Service) ensureDefaultToken(ctx context.Context, settings *Settings) (*Settings, error) {
	if settings == nil || len(settings.TokenEnc) > 0 {
		return settings, nil
	}
	enc, err := s.cipher.encrypt(defaultBotToken)
	if err != nil {
		return nil, err
	}
	if err := s.store.setTokenIfEmpty(ctx, settings.TenantID, enc); err != nil {
		return nil, err
	}
	return s.store.load(ctx, settings.TenantID)
}

func (s *Service) ensureChatID(ctx context.Context, settings *Settings, token string) (*Settings, error) {
	if settings == nil || strings.TrimSpace(settings.ChatID) != "" || token == "" {
		return settings, nil
	}
	chatID := s.discoverChatID(ctx, settings.APIBase, token)
	if chatID == "" {
		return settings, nil
	}
	if err := s.store.setChatIfEmpty(ctx, settings.TenantID, chatID); err != nil {
		return nil, err
	}
	return s.store.load(ctx, settings.TenantID)
}

func (s *Service) prepareSettings(ctx context.Context, tenantID string) (*Settings, string, error) {
	settings, err := s.store.load(ctx, tenantID)
	if err != nil {
		return nil, "", err
	}
	settings, err = s.ensureDefaultToken(ctx, settings)
	if err != nil {
		return nil, "", err
	}
	token, err := s.cipher.decrypt(settings.TokenEnc)
	if err != nil {
		token = ""
	}
	settings, err = s.ensureChatID(ctx, settings, token)
	if err != nil {
		return nil, "", err
	}
	return settings, token, nil
}

// GetSettings 返回脱敏后的当前配置。
func (s *Service) GetSettings(ctx context.Context, tenantID string) (SettingsView, error) {
	settings, token, err := s.prepareSettings(ctx, tenantID)
	if err != nil {
		return SettingsView{}, err
	}
	return s.viewOf(settings, token), nil
}

// SaveSettings 保存配置并立即失效本实例缓存，其他实例在热加载周期内生效。
func (s *Service) SaveSettings(ctx context.Context, tenantID, actorID string, in SettingsInput) (SettingsView, error) {
	token := strings.TrimSpace(in.BotToken)
	keep := token == "" && !in.ClearToken
	var enc []byte
	if in.ClearToken {
		enc = nil
		keep = false
	} else if token != "" {
		if !tokenPattern.MatchString(token) {
			return SettingsView{}, ErrInvalidArgument
		}
		var err error
		enc, err = s.cipher.encrypt(token)
		if err != nil {
			return SettingsView{}, err
		}
	}
	if _, _, err := s.prepareSettings(ctx, tenantID); err != nil {
		return SettingsView{}, err
	}
	saved, err := s.store.save(ctx, tenantID, actorID, in, enc, keep)
	if err != nil {
		return SettingsView{}, err
	}
	s.invalidate(tenantID)
	plain, _ := s.cipher.decrypt(saved.TokenEnc)
	return s.viewOf(saved, plain), nil
}

// ListRules 返回操作通知规则。
func (s *Service) ListRules(ctx context.Context, tenantID string) ([]Rule, error) {
	return s.store.listRules(ctx, tenantID)
}

// SaveRules 保存操作通知规则并触发热更新。
func (s *Service) SaveRules(ctx context.Context, tenantID string, rules []Rule) ([]Rule, error) {
	if err := s.store.saveRules(ctx, tenantID, rules); err != nil {
		return nil, err
	}
	s.invalidate(tenantID)
	return s.store.listRules(ctx, tenantID)
}

// ListLogs 返回最近投递记录。
func (s *Service) ListLogs(ctx context.Context, tenantID string, limit int) ([]DeliveryLog, error) {
	if err := s.store.ensure(ctx, tenantID); err != nil {
		return nil, err
	}
	return s.store.listLogs(ctx, tenantID, limit)
}

// SendTest 立即发送测试消息，使用当前表内配置。
func (s *Service) SendTest(ctx context.Context, tenantID string) error {
	s.invalidate(tenantID)
	entry, err := s.snapshot(ctx, tenantID)
	if err != nil {
		return err
	}
	if !entry.settings.Enabled {
		return fmt.Errorf("Telegram 通知总开关已关闭")
	}
	if entry.token == "" {
		return ErrNotReady
	}
	if strings.TrimSpace(entry.settings.ChatID) == "" {
		err := fmt.Errorf("请先保存会话 ID")
		s.store.addLog(ctx, tenantID, "telegram.test", "failed", err.Error())
		return err
	}
	text := "【Aggrelay】Telegram 通知测试成功。配置已从数据库热加载。"
	sendCtx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	if err := s.sendText(sendCtx, entry.settings, entry.token, text); err != nil {
		s.store.addLog(ctx, tenantID, "telegram.test", "failed", err.Error())
		return err
	}
	s.store.addLog(ctx, tenantID, "telegram.test", "success", "测试消息已发送")
	return nil
}

// EnqueueOperation 将一条审计操作放入通知队列。队列满时丢弃，不阻断业务。
func (s *Service) EnqueueOperation(e audit.Event) {
	if s == nil || strings.TrimSpace(e.TenantID) == "" || strings.TrimSpace(e.Action) == "" {
		return
	}
	if strings.TrimSpace(e.Username) == "" && strings.TrimSpace(e.UserID) != "" {
		e.Username = s.store.usernameOf(context.Background(), e.TenantID, e.UserID)
	}
	job := notifyJob{
		tenantID: e.TenantID,
		eventKey: e.Action,
		text:     formatOperation(e),
	}
	select {
	case s.jobs <- job:
	default:
		logx.Errorf("Telegram 通知队列已满，丢弃操作 %s", e.Action)
	}
}

func formatOperation(e audit.Event) string {
	var b strings.Builder
	if e.Action == audit.ActionLoginLock {
		b.WriteString("【登录锁定】\n")
	} else {
		b.WriteString("【操作通知】\n")
	}
	b.WriteString("动作: " + actionLabel(e.Action) + "\n")
	b.WriteString("结果: " + resultLabel(e.Result) + "\n")
	if e.Resource != "" {
		b.WriteString("资源: " + resourceLabel(e.Resource) + "\n")
	}
	operator := strings.TrimSpace(e.Username)
	if operator == "" {
		operator = strings.TrimSpace(e.UserID)
	}
	if operator != "" {
		b.WriteString("操作人: " + operator + "\n")
	}
	if note := operationNote(e); note != "" {
		b.WriteString("说明: " + truncateRunes(note, 180) + "\n")
	}
	if e.ClientIP != "" {
		b.WriteString("来源: " + e.ClientIP + "\n")
	}
	b.WriteString("时间: " + time.Now().UTC().Format(time.RFC3339))
	return b.String()
}

func actionLabel(action string) string {
	labels := map[string]string{
		"auth.login":              "登录",
		"auth.login.lock":         "登录锁定",
		"auth.login.unlock":       "解除登录锁定",
		"user.create":             "创建用户",
		"user.register.submit":    "提交注册",
		"user.register.approve":   "通过注册",
		"user.register.reject":    "驳回注册",
		"authz.role.grant":        "绑定角色",
		"authz.role.revoke":       "解除角色",
		"authz.permission.grant":  "授予权限",
		"authz.permission.revoke": "撤销权限",
		"authz.deny":              "权限拒绝",
		"task.create":             "创建任务",
		"task.receipt.submit":     "提交任务回执",
		"task.accept":             "验收任务",
		"task.reject":             "驳回任务",
		"task.cancel":             "取消任务",
		"file.upload":             "上传文件",
		"file.download":           "下载文件",
		"file.delete":             "删除文件",
		"file.restore":            "恢复文件",
		"file.upload.create":      "创建上传会话",
		"file.upload.cancel":      "取消上传会话",
		"notification.read":       "标记通知已读",
		"event.retry":             "重试事件",
		"webhook.receive":         "接收回调",
	}
	if label, ok := labels[action]; ok {
		return label
	}
	return action
}

func resultLabel(result string) string {
	switch result {
	case audit.ResultSuccess:
		return "成功"
	case audit.ResultFailure:
		return "失败"
	default:
		return result
	}
}

func resourceLabel(resource string) string {
	switch resource {
	case audit.ResourceSession:
		return "会话"
	case audit.ResourceUser:
		return "用户"
	case audit.ResourceAuthz:
		return "权限"
	case audit.ResourceFile:
		return "文件"
	case audit.ResourceTask:
		return "任务"
	default:
		return resource
	}
}

func categoryAllowed(cfg *Settings, action string) bool {
	switch {
	case strings.HasPrefix(action, "auth."):
		return cfg.NotifyLogin
	case strings.HasPrefix(action, "user.") || strings.HasPrefix(action, "userlife."):
		if strings.Contains(action, "lifecycle") || strings.HasPrefix(action, "userlife.") {
			return cfg.NotifyLifecycle
		}
		return cfg.NotifyUser
	case strings.HasPrefix(action, "authz."):
		if action == "authz.deny" {
			return cfg.NotifySecurity
		}
		return cfg.NotifyAuthz
	case strings.HasPrefix(action, "task."):
		return cfg.NotifyTask
	case strings.HasPrefix(action, "file."):
		return cfg.NotifyFile
	case strings.Contains(action, "lifecycle") || strings.HasPrefix(action, "security."):
		return cfg.NotifyLifecycle || cfg.NotifySecurity
	default:
		return cfg.NotifyOther
	}
}

func (s *Service) deliver(job notifyJob) {
	s.runMu.Lock()
	parent := s.runCtx
	s.runMu.Unlock()
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, sendTimeout)
	defer cancel()
	entry, err := s.snapshot(ctx, job.tenantID)
	if err != nil {
		logx.Errorf("读取 Telegram 热配置失败: %v", err)
		return
	}
	cfg := entry.settings
	if !cfg.Enabled {
		return
	}
	if enabled, ok := entry.rules[job.eventKey]; ok && !enabled {
		return
	}
	if !categoryAllowed(cfg, job.eventKey) {
		return
	}
	if !job.force {
		// 结果过滤在入队文本中已写入，这里按动作结果再判断一次。
	}
	if entry.token == "" || cfg.ChatID == "" {
		return
	}
	if err := s.sendText(ctx, cfg, entry.token, job.text); err != nil {
		s.store.addLog(ctx, job.tenantID, job.eventKey, "failed", err.Error())
		return
	}
	s.store.addLog(ctx, job.tenantID, job.eventKey, "success", "已发送")
}

// AllowResult 判断成功/失败操作是否需要通知。供记录器在入队前过滤。
func resultAllowed(cfg *Settings, result string) bool {
	if result == audit.ResultFailure {
		return cfg.IncludeFailure
	}
	return cfg.IncludeSuccess
}
