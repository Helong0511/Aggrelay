package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	chatIDPattern = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z0-9_]{5,32})$`)
	tokenPattern  = regexp.MustCompile(`^[0-9]{5,20}:[A-Za-z0-9_-]{20,128}$`)
)

// officialAPIHost 是 Telegram Bot API 默认主机；其它主机必须由运维显式登记为可信代理。
const officialAPIHost = "api.telegram.org"

// trustedAPIHostsEnv 允许显式声明可信自建代理主机（逗号分隔），仍须通过 SSRF 检查。
const trustedAPIHostsEnv = "AGGRELAY_TELEGRAM_TRUSTED_API_HOSTS"

// redactToken 抹去文本中可能出现的 Bot Token，防止 URL 进入错误信息或追踪日志。
func redactToken(text, token string) string {
	if token == "" {
		return text
	}
	return strings.ReplaceAll(text, token, "***REDACTED***")
}

func trustedAPIHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == officialAPIHost {
		return true
	}
	for _, item := range strings.Split(os.Getenv(trustedAPIHostsEnv), ",") {
		if strings.EqualFold(strings.TrimSpace(item), host) && host != "" {
			return true
		}
	}
	return false
}

func validateSettings(chatID, apiBase, parseMode, threadID string) error {
	if chatID != "" && !chatIDPattern.MatchString(chatID) {
		return ErrInvalidArgument
	}
	if err := validateAPIBase(apiBase); err != nil {
		return err
	}
	switch parseMode {
	case "", "HTML", "Markdown", "MarkdownV2":
	default:
		return ErrInvalidArgument
	}
	if threadID != "" {
		for _, r := range threadID {
			if r < '0' || r > '9' {
				return ErrInvalidArgument
			}
		}
	}
	return nil
}

func validateAPIBase(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return ErrInvalidArgument
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".localhost") {
		return ErrInvalidArgument
	}
	if ip := net.ParseIP(host); ip != nil && blockedIP(ip) {
		return ErrInvalidArgument
	}
	return nil
}

func blockedIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}

func (s *Service) guardRemote(ctx context.Context, apiBase string) error {
	if s.allowLoopback {
		return nil
	}
	u, err := url.Parse(apiBase)
	if err != nil {
		return ErrInvalidArgument
	}
	host := u.Hostname()
	// Bot Token 出现在 URL path 中：默认只送往官方主机，防止 SSRF 白名单过宽
	// 把凭据送到不可信的外部代理或日志采集点。
	if !trustedAPIHost(host) {
		return ErrInvalidArgument
	}
	if ip := net.ParseIP(host); ip != nil {
		if blockedIP(ip) {
			return ErrInvalidArgument
		}
		return nil
	}
	resolver := net.DefaultResolver
	addrs, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		return fmt.Errorf("解析 Telegram 接口地址失败: %w", err)
	}
	if len(addrs) == 0 {
		return fmt.Errorf("Telegram 接口地址无法解析")
	}
	for _, addr := range addrs {
		if blockedIP(addr.IP) {
			return ErrInvalidArgument
		}
	}
	return nil
}

type sendPayload struct {
	ChatID          string `json:"chat_id"`
	Text            string `json:"text"`
	ParseMode       string `json:"parse_mode,omitempty"`
	MessageThreadID string `json:"message_thread_id,omitempty"`
}

func (s *Service) sendText(ctx context.Context, cfg *Settings, token, text string) error {
	if token == "" || strings.TrimSpace(cfg.ChatID) == "" {
		return ErrNotReady
	}
	if err := s.guardRemote(ctx, cfg.APIBase); err != nil {
		return err
	}
	base := strings.TrimRight(cfg.APIBase, "/")
	endpoint := base + "/bot" + token + "/sendMessage"
	body, err := json.Marshal(sendPayload{
		ChatID:          cfg.ChatID,
		Text:            escapeTelegramText(cfg.ParseMode, text),
		ParseMode:       cfg.ParseMode,
		MessageThreadID: cfg.MessageThreadID,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("构造 Telegram 请求失败: %s", redactToken(err.Error(), token))
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("发送 Telegram 消息失败")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Telegram 接口返回 %d", resp.StatusCode)
	}
	var parsed struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(raw, &parsed); err == nil && !parsed.OK {
		if parsed.Description == "" {
			return fmt.Errorf("Telegram 拒绝发送")
		}
		return fmt.Errorf("Telegram 拒绝发送: %s", truncateRunes(parsed.Description, 120))
	}
	return nil
}

func escapeTelegramText(mode, text string) string {
	var special string
	switch mode {
	case "Markdown":
		special = "_*`["
	case "MarkdownV2":
		special = "_*[]()~`>#+-=|{}.!"
	case "HTML":
		replacer := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
		return replacer.Replace(text)
	default:
		return text
	}
	var b strings.Builder
	b.Grow(len(text) + 8)
	for _, r := range text {
		if strings.ContainsRune(special, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

func (s *Service) discoverChatID(ctx context.Context, apiBase, token string) string {
	if token == "" || s.guardRemote(ctx, apiBase) != nil {
		return ""
	}
	base := strings.TrimRight(apiBase, "/")
	endpoint := base + "/bot" + token + "/getUpdates?timeout=0&limit=100"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ""
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ""
	}
	var parsed struct {
		OK     bool             `json:"ok"`
		Result []telegramUpdate `json:"result"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || !parsed.OK {
		return ""
	}
	for i := len(parsed.Result) - 1; i >= 0; i-- {
		item := parsed.Result[i]
		for _, msg := range []*telegramChatMessage{item.Message, item.ChannelPost, item.MyChatMember} {
			if id := chatIDOf(msg); id != "" {
				return id
			}
		}
		if item.CallbackQuery != nil {
			if id := chatIDOf(item.CallbackQuery.Message); id != "" {
				return id
			}
		}
	}
	return ""
}

type telegramChatMessage struct {
	Chat struct {
		ID int64 `json:"id"`
	} `json:"chat"`
}

type telegramUpdate struct {
	Message       *telegramChatMessage `json:"message"`
	ChannelPost   *telegramChatMessage `json:"channel_post"`
	MyChatMember  *telegramChatMessage `json:"my_chat_member"`
	CallbackQuery *struct {
		Message *telegramChatMessage `json:"message"`
	} `json:"callback_query"`
}

func chatIDOf(msg *telegramChatMessage) string {
	if msg == nil || msg.Chat.ID == 0 {
		return ""
	}
	return strconv.FormatInt(msg.Chat.ID, 10)
}

func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
