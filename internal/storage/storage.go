// Package storage 提供本地磁盘对象存储的最小实现。
// 对象键只允许受控字符集并由服务端生成，写入先落同目录临时文件再原子改名，
// 流式拷贝的同时计算 SHA-256，请求体不整体载入内存。
package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// maxKeyLength 是对象键的字节上限：tenant(36)/年月(6)/uuid(36) 远低于该值。
	maxKeyLength = 256
	// tempPattern 是同目录临时文件名前缀，临时文件以点开头且不会被当作对象读取。
	tempPattern = ".upload-*"
)

var (
	// ErrNotFound 表示对象不存在。
	ErrNotFound = errors.New("对象不存在")
	// ErrInvalidKey 表示对象键非法：只允许服务端生成的受控字符集。
	ErrInvalidKey = errors.New("对象键非法")
	// ErrTooLarge 表示写入内容超过大小上限。
	ErrTooLarge = errors.New("对象超过大小上限")
)

// FullStorage 是应用装配层需要的完整能力集合：除最小读写外，还包含分片改名、
// 对象遍历与两类后台清理。LocalStorage 与 ObjectStorage 都必须实现它，
// 使 Adapters.Storage 在 local / object 之间切换时无需改动任何 handler。
type FullStorage interface {
	Storage
	MoveObject(ctx context.Context, srcKey, dstKey string) error
	WalkObjects(ctx context.Context, fn func(key string, modTime time.Time) error) error
	RemoveChunks(ctx context.Context, tenantID, uploadID string) error
	PruneStaging(ctx context.Context, olderThan time.Time) (int, error)
}

var (
	_ FullStorage = (*LocalStorage)(nil)
	_ FullStorage = (*ObjectStorage)(nil)
)

// Storage 抽象对象存储的最小读写能力。
type Storage interface {
	// PutObject 流式写入对象，返回实际字节数与内容 SHA-256 十六进制摘要。
	// 内容超过 maxBytes 时返回 ErrTooLarge 且不落正式对象。
	PutObject(ctx context.Context, key string, r io.Reader, maxBytes int64) (size int64, sha256Hex string, err error)
	// GetObject 打开对象并返回可读流与大小。
	GetObject(ctx context.Context, key string) (io.ReadSeekCloser, int64, error)
	// DeleteObject 删除对象，对象不存在时返回 ErrNotFound。
	DeleteObject(ctx context.Context, key string) error
	// HeadObject 返回对象大小，对象不存在时返回 ErrNotFound。
	HeadObject(ctx context.Context, key string) (int64, error)
}

// LocalStorage 基于本地磁盘目录实现对象存储。
type LocalStorage struct {
	root string
}

// NewLocalStorage 校验并创建存储根目录。根目录与任何静态服务目录无关。
func NewLocalStorage(root string) (*LocalStorage, error) {
	cleaned := strings.TrimSpace(root)
	if cleaned == "" {
		return nil, errors.New("存储根目录不能为空")
	}
	if err := os.MkdirAll(cleaned, 0o750); err != nil {
		return nil, fmt.Errorf("创建存储根目录失败: %w", err)
	}
	return &LocalStorage{root: cleaned}, nil
}

// Root 返回存储根目录，便于观测与测试断言，不用于直接拼对象路径。
func (s *LocalStorage) Root() string {
	return s.root
}

// validKey 校验对象键：非空、不以路径分隔符开头、不含 ".." 与反斜杠、
// 不含控制字符，且只允许小写字母、数字、连字符与斜杠组成的受控字符集。
func validKey(key string) bool {
	if key == "" || len(key) > maxKeyLength {
		return false
	}
	if key[0] == '/' || key[0] == '\\' {
		return false
	}
	if strings.Contains(key, "..") {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		switch {
		case c < 0x20 || c == 0x7f:
			return false
		case c == '\\':
			return false
		case (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '/':
		default:
			return false
		}
	}
	return true
}

// pathForKey 把合法对象键映射到根目录内的文件路径，并做目录逃逸防御。
func (s *LocalStorage) pathForKey(key string) (string, error) {
	if !validKey(key) {
		return "", fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	full := filepath.Join(s.root, filepath.FromSlash(key))
	if full == s.root {
		return "", fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	return full, nil
}

// PutObject 先写同目录临时文件并同步计算 SHA-256，超过上限中途失败时删除
// 临时文件，成功后原子改名落盘。
func (s *LocalStorage) PutObject(_ context.Context, key string, r io.Reader, maxBytes int64) (int64, string, error) {
	if r == nil {
		return 0, "", errors.New("对象内容不能为空")
	}
	if maxBytes < 1 {
		return 0, "", errors.New("对象大小上限必须为正数")
	}
	full, err := s.pathForKey(key)
	if err != nil {
		return 0, "", err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		return 0, "", fmt.Errorf("创建对象目录失败: %w", err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(full), tempPattern)
	if err != nil {
		return 0, "", fmt.Errorf("创建临时文件失败: %w", err)
	}
	tmpPath := tmp.Name()
	// 任一环节失败都清理临时文件，成功后由改名接管。
	defer func() {
		if tmpPath != "" {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	// 多读一个字节用于识别超限，保证不把超限内容写入磁盘。
	written, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(r, maxBytes+1))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return 0, "", fmt.Errorf("%w: %s", ErrTooLarge, ErrTooLarge.Error())
		}
		return 0, "", fmt.Errorf("写入对象内容失败: %w", err)
	}
	if written > maxBytes {
		return 0, "", fmt.Errorf("%w: 上限 %d 字节", ErrTooLarge, maxBytes)
	}
	if err := tmp.Sync(); err != nil {
		return 0, "", fmt.Errorf("刷盘对象内容失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return 0, "", fmt.Errorf("关闭临时文件失败: %w", err)
	}
	if err := os.Rename(tmpPath, full); err != nil {
		return 0, "", fmt.Errorf("落盘对象失败: %w", err)
	}
	tmpPath = ""
	return written, hex.EncodeToString(hasher.Sum(nil)), nil
}

// MoveObject 把对象改名到新键，用于把临时对象转为正式对象。两侧键都做校验，
// 目标目录不存在时先创建。
func (s *LocalStorage) MoveObject(_ context.Context, srcKey, dstKey string) error {
	src, err := s.pathForKey(srcKey)
	if err != nil {
		return err
	}
	dst, err := s.pathForKey(dstKey)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return fmt.Errorf("创建目标目录失败: %w", err)
	}
	if err := os.Rename(src, dst); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ErrNotFound
		}
		return fmt.Errorf("移动对象失败: %w", err)
	}
	return nil
}

// GetObject 打开对象文件，返回可读流与大小。
func (s *LocalStorage) GetObject(_ context.Context, key string) (io.ReadSeekCloser, int64, error) {
	full, err := s.pathForKey(key)
	if err != nil {
		return nil, 0, err
	}
	f, err := os.Open(full)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, 0, ErrNotFound
		}
		return nil, 0, fmt.Errorf("打开对象失败: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, fmt.Errorf("读取对象元信息失败: %w", err)
	}
	if info.IsDir() {
		_ = f.Close()
		return nil, 0, ErrNotFound
	}
	return f, info.Size(), nil
}

// DeleteObject 删除对象；对象不存在返回 ErrNotFound。
func (s *LocalStorage) DeleteObject(_ context.Context, key string) error {
	full, err := s.pathForKey(key)
	if err != nil {
		return err
	}
	if err := os.Remove(full); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ErrNotFound
		}
		return fmt.Errorf("删除对象失败: %w", err)
	}
	return nil
}

// HeadObject 返回对象大小；对象不存在返回 ErrNotFound。
func (s *LocalStorage) HeadObject(_ context.Context, key string) (int64, error) {
	full, err := s.pathForKey(key)
	if err != nil {
		return 0, err
	}
	info, err := os.Stat(full)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, ErrNotFound
		}
		return 0, fmt.Errorf("读取对象元信息失败: %w", err)
	}
	if info.IsDir() {
		return 0, ErrNotFound
	}
	return info.Size(), nil
}

// WalkObjects 遍历 root/<tenant>/<年月> 下的正式对象，按目录读取顺序回调键与修改时间。
// 只接受三级固定结构中的普通文件，跳过 staging 与 chunks 目录（两者存放未完成数据）、
// 点开头文件（含上传临时文件）与符号链接；回调返回错误或上下文取消时立即停止。
func (s *LocalStorage) WalkObjects(ctx context.Context, fn func(key string, modTime time.Time) error) error {
	if fn == nil {
		return errors.New("对象回调不能为空")
	}
	tenants, err := os.ReadDir(s.root)
	if err != nil {
		return fmt.Errorf("读取存储根目录失败: %w", err)
	}
	for _, tenant := range tenants {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !tenant.IsDir() || tenant.Type()&fs.ModeSymlink != 0 {
			continue
		}
		months, err := os.ReadDir(filepath.Join(s.root, tenant.Name()))
		if err != nil {
			return fmt.Errorf("读取租户目录 %s 失败: %w", tenant.Name(), err)
		}
		for _, month := range months {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !month.IsDir() || month.Type()&fs.ModeSymlink != 0 ||
				month.Name() == stagingDirName || month.Name() == chunksDirName {
				continue
			}
			dir := filepath.Join(s.root, tenant.Name(), month.Name())
			entries, err := os.ReadDir(dir)
			if err != nil {
				return fmt.Errorf("读取对象目录 %s 失败: %w", dir, err)
			}
			for _, entry := range entries {
				if err := ctx.Err(); err != nil {
					return err
				}
				if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 ||
					strings.HasPrefix(entry.Name(), ".") {
					continue
				}
				info, err := entry.Info()
				if err != nil {
					return fmt.Errorf("读取对象信息 %s 失败: %w", entry.Name(), err)
				}
				if !info.Mode().IsRegular() {
					continue
				}
				key := tenant.Name() + "/" + month.Name() + "/" + entry.Name()
				if err := fn(key, info.ModTime()); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// stagingDirName 是上传临时对象所在目录名，只允许在此目录内清理残留。
const stagingDirName = "staging"

// chunksDirName 是分片上传会话的分片目录名，由会话过期清理负责删除，
// staging 清理与磁盘对账都必须跳过该目录。
const chunksDirName = "chunks"

// RemoveChunks 删除单个上传会话的全部分片目录 root/<tenant>/chunks/<upload_id>。
// tenantID 与 uploadID 必须是服务端生成的 UUID，任何非受控字符都会在键校验阶段被拒绝。
func (s *LocalStorage) RemoveChunks(_ context.Context, tenantID, uploadID string) error {
	key := tenantID + "/" + chunksDirName + "/" + uploadID
	full, err := s.pathForKey(key)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(full); err != nil {
		return fmt.Errorf("删除分片目录失败: %w", err)
	}
	return nil
}

// PruneStaging 删除各租户 staging 目录中修改时间早于 olderThan 的残留文件。
// 只遍历 root/<tenant>/staging 三级固定结构，跳过符号链接与目录，
// 绝不触碰正式对象；单个文件删除失败不中断其余清理，错误合并后返回。
func (s *LocalStorage) PruneStaging(ctx context.Context, olderThan time.Time) (int, error) {
	if olderThan.IsZero() {
		return 0, errors.New("清理截止时间不能为空")
	}
	tenants, err := os.ReadDir(s.root)
	if err != nil {
		return 0, fmt.Errorf("读取存储根目录失败: %w", err)
	}

	removed := 0
	var errs []error
	for _, tenant := range tenants {
		if err := ctx.Err(); err != nil {
			return removed, err
		}
		if !tenant.IsDir() || tenant.Type()&fs.ModeSymlink != 0 {
			continue
		}
		stagingPath := filepath.Join(s.root, tenant.Name(), stagingDirName)
		entries, err := os.ReadDir(stagingPath)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			errs = append(errs, fmt.Errorf("读取 staging 目录 %s 失败: %w", stagingPath, err))
			continue
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return removed, err
			}
			if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				errs = append(errs, fmt.Errorf("读取 staging 文件信息 %s 失败: %w", entry.Name(), err))
				continue
			}
			if !info.Mode().IsRegular() || !info.ModTime().Before(olderThan) {
				continue
			}
			if err := os.Remove(filepath.Join(stagingPath, entry.Name())); err != nil &&
				!errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, fmt.Errorf("删除 staging 文件 %s 失败: %w", entry.Name(), err))
				continue
			}
			removed++
		}
	}
	return removed, errors.Join(errs...)
}
