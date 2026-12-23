// section_service.go 断面系列的创建与切制、轮廓编辑、尖灭、外推
// （F-C13 / F-C14 / F-C15，API-110 / 111 / 112 / 113 / 114）。
//
// 切制的基本几何（本文件唯一需要"自己想"的地方，写清楚省得后人误改）：
//
//	断面方位角 A 是断面线在平面图上的走向；断面沿其**法向**按间距排列。
//	桩号 = 自项目范围中心起算、沿法向的距离（正方向为 A+90°）。
//	每条断面的位置线：过 P(桩号)、沿 A 方向、两端各延伸半个跨度。
//
// 为什么用项目范围的跨度定线长：断面必须"切穿矿体"。线太短会切不到边部矿体，
// 该断面面积偏小，两断面之间的体积就少一块——而且从计算书上完全看不出来
// （面积、间距、公式全对，只是那条线压根没画到矿体边缘）。所以取项目范围
// 在断面走向上的投影跨度再留 10% 余量，宁长不短。
//
// 精度上的一条硬规矩：断面线 z 一律写 0。断面是竖直平面，用一条水平线定位
// 已经足够；z 若不是 0，ST_Distance 会开始受高程差影响，而设计要求的是
// **平面垂直距离**。
package reserve

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/daoyuntech/webmine/internal/platform/task"
	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// ===== 结果类型 =====

// SectionSeriesResult 创建系列的结果（API-110）。
type SectionSeriesResult struct {
	Series    *SectionSeries `json:"series"`
	Sections  []Section      `json:"sections"`
	Extent    *ProjectExtent `json:"extent"`
	TaskID    int64          `json:"taskId,omitempty"`
	Warnings  []string       `json:"warnings"`
	ElapsedMs int64          `json:"elapsedMs"`
}

// SectionDetail 断面详情（PG-47：轮廓 + 尖灭 + 外推）。
type SectionDetail struct {
	Section  *Section         `json:"section"`
	Series   *SectionSeries   `json:"series,omitempty"`
	Polygons []SectionPolygon `json:"polygons"`
	Tapers   []SectionTaper   `json:"tapers"`
	Extreps  []SectionExtrap  `json:"extreps"`
}

// PolygonStatView 保存轮廓后的逐条回执（API-112 响应）。
type PolygonStatView struct {
	PolygonNo       string  `json:"polygonNo"`
	Kind            string  `json:"kind"`
	AreaValue       float64 `json:"areaValue"`
	VertexCount     int     `json:"vertexCount"`
	IsClosed        bool    `json:"isClosed"`
	IsSelfIntersect bool    `json:"isSelfIntersect"`
}

// SectionPolygonSaveResult 保存轮廓的结果（API-112）。
type SectionPolygonSaveResult struct {
	SectionID    int64             `json:"sectionId"`
	Polygons     []PolygonStatView `json:"polygons"`
	TotalArea    float64           `json:"totalArea"`
	PolygonCount int               `json:"polygonCount"`
	IsClosed     bool              `json:"isClosed"`
	Version      int               `json:"version"`
}

// ===== 断面系列（API-110）=====

// CreateSectionSeries 创建断面系列并按桩号切制断面线。
func (s *Service) CreateSectionSeries(ctx context.Context, mineID, userID int64, in SectionSeriesCreateInput) (*SectionSeriesResult, error) {
	start := time.Now()
	n, e := ValidateSectionSeries(&in)
	if e != nil {
		return nil, e
	}
	if ok, err := s.repo.ProjectExists(ctx, mineID, in.ProjectID); err != nil {
		return nil, err
	} else if !ok {
		return nil, errBadParam("项目不存在或不属于该矿山")
	}

	// ① 锁输入：没有版本号就切断面，等于不知道切的是哪一版数据（BR-01）。
	ver, err := s.repo.VersionInfoGet(ctx, mineID, in.DatasetVersionID)
	if err != nil {
		return nil, notFoundOr(err, "数据集版本不存在或不属于该矿山")
	}
	if s.guard != nil && strings.TrimSpace(in.ManifestHash) != "" {
		cur, gerr := s.guard.HashByVersion(ctx, mineID, in.DatasetVersionID)
		if gerr != nil {
			return nil, gerr
		}
		if cur != "" && cur != strings.TrimSpace(in.ManifestHash) {
			return nil, errs.New(errs.CodeInputChanged, fmt.Sprintf(
				"数据集版本 v%d 的内容在本次切制期间已变更（manifest %s ≠ 提交时 %s），请重新获取输入凭据",
				ver.VersionNo, cur, in.ManifestHash))
		}
	}

	// ② 项目范围：有块段用块段边界，没有就用矿段关联钻孔的孔口。
	extent, err := s.repo.ExtentFromBlocks(ctx, mineID, in.ProjectID)
	if err != nil {
		return nil, err
	}
	warnings := make([]string, 0, 3)
	if extent == nil {
		extent, err = s.repo.ExtentFromHoles(ctx, mineID, in.ProjectID)
		if err != nil {
			return nil, err
		}
		if extent != nil {
			warnings = append(warnings,
				"项目还没有块段边界，断面范围按钻孔孔口的包络框确定；块段划好之后建议重建系列")
		}
	}
	if extent == nil {
		return nil, errBadParam("项目内既没有块段边界也没有钻孔，无法确定断面范围：请先圈矿或导入钻孔")
	}

	// ③ 线长：范围在断面走向上的投影跨度 × 1.1 + 10 m 余量。
	centerE := (extent.MinE + extent.MaxE) / 2
	centerN := (extent.MinN + extent.MaxN) / 2
	dirE, dirN := unitVector(in.Azimuth)
	halfLen := halfSpanAlong(extent, centerE, centerN, dirE, dirN) * 1.1
	if halfLen < 10 {
		halfLen = 10 // 极小范围（几个点）时至少 20 m 长，否则线短到 ST_Distance 都没意义
	}

	// ④ 逐桩号生成位置线。
	rows := make([]SectionRow, 0, n)
	normalE, normalN := unitVector(in.Azimuth + 90)
	for i := 0; i < n; i++ {
		station := in.StartStation + float64(i)*in.Spacing
		pe := centerE + station*normalE
		pn := centerN + station*normalN
		wkt := fmt.Sprintf("LINESTRING(%s %s 0, %s %s 0)",
			num6(pe-halfLen*dirE), num6(pn-halfLen*dirN),
			num6(pe+halfLen*dirE), num6(pn+halfLen*dirN))
		rows = append(rows, SectionRow{
			SectionNo:    sectionNoOf(station),
			Station:      round3(station),
			TraceWKT:     wkt,
			Azimuth:      in.Azimuth,
			CutThickness: in.CutThickness,
		})
	}

	res := &SectionSeriesResult{Extent: extent, Warnings: warnings}

	var created *SectionSeries
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		code := strings.TrimSpace(in.Code)
		if code == "" {
			next, cerr := s.repo.SeriesNextCode(ctx, tx, mineID, in.ProjectID)
			if cerr != nil {
				return cerr
			}
			code = next
		} else {
			taken, cerr := s.repo.SeriesCodeTaken(ctx, tx, mineID, in.ProjectID, code, 0)
			if cerr != nil {
				return cerr
			}
			if taken {
				return errs.New(errs.CodeCodeDup, fmt.Sprintf("断面系列编码 %s 已存在", code))
			}
		}
		created = &SectionSeries{
			MineID:        mineID,
			ProjectID:     in.ProjectID,
			Code:          code,
			Name:          in.Name,
			DirectionMode: in.DirectionMode,
			Azimuth:       in.Azimuth,
			Spacing:       in.Spacing,
			StartStation:  f64ptr(in.StartStation),
			EndStation:    f64ptr(in.EndStation),
			CutThickness:  in.CutThickness,
			LevelID:       in.LevelID,
			SectionCount:  n,
			CreatedBy:     userID,
		}
		if cerr := s.repo.SeriesInsert(ctx, tx, created); cerr != nil {
			if isUniqueViolation(cerr) {
				return errs.New(errs.CodeCodeDup, fmt.Sprintf("断面系列编码 %s 已存在，请换一个", code))
			}
			return cerr
		}
		ids, cerr := s.repo.SectionInsertBatch(ctx, tx, mineID, created.ID, rows)
		if cerr != nil {
			return cerr
		}
		if len(ids) != len(rows) {
			return fmt.Errorf("断面批量插入返回 %d 个 id，期望 %d 个", len(ids), len(rows))
		}
		if err := s.repo.SeriesSetCount(ctx, tx, created.ID, len(ids)); err != nil {
			return err
		}
		var recordErr error
		res.TaskID, recordErr = s.recordResult(ctx, tx, in.ProjectID, "res.section.build", "断面系列切制", in, task.Result{Kind: "entity", Table: "res_section_series", ID: &created.ID})
		return recordErr
	})
	if err != nil {
		return nil, err
	}

	sections, err := s.repo.SectionListBySeries(ctx, mineID, created.ID)
	if err != nil {
		return nil, err
	}
	res.Series = created
	res.Sections = sections
	res.ElapsedMs = time.Since(start).Milliseconds()

	if in.DirectionMode == SectionDirectionAzimuth {
		warnings = append(warnings, fmt.Sprintf(
			"断面按方位 %v° 等间距切制，桩号区间 %v~%v、间距 %v m，共 %d 条",
			in.Azimuth, in.StartStation, in.EndStation, in.Spacing, len(sections)))
	}
	res.Warnings = warnings

	return res, nil
}

// ListSectionSeries 项目下的断面系列（PG-46 列表）。
//
// 设计没给这条 API（只有 API-110 的 POST），但页面必须有列表入口；
// 与块段那边补 GET /reserve/calc-chains 同理。
func (s *Service) ListSectionSeries(ctx context.Context, mineID, projectID int64) ([]SectionSeriesView, error) {
	return s.repo.SeriesList(ctx, mineID, projectID)
}

// ListSections 系列下的断面（API-111）。
func (s *Service) ListSections(ctx context.Context, mineID, seriesID int64) ([]Section, error) {
	if seriesID <= 0 {
		return nil, errBadParam("必须指定断面系列（seriesId）")
	}
	return s.repo.SectionListBySeries(ctx, mineID, seriesID)
}

// GetSection 断面详情（API-111 的详情形态；PG-47 编辑页用）。
func (s *Service) GetSection(ctx context.Context, mineID, id int64) (*SectionDetail, error) {
	sec, err := s.repo.SectionGet(ctx, mineID, id)
	if err != nil {
		return nil, notFoundOr(err, "断面不存在或不属于该矿山")
	}
	polys, err := s.repo.PolygonListBySection(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	tapers, err := s.repo.TaperListBySection(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	extreps, err := s.repo.ExtrapListBySection(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	series, err := s.repo.SeriesGet(ctx, mineID, sec.SeriesID)
	if err != nil && err != ErrNotFound {
		return nil, err
	}
	if polys == nil {
		polys = []SectionPolygon{}
	}
	if tapers == nil {
		tapers = []SectionTaper{}
	}
	if extreps == nil {
		extreps = []SectionExtrap{}
	}
	return &SectionDetail{Section: sec, Series: series, Polygons: polys, Tapers: tapers, Extreps: extreps}, nil
}

// ===== 轮廓编辑（API-112）=====

// SaveSectionPolygons 保存断面轮廓（全量覆盖）。
//
// 三道几何关，每一道都对应一个具体的历史事故：
//
//	① 顶点数 ≥ 4（含闭合点）——三点或两点构不成多边形，算出的面积是 0，
//	   而 0 面积断面会让整段体积消失（公式照样"正确"）；
//	② ST_IsValid——自交的轮廓 ST_Area 仍然给一个数（正负相消后的残值），
//	   用它算储量会得到一个"看起来正常"的小值；
//	③ ST_Area 与鞋带面积一致（≤ 1e-4 m²）——不一致说明坐标顺序/绕向有问题，
//	   或前端把 U/V 传反了（那样面积数值不变但断面形状是镜像的）。
func (s *Service) SaveSectionPolygons(ctx context.Context, mineID, userID, sectionID int64, in SectionPolygonsInput) (*SectionPolygonSaveResult, error) {
	if e := ValidateSectionPolygons(&in); e != nil {
		return nil, e
	}
	sec, err := s.repo.SectionGet(ctx, mineID, sectionID)
	if err != nil {
		return nil, notFoundOr(err, "断面不存在或不属于该矿山")
	}
	if sec.Version != in.Version {
		return nil, errs.New(errs.CodeVersionLocked, fmt.Sprintf(
			"该断面已被他人修改（当前版本 %d，提交版本 %d），请刷新后重做", sec.Version, in.Version))
	}

	rows := make([]PolygonInsertRow, 0, len(in.Polygons))
	views := make([]PolygonStatView, 0, len(in.Polygons))
	var oreArea, wasteArea float64
	isExtrap := false

	for _, p := range in.Polygons {
		wkt := PolygonWKT(p.Coordinates)
		stat, cerr := s.repo.WKTPolygonCheck(ctx, wkt)
		if cerr != nil {
			return nil, cerr
		}
		if stat.VertexCount < 4 {
			return nil, errs.New(errs.CodeSectionOpen, fmt.Sprintf(
				"轮廓 %s 顶点数 %d 不足（闭合后至少 4 个）：请至少画 3 个不同的点", p.PolygonNo, stat.VertexCount))
		}
		if !stat.IsValid {
			return nil, errs.New(errs.CodeSectionSelfInt, fmt.Sprintf(
				"轮廓 %s 几何无效（%s）：多为自交或绕向混乱，请调整节点顺序后重画",
				p.PolygonNo, strings.TrimSpace(stat.InvalidReason)))
		}
		signed := calc.ShoelaceSignedArea(toPoint2D(p.Coordinates))
		if math.Abs(math.Abs(signed)-stat.Area) > 1e-4 {
			return nil, errs.New(errs.CodeSectionSelfInt, fmt.Sprintf(
				"轮廓 %s 的鞋带面积 %.6f 与库内 ST_Area %.6f 相差超过 0.0001 m²：请检查顶点顺序或坐标是否传反（U/V 互换）",
				p.PolygonNo, math.Abs(signed), stat.Area))
		}
		switch p.Kind {
		case PolygonKindOre:
			oreArea += stat.Area
		case PolygonKindWaste:
			wasteArea += stat.Area
		}
		if p.IsExtrapolated {
			isExtrap = true
		}
		rows = append(rows, PolygonInsertRow{
			PolygonNo:       p.PolygonNo,
			Kind:            p.Kind,
			WKT:             wkt,
			AreaValue:       stat.Area,
			VertexCount:     stat.VertexCount,
			IsClosed:        true, // 服务端已自动闭合
			IsExtrapolated:  p.IsExtrapolated,
			SourceSegmentID: p.SourceSegmentID,
		})
		views = append(views, PolygonStatView{
			PolygonNo: p.PolygonNo, Kind: p.Kind, AreaValue: round6(stat.Area),
			VertexCount: stat.VertexCount, IsClosed: true, IsSelfIntersect: false,
		})
	}

	// 夹石扣减后的净面积：这是断面法真正用的面积（ALG-11 步骤 7）。
	netArea := oreArea - wasteArea
	if netArea < 0 {
		return nil, errs.New(errs.CodeSectionSelfInt, fmt.Sprintf(
			"夹石面积 %.2f m² 大于矿体面积 %.2f m²，净面积为负：请检查是否把矿体与夹石标反了",
			wasteArea, oreArea))
	}
	closed := len(rows) > 0

	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if derr := s.repo.PolygonSoftDeleteBySection(ctx, tx, mineID, sectionID, userID); derr != nil {
			return derr
		}
		if _, ierr := s.repo.PolygonInsertBatch(ctx, tx, mineID, sectionID, userID, rows); ierr != nil {
			if isUniqueViolation(ierr) {
				return errs.New(errs.CodeCodeDup, "同一断面内轮廓编号重复，请刷新后重试")
			}
			return ierr
		}
		return s.repo.SectionUpdateSummary(ctx, tx, sectionID, netArea, len(rows), closed,
			sec.IsExtrapolated || isExtrap, in.Version)
	})
	if err != nil {
		if err == errVersionConflict {
			return nil, errs.New(errs.CodeVersionLocked, "该断面已被他人修改，请刷新后重做")
		}
		return nil, err
	}

	return &SectionPolygonSaveResult{
		SectionID:    sectionID,
		Polygons:     views,
		TotalArea:    round6(netArea),
		PolygonCount: len(rows),
		IsClosed:     closed,
		Version:      in.Version + 1,
	}, nil
}

// ===== 尖灭（API-113）=====

// AddSectionTaper 记录尖灭（到点 / 到线）。
//
// 尖灭是挂到**轮廓**上的，不是断面上：同一个断面可能有两块矿体，
// 只有其中一块在端部尖灭。挂到断面上会让"尖灭依据"无法对应到具体轮廓。
func (s *Service) AddSectionTaper(ctx context.Context, mineID, userID, sectionID int64, in SectionTaperInput) (*SectionTaper, error) {
	if e := ValidateSectionTaper(&in); e != nil {
		return nil, e
	}
	sec, err := s.repo.SectionGet(ctx, mineID, sectionID)
	if err != nil {
		return nil, notFoundOr(err, "断面不存在或不属于该矿山")
	}
	poly, err := s.repo.PolygonGet(ctx, mineID, sectionID, in.PolygonID)
	if err != nil {
		return nil, notFoundOr(err, "轮廓不存在或不属于该断面")
	}

	before := 0.0
	if poly.AreaValue != nil {
		before = *poly.AreaValue
	}
	after := before
	if in.AreaAfter != nil {
		after = *in.AreaAfter
	} else if in.TaperType == TaperTypePoint {
		// 尖灭到点时面积必然趋近 0；不给 areaAfter 就按 0 记，
		// 让用户在报告里能看到"这个轮廓是尖灭的"。
		after = 0
	}
	if after > before {
		return nil, badParamf("尖灭后面积 %.2f m² 大于尖灭前 %.2f m²：尖灭只会让面积变小", after, before)
	}

	t := &SectionTaper{
		MineID: mineID, SectionPolygonID: poly.ID,
		TaperType: in.TaperType, TaperObjectID: in.TaperObjectID,
		BasisType: in.BasisType, AreaBefore: f64ptr(before), AreaAfter: f64ptr(after),
		CreatedBy: userID,
	}
	if in.TaperPoint != nil {
		t.TaperPointWKT = fmt.Sprintf("POINT(%s %s 0)", num6(in.TaperPoint[0]), num6(in.TaperPoint[1]))
	}
	id, err := s.repo.TaperInsert(ctx, nil, t)
	if err != nil {
		return nil, err
	}
	t.ID = id
	t.CreatedAt = time.Now()
	_ = sec // 断面已校验归属；尖灭不改断面本身的面积（面积由轮廓覆盖保存时重算）
	return t, nil
}

// ===== 外推（API-114）=====

// AddSectionExtrap 记录外推（距离上限按工程间距 × 倍数拦截）。
func (s *Service) AddSectionExtrap(ctx context.Context, mineID, userID, sectionID int64, in SectionExtrapInput) (*SectionExtrap, error) {
	sec, err := s.repo.SectionGet(ctx, mineID, sectionID)
	if err != nil {
		return nil, notFoundOr(err, "断面不存在或不属于该矿山")
	}
	series, err := s.repo.SeriesGet(ctx, mineID, sec.SeriesID)
	if err != nil {
		return nil, notFoundOr(err, "断面所属系列不存在")
	}
	// 外推距离上限 = 工程间距 × 倍数（sys_setting: reserve.extrapMaxRatio，默认 2.0，TBD-02）。
	ratio := s.repo.SettingFloat(ctx, mineID, "reserve.extrapMaxRatio", 2.0)
	maxDistance := 0.0
	if series.Spacing > 0 {
		maxDistance = series.Spacing * ratio
	}
	if e := ValidateSectionExtrap(&in, maxDistance); e != nil {
		return nil, e
	}

	e := &SectionExtrap{
		MineID: mineID, SectionID: sectionID, ExtrapType: in.ExtrapType,
		Distance: in.Distance, ScaleRatio: in.ScaleRatio,
		Azimuth: in.Azimuth, Dip: in.Dip, VolumeAdded: in.VolumeAdded,
		CreatedBy: userID,
	}
	if strings.TrimSpace(in.BasisType) != "" {
		b := strings.TrimSpace(in.BasisType)
		e.BasisType = &b
	}
	id, err := s.repo.ExtrapInsert(ctx, nil, e)
	if err != nil {
		return nil, err
	}
	if err := s.repo.SectionSetExtrapolated(ctx, nil, sectionID); err != nil {
		return nil, err
	}
	e.ID = id
	e.CreatedAt = time.Now()
	return e, nil
}

// ===== 几何小工具 =====

// unitVector 方位角 → 单位向量（E, N）。
//
// 方位角从正北顺时针计：A=0 → (0,1) 正北；A=90 → (1,0) 正东。
// 写成 (sin A, cos A) 而不是 (cos A, sin A)——后者是数学极角，
// 用它算出来的断面会整体转 90°，而平面图上看起来"还是条线"，极难发现。
func unitVector(azimuthDeg float64) (e, n float64) {
	rad := azimuthDeg * math.Pi / 180
	return math.Sin(rad), math.Cos(rad)
}

// halfSpanAlong 项目范围中心到四个角在给定方向上的最大投影（半跨度）。
func halfSpanAlong(ext *ProjectExtent, ce, cn, dirE, dirN float64) float64 {
	corners := [4][2]float64{
		{ext.MinE, ext.MinN}, {ext.MaxE, ext.MinN},
		{ext.MinE, ext.MaxN}, {ext.MaxE, ext.MaxN},
	}
	var maxAbs float64
	for _, c := range corners {
		d := (c[0]-ce)*dirE + (c[1]-cn)*dirN
		if a := math.Abs(d); a > maxAbs {
			maxAbs = a
		}
	}
	return maxAbs
}

// sectionNoOf 桩号 → 断面号。
//
// 只保留到 3 位小数并去掉多余的 0：0 → "0线"，50 → "50线"，-12.5 → "-12.5线"。
// 用 %g 而不是 %f 是为了避免 "50.000线" 这种把表格撑得很宽的写法。
func sectionNoOf(station float64) string {
	v := round3(station)
	s := strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.3f", v), "0"), ".")
	if s == "-0" {
		s = "0"
	}
	return s + sectionNoSuffix
}
