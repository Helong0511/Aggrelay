package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestStorage(t *testing.T) *LocalStorage {
	t.Helper()
	s, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("构造本地存储失败: %v", err)
	}
	return s
}

func TestPutGetHeadDeleteRoundTrip(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()
	content := []byte("aggrelay 阶段5 文件骨架内容")
	key := "11111111-1111-1111-1111-111111111111/202611/22222222-2222-2222-2222-222222222222"

	size, hash, err := s.PutObject(ctx, key, bytes.NewReader(content), 1024)
	if err != nil {
		t.Fatalf("写入对象失败: %v", err)
	}
	sum := sha256.Sum256(content)
	if want := hex.EncodeToString(sum[:]); hash != want {
		t.Fatalf("SHA-256 不匹配，期望 %s 实际 %s", want, hash)
	}
	if size != int64(len(content)) {
		t.Fatalf("大小不匹配，期望 %d 实际 %d", len(content), size)
	}

	headSize, err := s.HeadObject(ctx, key)
	if err != nil || headSize != size {
		t.Fatalf("HeadObject = (%d, %v)，期望 (%d, nil)", headSize, err, size)
	}

	reader, getSize, err := s.GetObject(ctx, key)
	if err != nil {
		t.Fatalf("打开对象失败: %v", err)
	}
	if getSize != size {
		t.Fatalf("GetObject 大小不匹配: %d", getSize)
	}
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("读取对象失败: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("对象内容不匹配: %q", got)
	}
	// ReadSeekCloser 应支持 Seek 往返。
	if _, err := reader.Seek(0, io.SeekStart); err != nil {
		t.Fatalf("Seek 失败: %v", err)
	}
	// Windows 不允许删除已打开文件，先显式关闭再删除。
	if err := reader.Close(); err != nil {
		t.Fatalf("关闭对象失败: %v", err)
	}

	if err := s.DeleteObject(ctx, key); err != nil {
		t.Fatalf("删除对象失败: %v", err)
	}
	if _, err := s.HeadObject(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("删除后应返回 ErrNotFound，实际 %v", err)
	}
}

func TestPutObjectRejectsOversizedAndCleansTemp(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()
	key := "tenant/202611/object"
	content := []byte("0123456789abcdef")

	if _, _, err := s.PutObject(ctx, key, bytes.NewReader(content), int64(len(content)-1)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("超限应返回 ErrTooLarge，实际 %v", err)
	}
	if _, err := s.HeadObject(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("超限失败不得留下正式对象，实际 %v", err)
	}

	// 内容长度恰为上限时应成功写入。
	size, _, err := s.PutObject(ctx, key, bytes.NewReader(content), int64(len(content)))
	if err != nil || size != int64(len(content)) {
		t.Fatalf("等于上限的内容应写入成功: size=%d err=%v", size, err)
	}

	// 临时文件必须被清理：目录内不遗留 .upload- 前缀文件。
	entries, err := os.ReadDir(filepath.Join(s.root, "tenant/202611"))
	if err != nil {
		t.Fatalf("读取对象目录失败: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".upload-") {
			t.Fatalf("失败路径遗留临时文件: %s", entry.Name())
		}
	}
}

func TestPutObjectPersistsTempAcrossReaderFailure(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()
	key := "tenant/202611/broken"

	reader := io.MultiReader(bytes.NewReader([]byte("partial")), errReader{})
	if _, _, err := s.PutObject(ctx, key, reader, 1024); err == nil {
		t.Fatal("读取中途失败应返回错误")
	}
	if _, err := s.HeadObject(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("中途失败不得留下正式对象，实际 %v", err)
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("读取失败") }

func TestMoveObject(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()
	src := "tenant/202611/staging-object"
	dst := "tenant/202611/final-object"

	if err := s.MoveObject(ctx, src, dst); !errors.Is(err, ErrNotFound) {
		t.Fatalf("移动不存在的对象应返回 ErrNotFound，实际 %v", err)
	}
	if _, _, err := s.PutObject(ctx, src, bytes.NewReader([]byte("data")), 64); err != nil {
		t.Fatalf("写入源对象失败: %v", err)
	}
	if err := s.MoveObject(ctx, src, dst); err != nil {
		t.Fatalf("移动对象失败: %v", err)
	}
	if _, err := s.HeadObject(ctx, src); !errors.Is(err, ErrNotFound) {
		t.Fatalf("移动后源对象应不存在，实际 %v", err)
	}
	if size, err := s.HeadObject(ctx, dst); err != nil || size != 4 {
		t.Fatalf("目标对象大小不匹配: (%d, %v)", size, err)
	}
}

func TestInvalidKeysRejected(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()
	keys := []string{
		"",
		"/absolute/path",
		`\absolute\path`,
		"..",
		"tenant/../../escape",
		"tenant\\sub\\object",
		"Tenant/Upper",
		"tenant/object\n",
		"tenant/object\x01",
		"tenant/object\x7f",
		"tenant/中文/object",
		"tenant/object space",
	}
	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			if _, _, err := s.PutObject(ctx, key, bytes.NewReader([]byte("x")), 64); !errors.Is(err, ErrInvalidKey) {
				t.Fatalf("非法键 %q 应被拒绝，实际 %v", key, err)
			}
			if _, _, err := s.GetObject(ctx, key); !errors.Is(err, ErrInvalidKey) {
				t.Fatalf("非法键 %q 读取应被拒绝，实际 %v", key, err)
			}
			if err := s.DeleteObject(ctx, key); !errors.Is(err, ErrInvalidKey) {
				t.Fatalf("非法键 %q 删除应被拒绝，实际 %v", key, err)
			}
			if err := s.MoveObject(ctx, key, "tenant/dst"); !errors.Is(err, ErrInvalidKey) {
				t.Fatalf("非法键 %q 移动应被拒绝，实际 %v", key, err)
			}
		})
	}
}

func TestNewLocalStorageRejectsEmptyRoot(t *testing.T) {
	if _, err := NewLocalStorage("  "); err == nil {
		t.Fatal("空根目录应被拒绝")
	}
}

func TestGetObjectMissingReturnsNotFound(t *testing.T) {
	s := newTestStorage(t)
	if _, _, err := s.GetObject(context.Background(), "tenant/202611/missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("缺失对象应返回 ErrNotFound，实际 %v", err)
	}
}

func writeStagedFile(t *testing.T, s *LocalStorage, rel string, mod time.Time) string {
	t.Helper()
	path := filepath.Join(s.Root(), filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.WriteFile(path, []byte("staged"), 0o600); err != nil {
		t.Fatalf("写入文件失败: %v", err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatalf("设置修改时间失败: %v", err)
	}
	return path
}

func TestPruneStagingRemovesOnlyExpiredFiles(t *testing.T) {
	s := newTestStorage(t)
	now := time.Now()
	oldPath := writeStagedFile(t, s, "tenant/staging/old-object", now.Add(-2*time.Hour))
	newPath := writeStagedFile(t, s, "tenant/staging/new-object", now)
	formalPath := writeStagedFile(t, s, "tenant/202611/formal-object", now.Add(-2*time.Hour))

	removed, err := s.PruneStaging(context.Background(), now.Add(-time.Hour))
	if err != nil {
		t.Fatalf("清理 staging 失败: %v", err)
	}
	if removed != 1 {
		t.Fatalf("应只清理 1 个过期 staging 文件，实际 %d", removed)
	}
	if _, err := os.Stat(oldPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("过期 staging 文件应被删除，实际 %v", err)
	}
	for _, path := range []string{newPath, formalPath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("未过期 staging 与正式对象必须保留 %s: %v", path, err)
		}
	}
}

func TestPruneStagingRejectsZeroCutoff(t *testing.T) {
	s := newTestStorage(t)
	if _, err := s.PruneStaging(context.Background(), time.Time{}); err == nil {
		t.Fatal("空截止时间应被拒绝")
	}
}

func TestPruneStagingStopsOnCancelledContext(t *testing.T) {
	s := newTestStorage(t)
	writeStagedFile(t, s, "tenant/staging/old-object", time.Now().Add(-2*time.Hour))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	removed, err := s.PruneStaging(ctx, time.Now().Add(-time.Hour))
	if removed != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("上下文取消时应立即返回，实际 removed=%d err=%v", removed, err)
	}
}

func TestPruneStagingOnEmptyRoot(t *testing.T) {
	s := newTestStorage(t)
	removed, err := s.PruneStaging(context.Background(), time.Now())
	if removed != 0 || err != nil {
		t.Fatalf("空根目录应返回 (0, nil)，实际 (%d, %v)", removed, err)
	}
}

func TestWalkObjectsSkipsStagingAndTempFiles(t *testing.T) {
	s := newTestStorage(t)
	now := time.Now()
	formalKey := "tenant/202611/formal-object"
	writeStagedFile(t, s, formalKey, now)
	writeStagedFile(t, s, "tenant/staging/staged-object", now)
	writeStagedFile(t, s, "tenant/202611/.upload-123", now)

	var keys []string
	err := s.WalkObjects(context.Background(), func(key string, modTime time.Time) error {
		keys = append(keys, key)
		if modTime.IsZero() {
			t.Fatal("回调必须携带修改时间")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("遍历对象失败: %v", err)
	}
	if len(keys) != 1 || keys[0] != formalKey {
		t.Fatalf("只应遍历正式对象 %s，实际 %v", formalKey, keys)
	}
}

func TestWalkObjectsStopsOnCancelledContext(t *testing.T) {
	s := newTestStorage(t)
	writeStagedFile(t, s, "tenant/202611/formal-object", time.Now())

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.WalkObjects(ctx, func(string, time.Time) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("上下文取消应返回 context.Canceled，实际 %v", err)
	}
}

func TestWalkObjectsRejectsNilCallback(t *testing.T) {
	s := newTestStorage(t)
	if err := s.WalkObjects(context.Background(), nil); err == nil {
		t.Fatal("空回调应被拒绝")
	}
}
