// Package httpx 文件上传下载接入层（7.5）。
package httpx

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/kernel/response"
	"github.com/daoyuntech/webmine/internal/platform"
	"github.com/daoyuntech/webmine/internal/platform/file"
)

// FileHandler 文件接口。
type FileHandler struct {
	svc      *file.Service
	auth     platform.AuthService
	maxBody  int64
	signTTLS time.Duration
}

// NewFileHandler 构造。
func NewFileHandler(svc *file.Service, auth platform.AuthService, maxBodyMB int, signTTLSec int) *FileHandler {
	if maxBodyMB <= 0 {
		maxBodyMB = 512
	}
	if signTTLSec <= 0 {
		signTTLSec = 300
	}
	return &FileHandler{
		svc: svc, auth: auth,
		maxBody:  int64(maxBodyMB) << 20,
		signTTLS: time.Duration(signTTLSec) * time.Second,
	}
}

// Init POST /api/v1/files/init —— 大文件分片初始化（7.5.1）。
func (h *FileHandler) Init(c *gin.Context) {
	var req struct {
		FileName    string `json:"fileName"`
		SizeBytes   int64  `json:"sizeBytes"`
		Sha256      string `json:"sha256"`
		Purpose     string `json:"purpose"`
		ContentType string `json:"contentType"`
		BizType     string `json:"bizType"`
		BizID       *int64 `json:"bizId"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		failWith(c, errs.New(errs.CodeBadParam, "请求体解析失败"))
		return
	}
	res, err := h.svc.Init(c.Request.Context(), MineIDOf(c), UserIDOf(c), file.InitReq{
		FileName: req.FileName, SizeBytes: req.SizeBytes, Sha256: req.Sha256,
		Purpose: req.Purpose, ContentType: req.ContentType, BizType: req.BizType, BizID: req.BizID,
	})
	if err != nil {
		failWith(c, asErr(err))
		return
	}
	// 去重命中：直接告知已完成，前端可跳过整个上传
	if res.UploadID == "" && res.FileID > 0 {
		status, body := response.OK(c.GetString("requestID"), gin.H{"fileId": res.FileID, "status": "ready", "dedup": true})
		c.JSON(status, body)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"data": res,
		"meta": response.Meta{RequestID: c.GetString("requestID"), ServerTime: time.Now().UTC().Format(time.RFC3339)},
	})
}

// PutPart PUT /api/v1/files/:uploadId/parts/:partNo —— 上报一个分片（7.5.2）。
func (h *FileHandler) PutPart(c *gin.Context) {
	uploadID := c.Param("id")
	partNo, err := strconv.Atoi(c.Param("partNo"))
	if err != nil || partNo < 1 {
		failWith(c, errs.New(errs.CodeBadParam, "partNo 必须是正整数"))
		return
	}
	// 单请求体硬上限：分片本身不该超过 partSize，略放宽 1 MB 给 multipart 边界
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, h.maxBody)
	res, err := h.svc.PutPart(c.Request.Context(), MineIDOf(c), uploadID, partNo,
		c.Request.Body, c.GetHeader("X-Part-Sha256"))
	if err != nil {
		failWith(c, asErr(err))
		return
	}
	status, body := response.OK(c.GetString("requestID"), res)
	c.JSON(status, body)
}

// Complete POST /api/v1/files/:uploadId/actions/complete —— 合并并落库（7.5.3）。
func (h *FileHandler) Complete(c *gin.Context) {
	uploadID := c.Param("id")
	v, err := h.svc.Complete(c.Request.Context(), MineIDOf(c), UserIDOf(c), uploadID)
	if err != nil {
		failWith(c, asErr(err))
		return
	}
	status, body := response.OK(c.GetString("requestID"), v)
	c.JSON(status, body)
}

// Direct POST /api/v1/files —— 小文件直传（7.5.4，≤ 8 MB）。
func (h *FileHandler) Direct(c *gin.Context) {
	// 外层只管「整包别无限大」，具体到 8 MB 的判定交给 Service（那里才知道 purpose 的上限），
	// 否则 8 MB+头域就超了 MaxBytesReader，会把 90004 错报成 90005。
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, h.maxBody)
	// 用流式 multipart，避免 gin 把整包读进内存
	mr, err := c.Request.MultipartReader()
	if err != nil {
		failWith(c, errs.New(errs.CodeBadParam, "请使用 multipart/form-data 上传"))
		return
	}
	var (
		got      bool
		origName string
		content  io.Reader
		fields   = map[string]string{}
	)
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			failWith(c, errs.New(errs.CodeBadParam, "解析上传内容失败").Wrap(err))
			return
		}
		if part.FormName() == "file" {
			got = true
			origName = part.FileName()
			content = part
			// 必须先把 file 之前的小字段读完：multipart 是顺序流，读完 file 就换不了 part 了。
			// 因此约定普通字段放在 file 之前（7.5.4 的前端表单即此顺序）。
			break
		}
		// 普通字段：限制 1 KB，防止有人拿字段当文件传
		buf, _ := io.ReadAll(io.LimitReader(part, 1024))
		fields[part.FormName()] = string(buf)
		_ = part.Close()
	}
	if !got || content == nil {
		failWith(c, errs.New(errs.CodeBadParam, "缺少 file 字段（purpose 等普通字段需放在 file 之前）"))
		return
	}
	v, err := h.svc.Direct(c.Request.Context(), MineIDOf(c), UserIDOf(c), file.InitReq{
		FileName: origName, Purpose: fields["purpose"], BizType: fields["bizType"], Sha256: fields["sha256"],
	}, content)
	if err != nil {
		failWith(c, asErr(err))
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"data": v,
		"meta": response.Meta{RequestID: c.GetString("requestID"), ServerTime: time.Now().UTC().Format(time.RFC3339)},
	})
}

// SignURL GET /api/v1/files/:id/actions/sign-url —— 临时外链（7.5.5）。
func (h *FileHandler) SignURL(c *gin.Context) {
	id, ok := paramID(c)
	if !ok {
		failWith(c, errs.New(errs.CodeBadParam, "文件 id 不合法"))
		return
	}
	ttl := h.signTTLS
	if v := c.Query("ttlSeconds"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			failWith(c, errs.New(errs.CodeBadParam, "ttlSeconds 必须是正整数"))
			return
		}
		if n > 600 {
			n = 600
		}
		ttl = time.Duration(n) * time.Second
	}
	url, exp, err := h.svc.SignURL(c.Request.Context(), MineIDOf(c), id, ttl)
	if err != nil {
		failWith(c, asErr(err))
		return
	}
	status, body := response.OK(c.GetString("requestID"), gin.H{
		"url": url, "expiresAt": exp.UTC().Format(time.RFC3339),
	})
	c.JSON(status, body)
}

// Download GET /api/v1/files/:id/download —— 直接下载（3.4.5）。
//
// 两条通路：
//   - 带 ?token=  签名链接，只校验签名与过期（不查权限，链接本身就是凭证）；
//   - 带 Bearer  + X-Mine-Id  走常规鉴权（登录 + 矿山授权），用于前端已知 id 的直下。
//
// 绝不暴露物理路径；一律流式写出，支持 Range 与 ETag（http.ServeContent）。
func (h *FileHandler) Download(c *gin.Context) {
	ctx := c.Request.Context()
	var (
		f        *file.File
		err      error
		auditMe  bool
		userID   int64
		userName string
		mineID   int64
	)
	if token := c.Query("token"); token != "" {
		f, err = h.svc.OpenByToken(ctx, token)
	} else {
		raw := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		if raw == "" || raw == c.GetHeader("Authorization") {
			failWith(c, errs.New(errs.CodeUnauthenticated, "需要登录凭证或签名下载链接"))
			return
		}
		u, verr := h.auth.Verify(ctx, raw)
		if verr != nil {
			failWith(c, asErr(verr))
			return
		}
		mid, perr := strconv.ParseInt(c.GetHeader("X-Mine-Id"), 10, 64)
		if perr != nil || mid <= 0 {
			failWith(c, errs.New(errs.CodeMineDenied, "未指定矿山（X-Mine-Id 缺失）"))
			return
		}
		ok, aerr := h.auth.CanAccessMine(ctx, u.UserID, mid)
		if aerr != nil || !ok {
			failWith(c, errs.New(errs.CodeMineDenied, "未授权访问该矿山"))
			return
		}
		id, _ := paramID(c)
		f, err = h.svc.Get(ctx, mid, id)
		auditMe, userID, userName, mineID = true, u.UserID, u.Username, mid
	}
	if err != nil {
		failWith(c, asErr(err))
		return
	}
	rc, err := h.svc.Open(ctx, f)
	if err != nil {
		failWith(c, asErr(err))
		return
	}
	defer func() { _ = rc.Close() }()

	if auditMe {
		h.svc.Audit(ctx, mineID, userID, userName, "file.download", strconv.FormatInt(f.ID, 10))
	}
	c.Header("Content-Disposition", contentDisposition(f.OrigName))
	c.Header("ETag", `"`+f.Sha256[:16]+`"`)
	c.Header("X-Content-Type-Options", "nosniff")
	if f.MimeType != nil && *f.MimeType != "" {
		c.Header("Content-Type", *f.MimeType)
	}
	// ServeContent 负责 Range / If-None-Match / 206，顺手把 ETag 304 也做了
	rs, ok := rc.(io.ReadSeeker)
	if !ok {
		// MinIO 的 Object 支持 Seek；万一后端不支持就退化为全量直写
		c.Header("Content-Length", strconv.FormatInt(f.SizeBytes, 10))
		c.Status(http.StatusOK)
		_, _ = io.Copy(c.Writer, rc)
		return
	}
	http.ServeContent(c.Writer, c.Request, f.OrigName, f.CreatedAt, rs)
}

// contentDisposition 兼容中文文件名：给 ASCII 回退名 + RFC 5987 的 UTF-8 名。
func contentDisposition(name string) string {
	ascii := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7E || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	return `attachment; filename="` + ascii + `"; filename*=UTF-8''` + urlEscape(name)
}

func urlEscape(s string) string {
	// 只保留 RFC 3986 unreserved，其余百分号编码
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteString("%")
		const hex = "0123456789ABCDEF"
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&0x0f])
	}
	return b.String()
}

func failWith(c *gin.Context, e *errs.Error) {
	status, body := response.Fail(c.GetString("requestID"), e)
	c.JSON(status, body)
}
