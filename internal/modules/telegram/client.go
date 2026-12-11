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
	"regexp"
	"strings"
	"time"
)

var (
	chatIDPattern = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z0-9_]{5,32})$`)
	tokenPattern  = regexp.MustCompile(`^[0-9]{5,20}:[A-Za-z0-9_-]{20,128}$`)
)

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
		return err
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
		OK     bool `json:"ok"`
		Result []struct {
			Message *struct {
				Chat struct {
					ID int64 `json:"id"`
				} `json:"chat"`
			} `json:"message"`
			ChannelPost *struct {
				Chat struct {
					ID int64 `json:"id"`
				} `json:"chat"`
			} `json:"channel_post"`
			MyChatMember *struct {
				Chat struct {
					ID int64 `json:"id"`
				} `json:"chat"`
			} `json:"my_chat_member"`
			CallbackQuery *struct {
				Message *struct {
					Chat struct {
						ID int64 `json:"id"`
					} `json:"chat"`
				} `json:"message"`
			} `json:"callback_query"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || !parsed.OK {
		return ""
	}
	for i := len(parsed.Result) - 1; i >= 0; i-- {
		item := parsed.Result[i]
		switch {
		case item.Message != nil && item.Message.Chat.ID != 0:
			return fmt.Sprintf("%d", item.Message.Chat.ID)
		case item.ChannelPost != nil && item.ChannelPost.Chat.ID != 0:
			return fmt.Sprintf("%d", item.ChannelPost.Chat.ID)
		case item.MyChatMember != nil && item.MyChatMember.Chat.ID != 0:
			return fmt.Sprintf("%d", item.MyChatMember.Chat.ID)
		case item.CallbackQuery != nil && item.CallbackQuery.Message != nil && item.CallbackQuery.Message.Chat.ID != 0:
			return fmt.Sprintf("%d", item.CallbackQuery.Message.Chat.ID)
		}
	}
	return ""
}

func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
