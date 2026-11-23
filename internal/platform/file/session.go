package file

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 分片会话的几种失败。
var (
	ErrSessionGone  = errors.New("file: 上传会话不存在或已过期")
	ErrPartChecksum = errors.New("file: 分片 sha256 校验失败")
	ErrPartTooBig   = errors.New("file: 分片超出大小上限")
	ErrPartsMissing = errors.New("file: 分片不完整")
)

// Session 一次分片上传的会话（3.4.5）。
//
// 设计原文说「未完成态落 Redis（upload:{id}），TTL 24 h」，但 10.2 的单机形态明确「不引 Redis」，
// 两条打架。这里落文件系统：{uploadRoot}/{uploadId}/manifest.json。
// 理由：① 不新增组件；② 与 .part 的 24 h 清理天然是同一个动作（删目录即可）；
// ③ 单机形态本来就不共享状态，Redis 的跨实例能力用不上。
// 若将来上多实例，把这一层换成 Redis 实现即可，Service 接口不变。
type Session struct {
	UploadID  string    `json:"uploadId"`
	MineID    int64     `json:"mineId"`
	UserID    int64     `json:"userId"`
	OrigName  string    `json:"origName"`
	Purpose   string    `json:"purpose"`
	SizeBytes int64     `json:"sizeBytes"`
	Sha256    string    `json:"sha256"`
	PartSize  int64     `json:"partSize"`
	PartCount int       `json:"partCount"`
	BizType   string    `json:"bizType,omitempty"`
	BizID     *int64    `json:"bizId,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	ExpireAt  time.Time `json:"expireAt"`
}

// sessionStore 分片会话的文件系统实现。
type sessionStore struct {
	root string
}

func newSessionStore(root string) (*sessionStore, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("创建分片目录 %s 失败: %w", root, err)
	}
	return &sessionStore{root: root}, nil
}

// validUploadID 上传会话 id 只接受 32 位十六进制，挡掉路径穿越与奇怪输入。
func validUploadID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func (s *sessionStore) dir(uploadID string) (string, error) {
	if !validUploadID(uploadID) {
		return "", ErrSessionGone
	}
	return filepath.Join(s.root, uploadID), nil
}

func (s *sessionStore) manifestPath(uploadID string) (string, error) {
	d, err := s.dir(uploadID)
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "manifest.json"), nil
}

// Create 建会话：先建目录再原子写 manifest，避免读到半个 JSON。
func (s *sessionStore) Create(sess *Session) error {
	d, err := s.dir(sess.UploadID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(d, 0o755); err != nil {
		return fmt.Errorf("创建上传目录失败: %w", err)
	}
	raw, err := json.MarshalIndent(sess, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(d, "manifest.json.tmp")
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(d, "manifest.json"))
}

// Load 读会话；目录或 manifest 不在即视为过期（前端应重新 init）。
func (s *sessionStore) Load(uploadID string) (*Session, error) {
	p, err := s.manifestPath(uploadID)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrSessionGone
	}
	if err != nil {
		return nil, err
	}
	var sess Session
	if err := json.Unmarshal(raw, &sess); err != nil {
		return nil, fmt.Errorf("会话文件损坏: %w", err)
	}
	if time.Now().After(sess.ExpireAt) {
		return nil, ErrSessionGone
	}
	return &sess, nil
}

func (s *sessionStore) partPath(uploadID string, partNo int) (string, error) {
	d, err := s.dir(uploadID)
	if err != nil {
		return "", err
	}
	return filepath.Join(d, fmt.Sprintf("p%d.part", partNo)), nil
}

// WritePart 写入一个分片；同 partNo 重传覆盖（7.5.2 的幂等要求）。
func (s *sessionStore) WritePart(uploadID string, partNo int, r io.Reader, maxSize int64, expectSha string) (int64, string, error) {
	dst, err := s.partPath(uploadID, partNo)
	if err != nil {
		return 0, "", err
	}
	tmp := dst + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return 0, "", fmt.Errorf("创建分片文件失败: %w", err)
	}
	h := sha256.New()
	// 多读 1 字节用于判断超限，避免先写 1 GB 再说超了
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, maxSize+1))
	closeErr := f.Close()
	if err != nil {
		_ = os.Remove(tmp)
		return 0, "", fmt.Errorf("写入分片失败: %w", err)
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return 0, "", closeErr
	}
	if n > maxSize {
		_ = os.Remove(tmp)
		return 0, "", ErrPartTooBig
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if expectSha != "" && !strings.EqualFold(sum, expectSha) {
		_ = os.Remove(tmp)
		return 0, "", ErrPartChecksum
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return 0, "", fmt.Errorf("落盘分片失败: %w", err)
	}
	return n, fmt.Sprintf("p%d-%s", partNo, sum[:4]), nil
}

// ReceivedParts 已收到的分片号（升序），用于断点续传。
func (s *sessionStore) ReceivedParts(uploadID string) []int {
	d, err := s.dir(uploadID)
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(d)
	if err != nil {
		return nil
	}
	var out []int
	for _, e := range entries {
		var n int
		if _, err := fmt.Sscanf(e.Name(), "p%d.part", &n); err == nil && e.Name() == fmt.Sprintf("p%d.part", n) {
			out = append(out, n)
		}
	}
	sort.Ints(out)
	return out
}

// MergeTo 按 partNo 顺序合并到 w，同时算整文件 sha256。
func (s *sessionStore) MergeTo(uploadID string, w io.Writer, partCount int) (string, int64, error) {
	h := sha256.New()
	var total int64
	for i := 1; i <= partCount; i++ {
		p, err := s.partPath(uploadID, i)
		if err != nil {
			return "", 0, err
		}
		f, err := os.Open(p)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return "", 0, fmt.Errorf("%w：缺第 %d 片", ErrPartsMissing, i)
			}
			return "", 0, err
		}
		n, err := io.Copy(io.MultiWriter(w, h), f)
		_ = f.Close()
		if err != nil {
			return "", 0, fmt.Errorf("合并第 %d 片失败: %w", i, err)
		}
		total += n
	}
	return hex.EncodeToString(h.Sum(nil)), total, nil
}

// Remove 删除整个会话目录（分片 + manifest）。
func (s *sessionStore) Remove(uploadID string) error {
	d, err := s.dir(uploadID)
	if err != nil {
		return nil
	}
	return os.RemoveAll(d)
}

// purge 清理超时未完成的会话，返回清理个数。
func (s *sessionStore) purge(ttl time.Duration) (int, error) {
	entries, err := os.ReadDir(s.root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	deadline := time.Now().Add(-ttl)
	n := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().After(deadline) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(s.root, e.Name())); err == nil {
			n++
		}
	}
	return n, nil
}
