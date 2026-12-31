package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
)

var (
	// ErrEmptyBody 表示请求体为空，但目标接口要求一个完整的 JSON 值。
	ErrEmptyBody = errors.New("请求体为空")
	// ErrBodyTooLarge 表示请求体超过调用方声明的字节上限。
	ErrBodyTooLarge = errors.New("请求体超过大小上限")
	// ErrTrailingData 表示首个 JSON 值之后仍存在多余内容。
	ErrTrailingData = errors.New("请求体包含多余内容")
	// ErrInvalidJSON 表示请求体不是合法 JSON 或不满足目标结构约束。
	ErrInvalidJSON = errors.New("请求体不是合法 JSON")
)

// DecodeStrict 按「先限体、再严格解析、最后校验尾部」的顺序解码请求体。
//
// 与 json.NewDecoder(r.Body).Decode(dst) 相比，本函数额外提供四项保证：
// 请求体受 maxBytes 限制；未知字段直接报错；空体单独区分；首个 JSON 值之后的
// 任何尾随内容都会被视为错误。后两项对应 Go 官方指出的 v1 Decoder 缺陷，
// 也是 OWASP「安全解析先于字段校验」要求的落地形式。
//
// 返回的哨兵错误 ErrEmptyBody / ErrBodyTooLarge / ErrTrailingData 可供调用方
// 映射为不同的 HTTP 状态码；其余解析错误统一包装 ErrInvalidJSON。
// dst 必须为非 nil 指针，maxBytes 必须大于 0。
// strictJSONEnabled 是 B-03 的灰度开关：false（默认）保持 v1 Decoder 的宽松行为，
// true 时 DecodeBody 走 DecodeStrict（拒绝未知字段、空体与尾随数据）。
// 派生平台可先按端点灰度验证，再整站启用，避免一次性拒绝现网合法请求。
var strictJSONEnabled atomic.Bool

// SetStrictJSONEnabled 切换严格 JSON 解析，供启动装配与测试使用。
func SetStrictJSONEnabled(enabled bool) { strictJSONEnabled.Store(enabled) }

// StrictJSONEnabled 返回当前是否启用严格解析。
func StrictJSONEnabled() bool { return strictJSONEnabled.Load() }

// DecodeBody 是全站统一的 JSON 请求体入口：按灰度开关在宽松/严格解码间切换。
// 关闭时与既有 json.NewDecoder(r.Body).Decode(dst) 行为一致（仅额外限体），
// 开启时额外拒绝未知字段、空体与首个 JSON 值之后的尾随内容。
func DecodeBody(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) error {
	if strictJSONEnabled.Load() {
		return DecodeStrict(w, r, maxBytes, dst)
	}
	if maxBytes < 1 {
		return fmt.Errorf("DecodeBody: maxBytes 必须大于 0，当前为 %d", maxBytes)
	}
	if r.Body == nil {
		return io.EOF
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	return json.NewDecoder(r.Body).Decode(dst)
}

// DecodeStrict 始终以严格模式解码请求体：先按 maxBytes 限体，再拒绝未知字段、
// 空体与尾随内容。与受灰度开关控制的 DecodeBody 不同，本函数不受开关影响，
// 供安全敏感或新增接口直接使用。
func DecodeStrict(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) error {
	if maxBytes < 1 {
		return fmt.Errorf("DecodeStrict: maxBytes 必须大于 0，当前为 %d", maxBytes)
	}
	if dst == nil {
		return errors.New("DecodeStrict: dst 不能为 nil")
	}
	if r.Body == nil {
		return ErrEmptyBody
	}

	// 限体必须在解析之前：schema 校验无法挽救一个已被耗尽资源的解析器。
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return ErrEmptyBody
		}
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			// 保留原始 MaxBytesError，使既有 handler 的 errors.As 仍能映射为 413。
			return fmt.Errorf("%w: %w", ErrBodyTooLarge, err)
		}
		return fmt.Errorf("%w: %v", ErrInvalidJSON, err)
	}

	// Decoder.Decode 默认不拒绝尾部垃圾；再次解码必须得到 io.EOF。
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return ErrTrailingData
		}
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return fmt.Errorf("%w: %w", ErrBodyTooLarge, err)
		}
		return fmt.Errorf("%w: 首个 JSON 值之后存在无法解析的内容: %v", ErrInvalidJSON, err)
	}
	return nil
}
