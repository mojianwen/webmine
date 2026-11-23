package file

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }

// Config 文件服务配置（由 main 从 config.Storage 装配）。
type Config struct {
	PartSize  int64
	PartTTL   time.Duration
	SignTTL   time.Duration
	MaxBody   int64
	SignKey   []byte // HMAC 密钥，缺省用 auth.secret
	LocalRoot string // 分片与临时文件的宿主目录
}

// Service 文件服务：分片会话 + 去重落库 + 签名下载 + 过期清理。
type Service struct {
	repo   *Repo
	store  Store
	parts  *sessionStore
	cfg    Config
	tmpDir string
}

// NewService 构造。分片与临时文件始终落本地盘（即便物理存储是 MinIO），
// 因为要边收边算 sha256，没必要为临时字节多走一趟网络。
func NewService(repo *Repo, store Store, cfg Config) (*Service, error) {
	root := cfg.LocalRoot
	if root == "" {
		root = "./data"
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	ps, err := newSessionStore(filepath.Join(abs, "_upload"))
	if err != nil {
		return nil, err
	}
	tmp := filepath.Join(abs, "_tmp")
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return nil, fmt.Errorf("创建临时目录失败: %w", err)
	}
	if cfg.PartSize <= 0 {
		cfg.PartSize = 8 << 20
	}
	if cfg.PartTTL <= 0 {
		cfg.PartTTL = 24 * time.Hour
	}
	if cfg.SignTTL <= 0 {
		cfg.SignTTL = 5 * time.Minute
	}
	return &Service{repo: repo, store: store, parts: ps, cfg: cfg, tmpDir: tmp}, nil
}

// InitReq 分片初始化入参（7.5.1）。
type InitReq struct {
	FileName    string
	SizeBytes   int64
	Sha256      string
	Purpose     string
	ContentType string
	BizType     string
	BizID       *int64
}

// InitResult 初始化响应。
type InitResult struct {
	UploadID      string    `json:"uploadId"`
	FileID        int64     `json:"fileId"` // 恒为 0：sys_file 在 complete 时才建行
	PartSize      int64     `json:"partSize"`
	PartCount     int       `json:"partCount"`
	ExistingParts []int     `json:"existingParts"`
	ExpireAt      time.Time `json:"expireAt"`
}

// Init 校验 purpose/扩展名/大小后建会话。
//
// 与 7.5.1 的一处刻意偏差：响应里 fileId 为 0，真正的 fileId 在 complete 时返回。
// 原因是 sys_file「记录存在即代表文件可用」（无 status 列），不能在 init 时先插一行占位——
// 那会让「有记录但盘上没文件」成为合法状态，正是文档反复禁止的。
// 分片接口路径里的 {id} 因此是 uploadId。
func (s *Service) Init(ctx context.Context, mineID, userID int64, req InitReq) (*InitResult, error) {
	if req.SizeBytes <= 0 {
		return nil, errs.New(errs.CodeBadParam, "sizeBytes 必须大于 0")
	}
	if len(req.Sha256) != 64 {
		return nil, errs.New(errs.CodeBadParam, "sha256 必须是 64 位十六进制")
	}
	if _, err := hex.DecodeString(req.Sha256); err != nil {
		return nil, errs.New(errs.CodeBadParam, "sha256 必须是 64 位十六进制")
	}
	rule, ok := purposeRules[req.Purpose]
	if !ok {
		return nil, errs.New(errs.CodeBadParam, "purpose 不合法，可选：geo_import/drawing_frame/report_export/solid/dtm_chunk/other")
	}
	ext := strings.ToLower(filepath.Ext(req.FileName))
	if ext == "" || !contains(rule.exts, ext) {
		return nil, errs.New(errs.CodeImportUnsup,
			fmt.Sprintf("purpose=%s 只接受 %s；当前文件 %s", req.Purpose, strings.Join(rule.exts, "/"), req.FileName))
	}
	if req.SizeBytes > rule.maxSize {
		return nil, errs.New(errs.CodeFileTooBig,
			fmt.Sprintf("文件 %d 字节超过上限 %d 字节", req.SizeBytes, rule.maxSize))
	}
	// 去重命中时不必再传：直接给前端一个「已完成」的信号，省一次完整上传
	if exist, err := s.repo.FindBySha(ctx, mineID, strings.ToLower(req.Sha256)); err != nil {
		return nil, errs.New(errs.CodeInternal, "查询文件去重失败").Wrap(err)
	} else if exist != nil {
		if err := s.repo.IncRef(ctx, exist.ID); err != nil {
			return nil, errs.New(errs.CodeInternal, "更新引用计数失败").Wrap(err)
		}
		return &InitResult{UploadID: "", FileID: exist.ID, PartSize: s.cfg.PartSize, PartCount: 0}, nil
	}

	uploadID, err := newUploadID()
	if err != nil {
		return nil, errs.New(errs.CodeInternal, "生成上传会话失败").Wrap(err)
	}
	partCount := int((req.SizeBytes + s.cfg.PartSize - 1) / s.cfg.PartSize)
	if partCount <= 0 {
		partCount = 1
	}
	sess := &Session{
		UploadID: uploadID, MineID: mineID, UserID: userID,
		OrigName: req.FileName, Purpose: req.Purpose,
		SizeBytes: req.SizeBytes, Sha256: strings.ToLower(req.Sha256),
		PartSize: s.cfg.PartSize, PartCount: partCount,
		BizType: req.BizType, BizID: req.BizID,
		CreatedAt: time.Now(), ExpireAt: time.Now().Add(s.cfg.PartTTL),
	}
	if err := s.parts.Create(sess); err != nil {
		return nil, errs.New(errs.CodeStorageUnavail, "创建上传会话失败，请检查存储目录").Wrap(err)
	}
	return &InitResult{
		UploadID: uploadID, PartSize: s.cfg.PartSize, PartCount: partCount,
		ExistingParts: s.parts.ReceivedParts(uploadID), ExpireAt: sess.ExpireAt,
	}, nil
}

// PartResult 分片响应。
type PartResult struct {
	PartNo        int    `json:"partNo"`
	ReceivedBytes int64  `json:"receivedBytes"`
	ETag          string `json:"etag"`
}

// PutPart 收一个分片：校验会话归属、大小与 X-Part-Sha256。
func (s *Service) PutPart(ctx context.Context, mineID int64, uploadID string, partNo int, r io.Reader, partSha string) (*PartResult, error) {
	sess, err := s.parts.Load(uploadID)
	if errors.Is(err, ErrSessionGone) {
		return nil, errs.New(errs.CodeBadParam, "上传会话不存在或已过期，请重新初始化")
	}
	if err != nil {
		return nil, errs.New(errs.CodeInternal, "读取上传会话失败").Wrap(err)
	}
	if sess.MineID != mineID {
		// 不区分「不存在」与「无权」，避免探测其他矿的上传会话
		return nil, errs.New(errs.CodeMineDenied, "未授权访问该上传会话")
	}
	if partNo < 1 || partNo > sess.PartCount {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf("partNo 超出范围 1~%d", sess.PartCount))
	}
	// 每片都以 partSize 为硬上限（最后一片允许更小，但不得更大）
	maxSize := sess.PartSize
	n, etag, err := s.parts.WritePart(uploadID, partNo, r, maxSize, strings.ToLower(partSha))
	switch {
	case errors.Is(err, ErrPartTooBig):
		return nil, errs.New(errs.CodeFileTooBig, fmt.Sprintf("分片超过 partSize=%d 字节", maxSize))
	case errors.Is(err, ErrPartChecksum):
		return nil, errs.New(errs.CodeFileChecksum, "分片 sha256 与服务端计算结果不一致")
	case err != nil:
		return nil, errs.New(errs.CodeStorageUnavail, "分片写入失败，请检查磁盘空间").Wrap(err)
	}
	return &PartResult{PartNo: partNo, ReceivedBytes: n, ETag: etag}, nil
}

// Complete 合并分片 → 校验 → 去重或落盘 → INSERT sys_file（7.5.3）。
func (s *Service) Complete(ctx context.Context, mineID, userID int64, uploadID string) (*FileView, error) {
	sess, err := s.parts.Load(uploadID)
	if errors.Is(err, ErrSessionGone) {
		return nil, errs.New(errs.CodeBadParam, "上传会话不存在或已过期，请重新初始化")
	}
	if err != nil {
		return nil, errs.New(errs.CodeInternal, "读取上传会话失败").Wrap(err)
	}
	if sess.MineID != mineID {
		return nil, errs.New(errs.CodeMineDenied, "未授权访问该上传会话")
	}
	got := s.parts.ReceivedParts(uploadID)
	if len(got) != sess.PartCount {
		missing := make([]string, 0, sess.PartCount-len(got))
		have := map[int]bool{}
		for _, n := range got {
			have[n] = true
		}
		for i := 1; i <= sess.PartCount; i++ {
			if !have[i] {
				missing = append(missing, fmt.Sprint(i))
			}
		}
		return nil, errs.New(errs.CodeBadParam, "分片不完整，缺："+strings.Join(missing, ","))
	}

	// 合并到临时文件：同盘 rename 才是原子的，先算 sha 再决定去向
	tmpPath := filepath.Join(s.tmpDir, "merge-"+uploadID)
	tmp, err := os.Create(tmpPath)
	if err != nil {
		return nil, errs.New(errs.CodeStorageUnavail, "创建合并临时文件失败").Wrap(err)
	}
	sum, size, mergeErr := s.parts.MergeTo(uploadID, tmp, sess.PartCount)
	closeErr := tmp.Close()
	defer func() { _ = os.Remove(tmpPath) }()
	if mergeErr != nil {
		s.parts.Remove(uploadID)
		if errors.Is(mergeErr, ErrPartsMissing) {
			return nil, errs.New(errs.CodeBadParam, mergeErr.Error())
		}
		return nil, errs.New(errs.CodeStorageUnavail, "合并分片失败").Wrap(mergeErr)
	}
	if closeErr != nil {
		return nil, errs.New(errs.CodeStorageUnavail, "写入合并文件失败").Wrap(closeErr)
	}

	// 整文件 sha256 必须与 init 时声明一致（服务端重算，不信客户端）
	if !strings.EqualFold(sum, sess.Sha256) {
		s.parts.Remove(uploadID)
		return nil, errs.New(errs.CodeFileChecksum,
			fmt.Sprintf("整文件 sha256 不符：声明 %s…，实算 %s…，已清理临时文件", sess.Sha256[:12], sum[:12]))
	}
	if size != sess.SizeBytes {
		s.parts.Remove(uploadID)
		return nil, errs.New(errs.CodeFileChecksum,
			fmt.Sprintf("文件大小不符：声明 %d 字节，实际 %d 字节", sess.SizeBytes, size))
	}
	ext := strings.ToLower(filepath.Ext(sess.OrigName))
	if err := checkMagic(tmpPath, ext); err != nil {
		s.parts.Remove(uploadID)
		return nil, err
	}

	f, dedup, err := s.land(ctx, mineID, userID, sess, tmpPath, size, sum, ext)
	if err != nil {
		return nil, err
	}
	s.parts.Remove(uploadID)
	return toView(f, dedup), nil
}

// Direct 小文件直传（≤ 8 MB，7.5.4）：不建会话，收完即校验落库。
func (s *Service) Direct(ctx context.Context, mineID, userID int64, req InitReq, r io.Reader) (*FileView, error) {
	rule, ok := purposeRules[req.Purpose]
	if !ok {
		return nil, errs.New(errs.CodeBadParam, "purpose 不合法")
	}
	ext := strings.ToLower(filepath.Ext(req.FileName))
	if ext == "" || !contains(rule.exts, ext) {
		return nil, errs.New(errs.CodeImportUnsup,
			fmt.Sprintf("purpose=%s 只接受 %s", req.Purpose, strings.Join(rule.exts, "/")))
	}
	limit := s.cfg.MaxBody
	if rule.maxSize < limit {
		limit = rule.maxSize
	}
	tmpPath := filepath.Join(s.tmpDir, "direct-"+randHex(16))
	f, err := os.Create(tmpPath)
	if err != nil {
		return nil, errs.New(errs.CodeStorageUnavail, "创建临时文件失败").Wrap(err)
	}
	defer func() { _ = os.Remove(tmpPath) }()
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, limit+1))
	closeErr := f.Close()
	if copyErr != nil {
		// 外层 MaxBytesReader 掐断也算「超限」，不能让用户看到「存储不可用」
		var mbe *http.MaxBytesError
		if errors.As(copyErr, &mbe) {
			return nil, errs.New(errs.CodeFileTooBig, fmt.Sprintf("文件超过上限 %d 字节", limit))
		}
		return nil, errs.New(errs.CodeStorageUnavail, "接收文件失败").Wrap(copyErr)
	}
	if closeErr != nil {
		return nil, errs.New(errs.CodeStorageUnavail, "写临时文件失败").Wrap(closeErr)
	}
	if n > limit {
		return nil, errs.New(errs.CodeFileTooBig, fmt.Sprintf("文件超过上限 %d 字节", limit))
	}
	if n == 0 {
		return nil, errs.New(errs.CodeBadParam, "上传内容为空")
	}
	if req.Sha256 != "" && !strings.EqualFold(req.Sha256, hex.EncodeToString(h.Sum(nil))) {
		return nil, errs.New(errs.CodeFileChecksum, "服务端重算 sha256 与提交值不一致")
	}
	if err := checkMagic(tmpPath, ext); err != nil {
		return nil, err
	}
	sess := &Session{
		OrigName: req.FileName, Purpose: req.Purpose, SizeBytes: n,
		Sha256: hex.EncodeToString(h.Sum(nil)), BizType: req.BizType, BizID: req.BizID,
	}
	file, dedup, err := s.land(ctx, mineID, userID, sess, tmpPath, n, sess.Sha256, ext)
	if err != nil {
		return nil, err
	}
	return toView(file, dedup), nil
}

// land 去重判定 + 落盘 + 建记录。返回 dedup=true 表示复用了已有物理文件。
func (s *Service) land(ctx context.Context, mineID, userID int64, sess *Session, tmpPath string, size int64, sha, ext string) (*File, bool, error) {
	if exist, err := s.repo.FindBySha(ctx, mineID, sha); err != nil {
		return nil, false, errs.New(errs.CodeInternal, "查询文件去重失败").Wrap(err)
	} else if exist != nil {
		if err := s.repo.IncRef(ctx, exist.ID); err != nil {
			return nil, false, errs.New(errs.CodeInternal, "更新引用计数失败").Wrap(err)
		}
		exist.RefCount++
		return exist, true, nil
	}

	src, err := os.Open(tmpPath)
	if err != nil {
		return nil, false, errs.New(errs.CodeStorageUnavail, "读取合并文件失败").Wrap(err)
	}
	defer func() { _ = src.Close() }()

	key := buildKey(mineID, time.Now(), sha, ext)
	if err := s.store.Put(ctx, key, src, size); err != nil {
		return nil, false, errs.New(errs.CodeStorageUnavail, "写入存储失败，请检查磁盘/对象存储").Wrap(err)
	}

	rec := &File{
		MineID: mineID, StorageKey: key, OrigName: sess.OrigName,
		Ext: strPtr(strings.TrimPrefix(ext, ".")), MimeType: ptrIfNotEmpty(mimeOf(ext)),
		SizeBytes: size, Sha256: sha, RefCount: 1,
		BizType: ptrIfNotEmpty(sess.BizType), BizID: sess.BizID,
		UploadedBy: userID,
	}
	if err := s.repo.Insert(ctx, rec); err != nil {
		// INSERT 失败必须把刚写进去的物理文件删掉，否则留下孤儿文件
		_ = s.store.Delete(ctx, key)
		return nil, false, errs.New(errs.CodeInternal, "写入文件元数据失败").Wrap(err)
	}
	return rec, false, nil
}

// Get 取文件记录（带 mine 隔离）。
func (s *Service) Get(ctx context.Context, mineID, id int64) (*File, error) {
	f, err := s.repo.Get(ctx, mineID, id)
	if errors.Is(err, ErrNotFound) {
		return nil, errs.New(errs.CodeBadParam, "文件不存在或已过期")
	}
	if err != nil {
		return nil, errs.New(errs.CodeInternal, "查询文件失败").Wrap(err)
	}
	return f, nil
}

// Open 打开文件内容。
func (s *Service) Open(ctx context.Context, f *File) (io.ReadCloser, error) {
	rc, err := s.store.Get(ctx, f.StorageKey)
	if errors.Is(err, ErrNotExist) {
		// 「库里有记录、盘上没文件」——4.4.5 点名的失效模式，必须报得清楚
		return nil, errs.New(errs.CodeStorageUnavail, "存储中找不到该文件（记录存在但物理文件缺失），请联系管理员核对备份")
	}
	if err != nil {
		return nil, errs.New(errs.CodeStorageUnavail, "读取文件失败").Wrap(err)
	}
	return rc, nil
}

// SignURL 生成签名下载链接（7.5.5）。本地后端自己签 HMAC，MinIO 用预签名。
func (s *Service) SignURL(ctx context.Context, mineID, id int64, ttl time.Duration) (string, time.Time, error) {
	f, err := s.Get(ctx, mineID, id)
	if err != nil {
		return "", time.Time{}, err
	}
	if ttl <= 0 {
		ttl = s.cfg.SignTTL
	}
	if ttl > 10*time.Minute {
		ttl = 10 * time.Minute // 设计上限 600 s
	}
	exp := time.Now().Add(ttl)
	if direct, err := s.store.Sign(ctx, f.StorageKey, ttl); err == nil && direct != "" {
		return direct, exp, nil
	}
	token := s.signToken(f.ID, f.MineID, exp)
	return fmt.Sprintf("/api/v1/files/%d/download?token=%s", f.ID, token), exp, nil
}

// signToken base64(payload) + "." + HMAC(payload)。
func (s *Service) signToken(fileID, mineID int64, exp time.Time) string {
	payload := fmt.Sprintf("%d:%d:%d", fileID, mineID, exp.Unix())
	mac := hmacSHA256(s.cfg.SignKey, []byte(payload))
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(mac)
}

// OpenByToken 用签名 token 取文件（不再查权限，只查记录与归属）。
func (s *Service) OpenByToken(ctx context.Context, token string) (*File, error) {
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		return nil, errs.New(errs.CodeUnauthenticated, "下载链接无效")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errs.New(errs.CodeUnauthenticated, "下载链接无效")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errs.New(errs.CodeUnauthenticated, "下载链接无效")
	}
	if !hmacEqual(hmacSHA256(s.cfg.SignKey, raw), sig) {
		return nil, errs.New(errs.CodeUnauthenticated, "下载链接签名不合法")
	}
	var fid, mid, exp int64
	if _, err := fmt.Sscanf(string(raw), "%d:%d:%d", &fid, &mid, &exp); err != nil {
		return nil, errs.New(errs.CodeUnauthenticated, "下载链接无效")
	}
	if time.Now().Unix() > exp {
		return nil, errs.New(errs.CodeTokenExpired, "下载链接已过期，请重新获取")
	}
	return s.Get(ctx, mid, fid)
}

// Audit 记录下载行为。
func (s *Service) Audit(ctx context.Context, mineID, userID int64, userName, action string, objectID string) {
	_ = s.repo.Audit(ctx, mineID, userID, userName, action, objectID, nil)
}

// Purge 清理过期会话与到期文件（cron 每小时，4.4.5 / 3.4.5）。
func (s *Service) Purge(ctx context.Context) (sessions int, files int, err error) {
	sessions, err = s.parts.purge(s.cfg.PartTTL)
	if err != nil {
		return sessions, 0, err
	}
	exp, err := s.repo.ListExpired(ctx, time.Now(), 200)
	if err != nil {
		return sessions, 0, err
	}
	for i := range exp {
		if e := s.store.Delete(ctx, exp[i].StorageKey); e != nil && !errors.Is(e, ErrNotExist) {
			continue
		}
		if e := s.repo.SoftDelete(ctx, exp[i].ID); e == nil {
			files++
		}
	}
	return sessions, files, nil
}

// buildKey 存储路径：{mine_id}/{yyyy}/{mm}/{uuid 前 8 位}/{sha256 前 16 位}.{ext}
func buildKey(mineID int64, t time.Time, sha, ext string) string {
	return fmt.Sprintf("%d/%s/%s/%s/%s%s",
		mineID, t.Format("2006"), t.Format("01"), randHex(4), sha[:16], ext)
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand 失败极罕见；退化为时间派生，仍保证唯一性足够
		return fmt.Sprintf("%016x", time.Now().UnixNano())[:n*2]
	}
	return hex.EncodeToString(b)
}

// newUploadID 32 位十六进制会话号。
func newUploadID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func strPtr(s string) *string { return &s }

func ptrIfNotEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// mimeOf 按扩展名给一个保守的 MIME（只用于记录，不参与安全判断）。
func mimeOf(ext string) string {
	switch ext {
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case ".pdf":
		return "application/pdf"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".dxf":
		return "image/vnd.dxf"
	case ".txt", ".dat":
		return "text/plain"
	case ".gltf":
		return "model/gltf+json"
	case ".glb":
		return "model/gltf-binary"
	default:
		return "application/octet-stream"
	}
}
