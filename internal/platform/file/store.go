// Package file 文件与对象存储：Store 抽象、分片上传、去重、签名下载。
//
// 依据《webMine 系统概要设计说明书》3.4.5 / 7.5：
//   - 存储路径 {mine_id}/{yyyy}/{mm}/{uuid 前 8 位}/{sha256 前 16 位}.{ext}，不用客户文件名；
//   - 同 mine 内 sha256 相同视为同一物理文件，引用计数 +1；
//   - 下载一律走鉴权入口，临时外链用 HMAC 签名 URL（TTL 默认 300 s、上限 600 s）；
//   - sys_file 只存完成态：记录存在即代表文件可用，表里没有 status 列（5.x DDL 可查）。
package file

import (
	"context"
	"errors"
	"io"
	"time"
)

// Store 对象存储后端抽象（local / minio 两实现，配置切换）。
//
// 设计 3.4.5 的接口只列了 Put/Get/Delete/Sign，同节的表格又写了 Stat——
// 这里按「表格更具体」实现五个方法，Stat 用于启动自检与孤儿文件核对。
type Store interface {
	Put(ctx context.Context, key string, r io.Reader, size int64) error
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
	Stat(ctx context.Context, key string) (Info, error)
	// Sign 返回后端直链（local 返回空串，由上层改发 HMAC 签名 URL）。
	Sign(ctx context.Context, key string, ttl time.Duration) (string, error)
}

// Info 对象元信息。
type Info struct {
	Size    int64
	ModTime time.Time
}

// ErrNotExist 对象在存储层不存在（区别于「库里有记录、盘上没文件」的失效模式）。
var ErrNotExist = errors.New("file: 存储对象不存在")

// 业务用途白名单（7.5.6）。purpose 决定扩展名白名单与单文件上限。
const (
	PurposeGeoImport    = "geo_import"    // 导入源：.xlsx/.dxf/.dat/.txt，200 MB
	PurposeDrawingFrame = "drawing_frame" // 图框底图：.dxf，50 MB
	PurposeReportExport = "report_export" // 导出产物：.xlsx/.pdf，50 MB
	PurposeSolid        = "solid"         // 巷道实体：.wmb/.gltf/.glb，200 MB
	PurposeDtmChunk     = "dtm_chunk"     // DTM 分块：.wmtin，20 MB
	PurposeOther        = "other"         // 附件/缩略图：.png/.jpg/.pdf，8 MB
)

// purposeRule purpose 的扩展名与大小约束。
type purposeRule struct {
	exts    []string
	maxSize int64
}

var purposeRules = map[string]purposeRule{
	PurposeGeoImport:    {[]string{".xlsx", ".dxf", ".dat", ".txt", ".csv"}, 200 << 20},
	PurposeDrawingFrame: {[]string{".dxf"}, 50 << 20},
	PurposeReportExport: {[]string{".xlsx", ".pdf"}, 50 << 20},
	PurposeSolid:        {[]string{".wmb", ".gltf", ".glb"}, 200 << 20},
	PurposeDtmChunk:     {[]string{".wmtin"}, 20 << 20},
	PurposeOther:        {[]string{".png", ".jpg", ".jpeg", ".pdf"}, 8 << 20},
}

// SmallFileLimit 小文件直传上限（7.5.4：≤ 8 MB 走 POST /files）。
const SmallFileLimit int64 = 8 << 20
