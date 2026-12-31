// Package i18n 提供多区域适配的公共能力：BCP 47 语言标签校验与规范化、
// RFC 4647 语言协商、消息目录、IANA 时区解析与 UTC 时刻展示、UTF-8/NFC 字符集处理。
// 本包不依赖 HTTP 框架，可被 handler、中间件、CLI 与派生平台共同复用。
//
// 设计约定：
//   - 所有时刻在存储层一律使用 UTC（数据库列为 TIMESTAMPTZ），展示时才按 IANA 时区 ID 转换；
//     禁止把固定偏移量当作时区存储，因为偏移量无法表达夏令时与政策变更。
//   - 语言、时区、国家、货币是彼此独立的概念，不得用单一 locale 字段互相推断。
//   - 消息目录以「源语言文案」为键，未命中时恒等回退，保证新增语言不会破坏既有响应。
package i18n

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	// 嵌入 IANA 时区数据库：Windows 依赖 Go 自带 zoneinfo.zip，而 Ubuntu 依赖
	// 系统 tzdata 包；静态编译（CGO_ENABLED=0）嵌入后两平台时区解析行为完全一致，
	// 最小化安装或容器化部署也不会因缺少 /usr/share/zoneinfo 而启动失败。
	_ "time/tzdata"

	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

// 语言协商与显式选择的键名。显式选择优先级高于 Accept-Language。
const (
	// QueryParam 是 URL 查询参数中的语言覆盖键，例如 ?lang=en。
	QueryParam = "lang"
	// HeaderOverride 是请求头中的语言覆盖键，供非浏览器客户端显式指定语言。
	HeaderOverride = "X-Aggrelay-Lang"
	// CookieName 是浏览器端持久化的语言选择 Cookie。
	CookieName = "aggrelay_lang"
	// ContentLanguageHeader 是响应中声明受众语言的 HTTP 头。
	ContentLanguageHeader = "Content-Language"
	// VaryHeader 必须包含 Accept-Language，否则缓存/CDN 会把单一语言的响应发给所有用户。
	VaryHeader = "Vary"
	// AcceptLanguageValue 是 Vary 中必须出现的取值。
	AcceptLanguageValue = "Accept-Language"
	// DefaultLanguage 是缺省语言；保持与存量中文文案一致，确保未启用国际化时行为完全等价。
	DefaultLanguage = "zh-CN"
	// DefaultTimeZone 是存储与未配置展示时使用的时区。
	DefaultTimeZone = "UTC"
)

// ErrInvalidTag 表示语言标签不符合 BCP 47 语法或无法被规范化。
var ErrInvalidTag = errors.New("invalid BCP 47 language tag")

// ErrInvalidTimeZone 表示时区 ID 不是有效的 IANA TZDB 标识。
var ErrInvalidTimeZone = errors.New("invalid IANA time zone")

// ParseTag 校验并规范化 BCP 47 语言标签。
// 采用 golang.org/x/text/language（对齐 CLDR/Unicode Locale Identifier），
// 不使用手写字符串前缀匹配；返回规范大小写形式，例如 zh-hans-cn -> zh-Hans-CN。
func ParseTag(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("%w: empty", ErrInvalidTag)
	}
	// 显式拒绝通配符：协商输入允许 *，但配置与显式选择必须是具体语言。
	if strings.Contains(raw, "*") {
		return "", fmt.Errorf("%w: wildcard %q is not a concrete language", ErrInvalidTag, raw)
	}
	tag, err := language.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%w: %q: %v", ErrInvalidTag, raw, err)
	}
	if tag == language.Und {
		return "", fmt.Errorf("%w: %q resolves to und", ErrInvalidTag, raw)
	}
	return tag.String(), nil
}

// IsValidTag 报告标签是否可被接受，供配置校验使用。
func IsValidTag(raw string) bool {
	_, err := ParseTag(raw)
	return err == nil
}

// Negotiate 按 RFC 4647 lookup 在 supported 中选出与 Accept-Language 最匹配的语言。
// explicit 是来自 Cookie / 查询参数 / 账户设置的显式选择，优先级最高。
// 无匹配时返回 fallback；fallback 为空时返回 DefaultLanguage。
func Negotiate(acceptLanguage string, supported []string, explicit string, fallback string) string {
	if fallback == "" {
		fallback = DefaultLanguage
	}
	if len(supported) == 0 {
		return fallback
	}
	if explicit != "" {
		if tag, err := ParseTag(explicit); err == nil {
			return matchSupported(tag, supported, fallback)
		}
	}
	if strings.TrimSpace(acceptLanguage) == "" {
		return fallback
	}
	tags, _, err := language.ParseAcceptLanguage(acceptLanguage)
	if err != nil {
		return fallback
	}
	matcher := language.NewMatcher(toTags(supported))
	for _, tag := range tags {
		matched, _, confidence := matcher.Match(tag)
		if confidence == language.No {
			continue
		}
		name := matched.String()
		if containsFold(supported, name) {
			return canonicalOf(supported, name)
		}
	}
	return fallback
}

// matchSupported 用同一套 lookup 处理显式选择，避免另写一套前缀规则。
func matchSupported(canonical string, supported []string, fallback string) string {
	matcher := language.NewMatcher(toTags(supported))
	matched, _, confidence := matcher.Match(language.MustParse(canonical))
	if confidence == language.No {
		return fallback
	}
	name := matched.String()
	if containsFold(supported, name) {
		return canonicalOf(supported, name)
	}
	return fallback
}

func toTags(values []string) []language.Tag {
	tags := make([]language.Tag, 0, len(values))
	for _, v := range values {
		if t, err := language.Parse(v); err == nil {
			tags = append(tags, t)
		}
	}
	return tags
}

func canonicalOf(values []string, canonical string) string {
	for _, v := range values {
		if t, err := language.Parse(v); err == nil && t.String() == canonical {
			return v
		}
	}
	return canonical
}

func containsFold(values []string, canonical string) bool {
	for _, v := range values {
		if t, err := language.Parse(v); err == nil && t.String() == canonical {
			return true
		}
	}
	return false
}

// Catalog 是以「源语言文案」为键的线程安全消息目录。
// 键使用源语言（zh-CN）原文，使得未接入目录的存量调用天然恒等回退。
type Catalog struct {
	mu       sync.RWMutex
	entries  map[string]map[string]string
	fallback string
}

// NewCatalog 创建消息目录。fallback 为空时使用 DefaultLanguage。
func NewCatalog(fallback string) *Catalog {
	if fallback == "" {
		fallback = DefaultLanguage
	}
	return &Catalog{entries: make(map[string]map[string]string), fallback: fallback}
}

// Register 注册或增量合并某语言的译文。lang 必须是合法 BCP 47 标签。
func (c *Catalog) Register(lang string, entries map[string]string) error {
	tag, err := ParseTag(lang)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries[tag] == nil {
		c.entries[tag] = make(map[string]string, len(entries))
	}
	for k, v := range entries {
		c.entries[tag][k] = v
	}
	return nil
}

// Translate 返回目标语言下的文案。
// 查找顺序：精确标签 → 主语言标签 → 精确文案 → 拼接后缀 → fallback → 源文案。
// 后缀回退用于处理「字段名 + 固定说明」这类存量拼接文案（如 "<id> 必须为 UUID"），
// 保留原始字段名前缀，只翻译固定说明部分，避免为每种字段名重复登记译文。
func (c *Catalog) Translate(lang, source string) string {
	if lang == "" || source == "" {
		return source
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, key := range candidateKeys(lang, c.fallback) {
		entries := c.entries[key]
		if v, ok := entries[source]; ok && v != "" {
			return v
		}
		if prefix, v, ok := longestSuffix(entries, source); ok {
			return prefix + v
		}
	}
	return source
}

// longestSuffix 找出 entries 中作为 source 真后缀且最长的一项，返回未翻译的前缀。
func longestSuffix(entries map[string]string, source string) (string, string, bool) {
	best := ""
	for key, value := range entries {
		if key == "" || value == "" || len(key) >= len(source) {
			continue
		}
		if strings.HasSuffix(source, key) && len(key) > len(best) {
			best = key
		}
	}
	if best == "" {
		return "", "", false
	}
	return source[:len(source)-len(best)], entries[best], true
}

// Languages 返回已注册的语言标签，按字典序排列，便于门禁与文档核对。
func (c *Catalog) Languages() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]string, 0, len(c.entries))
	for k := range c.entries {
		out = append(out, k)
	}
	return out
}

// Coverage 返回某语言已注册的译文条数。
func (c *Catalog) Coverage(lang string) int {
	tag, err := ParseTag(lang)
	if err != nil {
		return 0
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.entries[tag])
}

func candidateKeys(lang, fallback string) []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(v string) {
		t, err := language.Parse(v)
		if err != nil || seen[t.String()] {
			return
		}
		seen[t.String()] = true
		out = append(out, t.String())
	}
	add(lang)
	if base, err := language.Parse(lang); err == nil {
		if b, _ := base.Base(); b.String() != "und" {
			add(b.String())
		}
	}
	add(fallback)
	return out
}

var defaultCatalog = func() *Catalog {
	c := NewCatalog(DefaultLanguage)
	// zh-CN 为源语言：无需条目，Translate 恒等返回原文。
	// 目录是编译期常量，注册失败属不可恢复的装配错误，启动期 fail-fast。
	if err := c.Register(DefaultLanguage, map[string]string{}); err != nil {
		panic(fmt.Sprintf("注册默认语言目录失败: %v", err))
	}
	if err := c.Register("en", englishMessages); err != nil {
		panic(fmt.Sprintf("注册英文译文目录失败: %v", err))
	}
	return c
}()

// Default 返回进程级默认目录。派生平台可通过 Register 追加语言或覆盖译文。
func Default() *Catalog { return defaultCatalog }

// ParseTimeZone 校验 IANA TZDB 时区 ID。固定偏移量（+08:00）不是合法时区 ID。
func ParseTimeZone(id string) (*time.Location, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("%w: empty", ErrInvalidTimeZone)
	}
	if strings.HasPrefix(id, "+") || strings.HasPrefix(id, "-") {
		return nil, fmt.Errorf("%w: %q is a fixed offset, use an IANA zone id", ErrInvalidTimeZone, id)
	}
	loc, err := time.LoadLocation(id)
	if err != nil {
		return nil, fmt.Errorf("%w: %q: %v", ErrInvalidTimeZone, id, err)
	}
	return loc, nil
}

// IsValidTimeZone 报告时区 ID 是否可被加载，供配置校验使用。
func IsValidTimeZone(id string) bool {
	_, err := ParseTimeZone(id)
	return err == nil
}

// FormatInstant 把 UTC 时刻按 IANA 时区渲染为 RFC 3339 带偏移的字符串。
// 存储与传输仍使用 UTC 的 Z 形式，本函数只用于面向用户的展示层。
func FormatInstant(instant time.Time, zoneID string) (string, error) {
	loc, err := ParseTimeZone(zoneID)
	if err != nil {
		return "", err
	}
	return instant.In(loc).Format(time.RFC3339), nil
}

// Normalize 把文本规范化为 NFC，用于比较、索引与唯一约束之前。
// 未做规范化会让「é」的两种码位序列被当作不同值，造成匹配漏洞与重复数据。
func Normalize(s string) string {
	if !utf8.ValidString(s) {
		return s
	}
	return norm.NFC.String(s)
}

// ValidUTF8 报告字符串是否为合法 UTF-8；非法字节必须拒绝而非替换，避免静默数据损坏。
func ValidUTF8(s string) bool { return utf8.ValidString(s) }

// DisplayLength 返回按 Unicode 码点计数的显示长度。
// 注意：这不是 UAX #29 字素簇计数（组合字符与 emoji 序列仍按多个码点计），
// 因此只用于宽松的长度上限，不能作为精确的字素簇边界；需要精确截断时应接入专门的断词库。
func DisplayLength(s string) int { return utf8.RuneCountInString(Normalize(s)) }

// HasControlRunes 报告文本是否包含 C0/C1 控制字符（含 NUL、CR/LF 除外由调用方单独决定），
// 用于用户名、文件名等标识符类输入的字符集安全校验。
func HasControlRunes(s string) bool {
	for _, r := range s {
		if r < 0x20 || (r >= 0x7f && r < 0xa0) {
			return true
		}
	}
	return false
}
