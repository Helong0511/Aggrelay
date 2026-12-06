package storage

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeS3 用内存 map 实现契约测试所需的最小 S3 语义，并校验每个请求的 SigV4 头。
type fakeS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	modTime map[string]time.Time
	server  *httptest.Server
	puts    int
	deletes int
	copies  int
	ranges  []string
}

func newFakeS3(t *testing.T) *fakeS3 {
	t.Helper()
	f := &fakeS3{objects: map[string][]byte{}, modTime: map[string]time.Time{}}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); !strings.HasPrefix(got, "AWS4-HMAC-SHA256 Credential=") {
			t.Errorf("请求缺少 SigV4 Authorization: %s %s", r.Method, r.URL)
		}
		if r.Header.Get("X-Amz-Date") == "" || r.Header.Get("X-Amz-Content-Sha256") == "" {
			t.Errorf("请求缺少签名必需头: %s %s", r.Method, r.URL)
		}
		key := strings.TrimPrefix(r.URL.Path, "/test-bucket/")
		f.mu.Lock()
		defer f.mu.Unlock()

		if r.URL.Query().Get("list-type") == "2" {
			f.writeList(w, r.URL.Query().Get("prefix"))
			return
		}
		switch r.Method {
		case http.MethodPut:
			if source := r.Header.Get("X-Amz-Copy-Source"); source != "" {
				src := strings.TrimPrefix(source, "/test-bucket/")
				src = mustUnescape(t, src)
				data, ok := f.objects[src]
				if !ok {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				f.objects[key] = append([]byte(nil), data...)
				f.modTime[key] = time.Now().UTC()
				f.copies++
				w.WriteHeader(http.StatusOK)
				return
			}
			body, _ := io.ReadAll(r.Body)
			f.objects[key] = body
			f.modTime[key] = time.Now().UTC()
			f.puts++
			w.WriteHeader(http.StatusOK)
		case http.MethodHead:
			data, ok := f.objects[key]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			data, ok := f.objects[key]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			start := 0
			if rge := r.Header.Get("Range"); rge != "" {
				f.ranges = append(f.ranges, rge)
				start = parseRangeStart(rge)
			}
			if start > len(data) {
				start = len(data)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data[start:])
		case http.MethodDelete:
			if _, ok := f.objects[key]; !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			delete(f.objects, key)
			delete(f.modTime, key)
			f.deletes++
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeS3) writeList(w http.ResponseWriter, prefix string) {
	keys := make([]string, 0, len(f.objects))
	for key := range f.objects {
		if prefix == "" || strings.HasPrefix(key, prefix) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(`<ListBucketResult><IsTruncated>false</IsTruncated>`)
	for _, key := range keys {
		b.WriteString(`<Contents><Key>` + key + `</Key><LastModified>` +
			f.modTime[key].UTC().Format(time.RFC3339) + `</LastModified><Size>` +
			strconv.Itoa(len(f.objects[key])) + `</Size></Contents>`)
	}
	b.WriteString(`</ListBucketResult>`)
	w.Header().Set("Content-Type", "application/xml")
	_, _ = io.WriteString(w, b.String())
}

func parseRangeStart(rge string) int {
	if !strings.HasPrefix(rge, "bytes=") {
		return 0
	}
	part := strings.SplitN(strings.TrimPrefix(rge, "bytes="), "-", 2)[0]
	n := 0
	for _, ch := range part {
		if ch < '0' || ch > '9' {
			return 0
		}
		n = n*10 + int(ch-'0')
	}
	return n
}

func mustUnescape(t *testing.T, raw string) string {
	t.Helper()
	decoded, err := url.PathUnescape(raw)
	if err != nil {
		t.Fatalf("解码 copy-source 失败: %v", err)
	}
	return decoded
}

func newTestStore(t *testing.T, f *fakeS3) *ObjectStorage {
	t.Helper()
	s, err := NewObjectStorage(ObjectStorageConfig{
		Endpoint: f.server.URL, Region: "us-east-1", Bucket: "test-bucket",
		AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secret", PathStyle: true,
		AllowInsecure: true, TempDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("构造对象存储失败: %v", err)
	}
	return s
}

func TestNewObjectStorageValidatesConfig(t *testing.T) {
	cases := []ObjectStorageConfig{
		{Endpoint: "", Bucket: "b", Region: "r", AccessKeyID: "a", SecretAccessKey: "s"},
		{Endpoint: "https://s3.example.com", Bucket: "", Region: "r", AccessKeyID: "a", SecretAccessKey: "s"},
		{Endpoint: "https://s3.example.com", Bucket: "b", Region: "r", AccessKeyID: "", SecretAccessKey: "s"},
		{Endpoint: "http://s3.example.com", Bucket: "b", Region: "r", AccessKeyID: "a", SecretAccessKey: "s"},
		{Endpoint: "https://s3.example.com", Bucket: "b", Region: "r", AccessKeyID: "a", SecretAccessKey: "s", PathStyle: false},
		{Endpoint: "not-a-url", Bucket: "b", Region: "r", AccessKeyID: "a", SecretAccessKey: "s"},
	}
	for i, cfg := range cases {
		if cfg.Region == "" {
			cfg.Region = "r"
		}
		if _, err := NewObjectStorage(cfg); err == nil {
			t.Fatalf("用例 %d 应被拒绝", i)
		}
	}
}

func TestObjectStoragePutHeadGetSeekDelete(t *testing.T) {
	f := newFakeS3(t)
	s := newTestStore(t, f)
	ctx := context.Background()
	const key = "11111111-1111-1111-1111-111111111111/202601/aaaa"
	const content = "hello-aggrelay-object"

	size, digest, err := s.PutObject(ctx, key, strings.NewReader(content), 1<<20)
	if err != nil {
		t.Fatalf("PutObject 失败: %v", err)
	}
	if size != int64(len(content)) || len(digest) != 64 {
		t.Fatalf("PutObject 返回异常: size=%d digest=%s", size, digest)
	}
	if f.puts != 1 {
		t.Fatalf("服务端应收到 1 次 PUT，实际 %d", f.puts)
	}
	head, err := s.HeadObject(ctx, key)
	if err != nil || head != int64(len(content)) {
		t.Fatalf("HeadObject 异常: size=%d err=%v", head, err)
	}
	reader, gotSize, err := s.GetObject(ctx, key)
	if err != nil || gotSize != int64(len(content)) {
		t.Fatalf("GetObject 异常: size=%d err=%v", gotSize, err)
	}
	defer reader.Close()
	all, err := io.ReadAll(reader)
	if err != nil || string(all) != content {
		t.Fatalf("首次读取内容不符: %q err=%v", string(all), err)
	}
	if _, err := reader.Seek(6, io.SeekStart); err != nil {
		t.Fatalf("Seek 失败: %v", err)
	}
	rest, err := io.ReadAll(reader)
	if err != nil || string(rest) != "aggrelay-object" {
		t.Fatalf("Seek 后读取内容不符: %q err=%v", string(rest), err)
	}
	if len(f.ranges) < 2 || f.ranges[0] != "bytes=0-" || f.ranges[1] != "bytes=6-" {
		t.Fatalf("Range 请求序列异常: %v", f.ranges)
	}
	if err := s.DeleteObject(ctx, key); err != nil {
		t.Fatalf("DeleteObject 失败: %v", err)
	}
	if _, err := s.HeadObject(ctx, key); err != ErrNotFound {
		t.Fatalf("删除后应返回 ErrNotFound: %v", err)
	}
	if err := s.DeleteObject(ctx, key); err != ErrNotFound {
		t.Fatalf("重复删除应返回 ErrNotFound: %v", err)
	}
}

func TestObjectStorageRejectsInvalidKeyAndOversize(t *testing.T) {
	f := newFakeS3(t)
	s := newTestStore(t, f)
	if _, _, err := s.PutObject(context.Background(), "../escape", strings.NewReader("x"), 100); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("非法键必须被拒绝: %v", err)
	}
	if _, _, err := s.PutObject(context.Background(), "tenant/202601/file", strings.NewReader("12345"), 4); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("超限必须返回 ErrTooLarge: %v", err)
	}
}

func TestObjectStorageMoveAndBackgroundHelpers(t *testing.T) {
	f := newFakeS3(t)
	s := newTestStore(t, f)
	ctx := context.Background()
	const tenant = "11111111-1111-1111-1111-111111111111"
	src := tenant + "/staging/tmp"
	dst := tenant + "/202601/object"
	if _, _, err := s.PutObject(ctx, src, strings.NewReader("payload"), 1024); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveObject(ctx, src, dst); err != nil {
		t.Fatalf("MoveObject 失败: %v", err)
	}
	if f.copies != 1 {
		t.Fatalf("应使用服务端 COPY，实际 %d 次", f.copies)
	}
	if _, err := s.HeadObject(ctx, src); err != ErrNotFound {
		t.Fatal("MoveObject 后源对象应被删除")
	}

	// 分片前缀删除
	for _, key := range []string{tenant + "/chunks/sess/1", tenant + "/chunks/sess/2"} {
		if _, _, err := s.PutObject(ctx, key, strings.NewReader("c"), 16); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RemoveChunks(ctx, tenant, "sess"); err != nil {
		t.Fatalf("RemoveChunks 失败: %v", err)
	}

	// WalkObjects 只暴露三级正式对象
	if _, _, err := s.PutObject(ctx, tenant+"/202601/formal", strings.NewReader("f"), 16); err != nil {
		t.Fatal(err)
	}
	var walked []string
	if err := s.WalkObjects(ctx, func(key string, _ time.Time) error {
		walked = append(walked, key)
		return nil
	}); err != nil {
		t.Fatalf("WalkObjects 失败: %v", err)
	}
	if len(walked) != 2 || !contains(walked, tenant+"/202601/object") || !contains(walked, tenant+"/202601/formal") {
		t.Fatalf("WalkObjects 应跳过 staging/chunks/分片: %v", walked)
	}

	// PruneStaging：把残留 staging 对象的修改时间调到过去
	if _, _, err := s.PutObject(ctx, tenant+"/staging/old", strings.NewReader("o"), 16); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	for key := range f.modTime {
		if strings.Contains(key, "/staging/") {
			f.modTime[key] = time.Now().Add(-48 * time.Hour)
		}
	}
	f.mu.Unlock()
	removed, err := s.PruneStaging(ctx, time.Now().Add(-24*time.Hour))
	if err != nil || removed < 1 {
		t.Fatalf("PruneStaging 应删除过期残留: removed=%d err=%v", removed, err)
	}
}

func contains(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}
