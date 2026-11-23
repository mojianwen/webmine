// service.go 表面模型模块（M4）的服务骨架与共享工具。
//
// 分工（与 M1~M3 一致）：
//   - validate.go：纯函数校验，"该报哪个码"；
//   - pointset_service.go：点集导入（解析 → 去重 → 异常标记 → 落库）；
//   - dtm_service.go：构网任务（建记录 → 提交任务 → 三角化 → 分块 → 落库）；
//   - 本文件：依赖注入、DTO、视图转换与"空集合必须是 []"的统一出口。
package surface

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform/file"
	"github.com/daoyuntech/webmine/internal/platform/task"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// Config 运行时参数（来自 config.yaml 的 geo.* 段，避免在代码里写死）。
type Config struct {
	MaxDtmPoints     int64 // 单次构网点数上限
	DtmChunkSize     int   // 每块面数上限
	MaxImportRows    int   // 单次导入行数上限
	ChunkInlineLimit int   // 分块载荷内联上限（字节），超出落对象存储
	// VolumeDiffThreshold 两法（三角网 vs 格网）差异提示阈值（比值，0.03 = 3%）。
	// 取 F-D08 的交付口径，不是 ALG-18 C3 的 0.5%——后者是"同拓扑自检"，
	// 真实场景两期点集不可能同拓扑。
	VolumeDiffThreshold float64
}

// DefaultConfig 与 config.Defaults() 的 geo 段同值。
func DefaultConfig() Config {
	return Config{
		MaxDtmPoints: 5000000, DtmChunkSize: 50000, MaxImportRows: 50000,
		ChunkInlineLimit: defaultChunkInlineLimit, VolumeDiffThreshold: 0.03,
	}
}

// Service 表面模型服务。
type Service struct {
	repo  *Repo
	files *file.Service // 可空：测试与"从孔口建点集"不需要
	tasks *task.Service // 可空：测试里直接同步执行构网
	cfg   Config
}

// NewService 构造服务。
func NewService(repo *Repo) *Service {
	return &Service{repo: repo, cfg: DefaultConfig()}
}

// WithFiles 注入文件服务（读取导入文件）。
func (s *Service) WithFiles(f *file.Service) *Service {
	s.files = f
	return s
}

// WithTask 注入任务服务（构网走异步任务）。
func (s *Service) WithTask(t *task.Service) *Service {
	s.tasks = t
	return s
}

// WithConfig 覆盖运行时参数。
func (s *Service) WithConfig(c Config) *Service {
	if c.MaxDtmPoints > 0 {
		s.cfg.MaxDtmPoints = c.MaxDtmPoints
	}
	if c.DtmChunkSize > 0 {
		s.cfg.DtmChunkSize = c.DtmChunkSize
	}
	if c.MaxImportRows > 0 {
		s.cfg.MaxImportRows = c.MaxImportRows
	}
	if c.ChunkInlineLimit > 0 {
		s.cfg.ChunkInlineLimit = c.ChunkInlineLimit
	}
	if c.VolumeDiffThreshold > 0 {
		s.cfg.VolumeDiffThreshold = c.VolumeDiffThreshold
	}
	return s
}

// maxFileBytes 导入文件读取上限（点集文件 5 万行约 2~3 MB，留足余量的同时防止误传大文件）。
const maxFileBytes = 64 << 20

// ===== 对外 DTO =====

// ImportRequest 点集导入请求。
type ImportRequest struct {
	Code       string         `json:"code"`
	Name       string         `json:"name"`
	ProjectID  *int64         `json:"projectId"`
	SourceType string         `json:"sourceType"` // cass / csv / hole_collar
	FileID     int64          `json:"fileId"`
	DatasetID  int64          `json:"datasetId"` // hole_collar 来源可指定数据集
	Mapping    *ColumnMapping `json:"mapping"`
	DedupeRule string         `json:"dedupeRule"`
	DedupeDist float64        `json:"dedupeDist"`
	ZMin       *float64       `json:"zMin"`
	ZMax       *float64       `json:"zMax"`
}

// ImportResult 点集导入结果（含去重与跳行统计，前端据此提示"合并了多少点"）。
type ImportResult struct {
	PointSet     PointSetView     `json:"pointSet"`
	Dedupe       calc.DedupeStats `json:"dedupe"`
	AnomalyCount int              `json:"anomalyCount"`
	SkippedLines int              `json:"skippedLines"`
}

// BuildRequest DTM 构网请求。
type BuildRequest struct {
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	ProjectID   *int64  `json:"projectId"`
	PointSetID  int64   `json:"pointSetId"`
	Mode        string  `json:"mode"` // scatter / inside
	BoundaryWKT string  `json:"boundaryWkt"`
	MaxEdge     float64 `json:"maxEdge"`
	MinAngle    float64 `json:"minAngle"`
}

// BuildResult 构网受理结果（任务提交后立即返回，前端跳任务中心或轮询 DTM 状态）。
type BuildResult struct {
	DtmID  int64  `json:"dtmId"`
	TaskID int64  `json:"taskId"`
	Status string `json:"status"`
}

// PointView 点预览（不含原始属性 jsonb）。
type PointView struct {
	No        string  `json:"no"`
	Code      string  `json:"code,omitempty"`
	E         float64 `json:"e"`
	N         float64 `json:"n"`
	Z         float64 `json:"z"`
	IsAnomaly bool    `json:"isAnomaly"`
	Note      string  `json:"note,omitempty"`
}

// PreviewResult DTM 预览（合并所有块后的网格，面数有上限）。
type PreviewResult struct {
	Vertices   [][3]float64 `json:"vertices"`
	Faces      [][3]uint32  `json:"faces"`
	ChunkCount int          `json:"chunkCount"`
	Truncated  bool         `json:"truncated"`
}

// DtmMeshResult 三维渲染用的整网网格。
//
// 与 PreviewResult 的区别是"截断语义"：预览允许只回前几块（二维缩略图看得出来接缝就够），
// 三维必须完整——少一块就是地形上凭空缺一只角，看着像数据坏了。所以这里超限直接报错，
// 让调用方去裁剪范围，而不是给一张残缺的山。
//
// 顶点保持**原始工程坐标**（500000 量级），归一化由前端按 frame.ts 做：
// 服务端归一化会让"同一份数据在不同页面原点不同"，而坐标回写必须用原值。
type DtmMeshResult struct {
	DtmID      int64        `json:"dtmId"`
	Code       string       `json:"code"`
	Name       string       `json:"name"`
	VersionNo  int          `json:"versionNo"`
	HasHole    bool         `json:"hasHole"`
	ZMin       *float64     `json:"zMin"`
	ZMax       *float64     `json:"zMax"`
	PointCount int          `json:"pointCount"`
	FaceCount  int64        `json:"faceCount"`
	ChunkCount int          `json:"chunkCount"`
	Vertices   [][3]float64 `json:"vertices"`
	Faces      [][3]uint32  `json:"faces"`
}

// ===== 视图转换 =====

func viewOfPointSet(ps *PointSet, anomaly int) PointSetView {
	return PointSetView{
		ID: ps.ID, ProjectID: ps.ProjectID, Code: ps.Code, Name: ps.Name,
		SourceType: ps.SourceType, PointCount: ps.PointCount, ValidCount: ps.ValidCount,
		Anomaly: anomaly, ZMin: ps.ZMin, ZMax: ps.ZMax,
		DedupeRule: ps.DedupeRule, DedupeDist: ps.DedupeDist,
		SrcFileID: ps.SrcFileID, CreatedAt: ps.CreatedAt,
	}
}

func viewOfDtm(d *Dtm) DtmView {
	params := map[string]any{}
	if len(d.BuildParams) > 0 {
		_ = json.Unmarshal(d.BuildParams, &params)
	}
	// 输入边界可能有几十 KB，不随列表返回；需要审计时从 srf_dtm.boundary 取轮廓。
	delete(params, "boundaryWkt")
	area, _ := params["area"].(float64)
	return DtmView{
		ID: d.ID, ProjectID: d.ProjectID, Code: d.Code, Name: d.Name,
		PointSetID: d.PointSetID, VersionNo: d.VersionNo, BuildMethod: d.BuildMethod,
		PointCount: d.PointCount, FaceCount: d.FaceCount, ChunkCount: d.ChunkCount,
		ZMin: d.ZMin, ZMax: d.ZMax, HasHole: d.HasHole, HoleNote: d.HoleNote,
		Status: d.Status, Area: area, BuildParams: params, CreatedAt: d.CreatedAt,
	}
}

// ===== 共享工具 =====

// notFound 把"查不到"统一折算成 400（与 geo 的口径一致：不区分"不存在"与"不属于本矿"）。
func notFound(what string) *errs.Error {
	return errs.New(errs.CodeBadParam, fmt.Sprintf("%s不存在或不属于该矿山", what))
}

// readFile 读取已上传文件的内容（带大小上限）。
func (s *Service) readFile(ctx context.Context, mineID, fileID int64) ([]byte, error) {
	if s.files == nil {
		return nil, errs.New(errs.CodeInternal, "文件服务未注入，无法读取导入文件")
	}
	f, err := s.files.Get(ctx, mineID, fileID)
	if err != nil {
		return nil, notFound("导入文件")
	}
	rc, err := s.files.Open(ctx, f)
	if err != nil {
		return nil, errs.New(errs.CodeStorageUnavail, "读取导入文件失败").Wrap(err)
	}
	defer rc.Close()

	buf, err := io.ReadAll(io.LimitReader(rc, maxFileBytes+1))
	if err != nil {
		return nil, errs.New(errs.CodeStorageUnavail, "读取导入文件失败").Wrap(err)
	}
	if len(buf) > maxFileBytes {
		return nil, errs.New(errs.CodeFileTooBig, fmt.Sprintf("导入文件超过 %d MB，请拆分后分批导入", maxFileBytes>>20))
	}
	return buf, nil
}

// nowUTC 统一时间（DB 用 timestamptz，Go 侧统一 UTC，避免时区漂移）。
func nowUTC() time.Time { return time.Now().UTC() }
