// Package storage 的 S3 兼容共享对象存储适配器（S4/C-06）。
//
// 只依赖标准库：AWS Signature V4 签名 + PUT/GET/HEAD/DELETE/COPY + ListObjectsV2。
// 大文件写入先落临时文件（流式计算 SHA-256，不整体载入内存），再以已知长度上传；
// GetObject 返回可 Seek 的读取器，Seek 时重新发起 Range 请求，保持下载断点续传能力。
//
// 边界：已用 httptest 模拟 S3 协议做契约测试，但**未在真实 MinIO / AWS S3 上验证**；
// 生产启用前须在目标对象存储上执行同一套契约用例与分片上传全链路回归。
package storage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// emptyPayloadSHA256 是空内容 SHA-256 的十六进制值，用于无请求体的签名。
const emptyPayloadSHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// ObjectStorageConfig 描述 S3 兼容对象存储连接参数。
// 密钥只应从受控环境文件注入，禁止写入版本库或配置文件模板的示例值。
type ObjectStorageConfig struct {
	Endpoint        string // 必须含 scheme，生产强制 https
	Region          string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	PathStyle       bool   // true: endpoint/bucket/key；false: bucket.endpoint/key
	TempDir         string // 大文件上传临时目录，空则用系统临时目录
	AllowInsecure   bool   // 仅用于本机 httptest，生产必须为 false
}

// ObjectStorage 实现 Storage 以及所有后台任务依赖的扩展接口。
type ObjectStorage struct {
	cfg    ObjectStorageConfig
	client *http.Client
	base   *url.URL
}

// NewObjectStorage 校验配置并构造适配器；不发起网络请求，连通性由启动探活负责。
func NewObjectStorage(cfg ObjectStorageConfig) (*ObjectStorage, error) {
	cfg.Endpoint = strings.TrimSpace(cfg.Endpoint)
	cfg.Bucket = strings.TrimSpace(cfg.Bucket)
	cfg.Region = strings.TrimSpace(cfg.Region)
	if cfg.Endpoint == "" || cfg.Bucket == "" || cfg.Region == "" {
		return nil, errors.New("对象存储 Endpoint/Region/Bucket 均不能为空")
	}
	if cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" {
		return nil, errors.New("对象存储凭据不能为空")
	}
	u, err := url.Parse(cfg.Endpoint)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("对象存储 Endpoint 非法: %q", cfg.Endpoint)
	}
	if u.Scheme != "https" && !cfg.AllowInsecure {
		return nil, errors.New("对象存储 Endpoint 必须使用 https（仅本机测试可显式放开）")
	}
	if !cfg.PathStyle && strings.Contains(u.Host, ".") && !strings.HasPrefix(u.Host, cfg.Bucket+".") {
		// virtual-host 样式在自定义域名下需要 DNS 支持，默认要求显式启用 path-style。
		return nil, errors.New("自定义 Endpoint 必须启用 PathStyle=true，除非已配置 bucket 子域名")
	}
	// Timeout=0 允许大文件流式传输；Dial/握手/响应头超时防止存储端挂死占满连接。
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = 10 * time.Second
	transport.ResponseHeaderTimeout = 30 * time.Second
	transport.ExpectContinueTimeout = 1 * time.Second
	transport.IdleConnTimeout = 90 * time.Second
	return &ObjectStorage{
		cfg:    cfg,
		client: &http.Client{Timeout: 0, Transport: transport},
		base:   u,
	}, nil
}

func (s *ObjectStorage) objectURL(key string, query url.Values) string {
	u := *s.base
	p := strings.TrimRight(u.Path, "/")
	if s.cfg.PathStyle {
		p += "/" + s.cfg.Bucket
	} else {
		u.Host = s.cfg.Bucket + "." + u.Host
	}
	if key != "" {
		p += "/" + escapeKey(key)
	}
	u.Path = p
	if len(query) > 0 {
		u.RawQuery = query.Encode()
	}
	return u.String()
}

// escapeKey 逐段转义对象键，保留斜杠作为路径分隔符。
func escapeKey(key string) string {
	parts := strings.Split(key, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func (s *ObjectStorage) sign(req *http.Request, payloadHash string) {
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	signed := map[string]string{"host": req.URL.Host}
	for name, values := range req.Header {
		lower := strings.ToLower(name)
		if lower == "host" || strings.HasPrefix(lower, "x-amz-") {
			signed[lower] = strings.TrimSpace(values[0])
		}
	}
	names := make([]string, 0, len(signed))
	for name := range signed {
		names = append(names, name)
	}
	sort.Strings(names)
	var canonicalHeaders strings.Builder
	for _, name := range names {
		canonicalHeaders.WriteString(name + ":" + signed[name] + "\n")
	}
	signedHeaders := strings.Join(names, ";")

	canonicalQuery := req.URL.Query().Encode()
	canonicalRequest := strings.Join([]string{
		req.Method,
		req.URL.EscapedPath(),
		canonicalQuery,
		canonicalHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")

	scope := dateStamp + "/" + s.cfg.Region + "/s3/aws4_request"
	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + sha256Hex([]byte(canonicalRequest))
	key := hmacSHA256([]byte("AWS4"+s.cfg.SecretAccessKey), []byte(dateStamp))
	key = hmacSHA256(key, []byte(s.cfg.Region))
	key = hmacSHA256(key, []byte("s3"))
	key = hmacSHA256(key, []byte("aws4_request"))
	signature := hex.EncodeToString(hmacSHA256(key, []byte(stringToSign)))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+s.cfg.AccessKeyID+"/"+scope+
		", SignedHeaders="+signedHeaders+", Signature="+signature)
}

func hmacSHA256(key, data []byte) []byte {
	h := hmac.New(sha256.New, key)
	_, _ = h.Write(data)
	return h.Sum(nil)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (s *ObjectStorage) do(ctx context.Context, method, key string, query url.Values, body io.Reader, payloadHash string, extra http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.objectURL(key, query), body)
	if err != nil {
		return nil, fmt.Errorf("构造对象存储请求失败: %w", err)
	}
	for name, values := range extra {
		for _, value := range values {
			req.Header.Add(name, value)
		}
	}
	s.sign(req, payloadHash)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("对象存储请求失败: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		_ = resp.Body.Close()
		return nil, ErrNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		_ = resp.Body.Close()
		return nil, fmt.Errorf("对象存储返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(detail)))
	}
	return resp, nil
}

// PutObject 流式写入临时文件后以已知长度上传，返回字节数与内容 SHA-256。
func (s *ObjectStorage) PutObject(ctx context.Context, key string, r io.Reader, maxBytes int64) (int64, string, error) {
	if r == nil || maxBytes < 1 {
		return 0, "", errors.New("对象内容不能为空且上限必须为正数")
	}
	if !validKey(key) {
		return 0, "", fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	tmp, err := os.CreateTemp(s.cfg.TempDir, ".object-upload-*")
	if err != nil {
		return 0, "", fmt.Errorf("创建对象上传临时文件失败: %w", err)
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(r, maxBytes+1))
	if err != nil {
		return 0, "", fmt.Errorf("缓冲对象内容失败: %w", err)
	}
	if written > maxBytes {
		return 0, "", fmt.Errorf("%w: 上限 %d 字节（共享存储）", ErrTooLarge, maxBytes)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return 0, "", fmt.Errorf("回绕临时文件失败: %w", err)
	}
	digest := hex.EncodeToString(hasher.Sum(nil))
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, s.objectURL(key, nil), tmp)
	if err != nil {
		return 0, "", err
	}
	req.ContentLength = written
	req.Header.Set("Content-Type", "application/octet-stream")
	// do() 会重新构造请求，这里直接走签名发送，保留 ContentLength。
	s.sign(req, digest)
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("上传对象失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return 0, "", fmt.Errorf("上传对象返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(detail)))
	}
	return written, digest, nil
}

// rangeReadSeekCloser 通过 Range 请求实现 io.ReadSeekCloser，供下载断点续传使用。
type rangeReadSeekCloser struct {
	store  *ObjectStorage
	ctx    context.Context
	key    string
	size   int64
	offset int64
	body   io.ReadCloser
}

func (r *rangeReadSeekCloser) Read(p []byte) (int, error) {
	if r.body == nil {
		if r.offset >= r.size {
			return 0, io.EOF
		}
		header := make(http.Header)
		header.Set("Range", fmt.Sprintf("bytes=%d-", r.offset))
		resp, err := r.store.do(r.ctx, http.MethodGet, r.key, nil, nil, emptyPayloadSHA256, header)
		if err != nil {
			return 0, err
		}
		r.body = resp.Body
	}
	n, err := r.body.Read(p)
	r.offset += int64(n)
	return n, err
}

func (r *rangeReadSeekCloser) Seek(offset int64, whence int) (int64, error) {
	var target int64
	switch whence {
	case io.SeekStart:
		target = offset
	case io.SeekCurrent:
		target = r.offset + offset
	case io.SeekEnd:
		target = r.size + offset
	default:
		return 0, errors.New("无效的 Seek 起点")
	}
	if target < 0 || target > r.size {
		return 0, errors.New("Seek 超出对象范围")
	}
	if target != r.offset && r.body != nil {
		_ = r.body.Close()
		r.body = nil
	}
	r.offset = target
	return target, nil
}

func (r *rangeReadSeekCloser) Close() error {
	if r.body != nil {
		err := r.body.Close()
		r.body = nil
		return err
	}
	return nil
}

// GetObject 先取对象大小，再返回支持 Seek 的流。
func (s *ObjectStorage) GetObject(ctx context.Context, key string) (io.ReadSeekCloser, int64, error) {
	size, err := s.HeadObject(ctx, key)
	if err != nil {
		return nil, 0, err
	}
	return &rangeReadSeekCloser{store: s, ctx: ctx, key: key, size: size}, size, nil
}

// HeadObject 返回对象大小。
func (s *ObjectStorage) HeadObject(ctx context.Context, key string) (int64, error) {
	if !validKey(key) {
		return 0, fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	resp, err := s.do(ctx, http.MethodHead, key, nil, nil, emptyPayloadSHA256, nil)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	length := resp.Header.Get("Content-Length")
	size, err := strconv.ParseInt(length, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("对象大小响应非法: %q", length)
	}
	return size, nil
}

// DeleteObject 删除对象；对象已不存在按 ErrNotFound 返回（与本地实现一致）。
func (s *ObjectStorage) DeleteObject(ctx context.Context, key string) error {
	if !validKey(key) {
		return fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	resp, err := s.do(ctx, http.MethodDelete, key, nil, nil, emptyPayloadSHA256, nil)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// MoveObject 通过服务端 COPY 再删除源对象实现原子改名语义。
func (s *ObjectStorage) MoveObject(ctx context.Context, srcKey, dstKey string) error {
	if !validKey(srcKey) || !validKey(dstKey) {
		return ErrInvalidKey
	}
	header := make(http.Header)
	header.Set("X-Amz-Copy-Source", "/"+s.cfg.Bucket+"/"+escapeKey(srcKey))
	resp, err := s.do(ctx, http.MethodPut, dstKey, nil, nil, emptyPayloadSHA256, header)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return s.DeleteObject(ctx, srcKey)
}

type listResult struct {
	Contents       []listEntry `xml:"Contents"`
	CommonPrefixes []struct {
		Prefix string `xml:"Prefix"`
	} `xml:"CommonPrefixes"`
	IsTruncated bool   `xml:"IsTruncated"`
	NextToken   string `xml:"NextContinuationToken"`
}

type listEntry struct {
	Key          string    `xml:"Key"`
	LastModified time.Time `xml:"LastModified"`
	Size         int64     `xml:"Size"`
}

func (s *ObjectStorage) list(ctx context.Context, prefix string) ([]listEntry, error) {
	var entries []listEntry
	token := ""
	for {
		query := url.Values{}
		query.Set("list-type", "2")
		if prefix != "" {
			query.Set("prefix", prefix)
		}
		if token != "" {
			query.Set("continuation-token", token)
		}
		resp, err := s.do(ctx, http.MethodGet, "", query, nil, emptyPayloadSHA256, nil)
		if err != nil {
			return nil, err
		}
		var result listResult
		err = xml.NewDecoder(resp.Body).Decode(&result)
		_ = resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("解析 ListObjectsV2 响应失败: %w", err)
		}
		entries = append(entries, result.Contents...)
		if !result.IsTruncated || result.NextToken == "" || result.NextToken == token {
			break
		}
		token = result.NextToken
	}
	return entries, nil
}

func (s *ObjectStorage) deleteKeys(ctx context.Context, keys []string) (int, error) {
	removed := 0
	var errs []error
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return removed, err
		}
		if err := s.DeleteObject(ctx, key); err != nil && !errors.Is(err, ErrNotFound) {
			errs = append(errs, fmt.Errorf("删除 %s 失败: %w", key, err))
			continue
		}
		removed++
	}
	return removed, errors.Join(errs...)
}

// RemoveChunks 删除单个上传会话的全部分片对象。
func (s *ObjectStorage) RemoveChunks(ctx context.Context, tenantID, uploadID string) error {
	prefix := tenantID + "/" + chunksDirName + "/" + uploadID + "/"
	entries, err := s.list(ctx, prefix)
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(entries))
	for _, entry := range entries {
		keys = append(keys, entry.Key)
	}
	_, err = s.deleteKeys(ctx, keys)
	return err
}

// WalkObjects 遍历正式对象，跳过 staging / chunks / 点开头临时对象，语义与本地实现一致。
func (s *ObjectStorage) WalkObjects(ctx context.Context, fn func(key string, modTime time.Time) error) error {
	if fn == nil {
		return errors.New("对象回调不能为空")
	}
	entries, err := s.list(ctx, "")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		parts := strings.Split(entry.Key, "/")
		if len(parts) != 3 || parts[1] == stagingDirName || parts[1] == chunksDirName ||
			strings.HasPrefix(parts[2], ".") {
			continue
		}
		if !validKey(entry.Key) {
			continue
		}
		if err := fn(entry.Key, entry.LastModified); err != nil {
			return err
		}
	}
	return nil
}

// PruneStaging 删除超过保留期的 staging 残留对象。
func (s *ObjectStorage) PruneStaging(ctx context.Context, olderThan time.Time) (int, error) {
	if olderThan.IsZero() {
		return 0, errors.New("清理截止时间不能为空")
	}
	entries, err := s.list(ctx, "")
	if err != nil {
		return 0, err
	}
	var stale []string
	for _, entry := range entries {
		parts := strings.Split(entry.Key, "/")
		if len(parts) < 3 || parts[1] != stagingDirName || entry.LastModified.After(olderThan) {
			continue
		}
		stale = append(stale, entry.Key)
	}
	return s.deleteKeys(ctx, stale)
}
