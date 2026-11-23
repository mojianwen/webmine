package file

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// LocalStore 本地目录实现（默认后端，单机形态的唯一依赖）。
//
// 目录约定（root = storage.localRoot）：
//
//	root/files/{key}           完成态物理文件
//	root/_upload/{uploadId}/   分片会话（manifest.json + p1.part…）
//	root/_tmp/                 合并与落盘中间态（同盘 rename 才是原子操作）
type LocalStore struct {
	root string
}

// NewLocalStore 构造并确保目录存在。
func NewLocalStore(root string) (*LocalStore, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("解析 storage.localRoot 失败: %w", err)
	}
	for _, d := range []string{abs, filepath.Join(abs, "files"), filepath.Join(abs, "_upload"), filepath.Join(abs, "_tmp")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, fmt.Errorf("创建存储目录 %s 失败: %w", d, err)
		}
	}
	return &LocalStore{root: abs}, nil
}

// Root 返回存储根目录（绝对路径）。
func (s *LocalStore) Root() string { return s.root }

// FilesDir 完成态目录。
func (s *LocalStore) FilesDir() string { return filepath.Join(s.root, "files") }

// UploadDir 分片会话根目录。
func (s *LocalStore) UploadDir() string { return filepath.Join(s.root, "_upload") }

// TmpDir 中间态目录。
func (s *LocalStore) TmpDir() string { return filepath.Join(s.root, "_tmp") }

// path 把 storage_key 映射为磁盘路径，并挡住目录穿越。
func (s *LocalStore) path(key string) (string, error) {
	if key == "" {
		return "", errors.New("file: storage_key 为空")
	}
	clean := filepath.Clean(filepath.FromSlash(key))
	if strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
		return "", fmt.Errorf("file: 非法 storage_key %q", key)
	}
	full := filepath.Join(s.FilesDir(), clean)
	// 二次确认：结果必须仍在 files/ 之下
	if rel, err := filepath.Rel(s.FilesDir(), full); err != nil || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("file: storage_key 越界 %q", key)
	}
	return full, nil
}

// Put 写入对象：先写 _tmp 再 rename，避免半成品被当成完整文件读到。
func (s *LocalStore) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	dst, err := s.path(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return fmt.Errorf("创建目录失败: %w", err)
	}
	tmp, err := os.CreateTemp(s.TmpDir(), "put-*")
	if err != nil {
		return fmt.Errorf("创建临时文件失败: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	n, err := io.Copy(tmp, r)
	if err != nil {
		_ = tmp.Close()
		return fmt.Errorf("写入失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭临时文件失败: %w", err)
	}
	if size > 0 && n != size {
		return fmt.Errorf("写入字节数不符：期望 %d，实际 %d", size, n)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		// Windows 上目标已存在时 rename 会失败，先删再搬（同目录内仍是原子的）
		if rmErr := os.Remove(dst); rmErr == nil {
			if err2 := os.Rename(tmpName, dst); err2 == nil {
				return nil
			}
		}
		return fmt.Errorf("落盘失败: %w", err)
	}
	return nil
}

// Get 打开对象。
func (s *LocalStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	p, err := s.path(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotExist
	}
	return f, err
}

// Delete 删除对象；不存在视为成功（幂等）。
func (s *LocalStore) Delete(ctx context.Context, key string) error {
	p, err := s.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Stat 查询对象信息。
func (s *LocalStore) Stat(ctx context.Context, key string) (Info, error) {
	p, err := s.path(key)
	if err != nil {
		return Info{}, err
	}
	fi, err := os.Stat(p)
	if errors.Is(err, os.ErrNotExist) {
		return Info{}, ErrNotExist
	}
	if err != nil {
		return Info{}, err
	}
	return Info{Size: fi.Size(), ModTime: fi.ModTime()}, nil
}

// Sign 本地后端没有直链语义，返回空串由上层发 HMAC 签名 URL。
func (s *LocalStore) Sign(ctx context.Context, key string, ttl time.Duration) (string, error) {
	return "", nil
}
