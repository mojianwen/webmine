// pointset_service.go 点集管理（M4 / F-D01 规则①②）：
// 导入 → 解析 → 点号补全 → 平面去重 → 异常标记 → 落库。
//
// 为什么"去重后还要按点号去一次重"：
//
//	srf_point 的唯一键是 (point_set_id, point_no)。CASS 导出里偶尔出现"同一个点号
//	在两个位置各测了一次"（补测后忘了删旧点），如果只按坐标去重，落库时会被
//	ON CONFLICT 静默合并成一条——导入响应说"500 点"，库里只有 498 条，而且少的
//	是哪两条没人知道。这里显式按"最后一条覆盖"合并并计入 merged，让数字对得上。
package surface

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
	"github.com/daoyuntech/webmine/pkg/geom"
)

// ListPointSets 点集列表（项目过滤可选）。
func (s *Service) ListPointSets(ctx context.Context, mineID, projectID int64) ([]PointSetView, error) {
	rows, err := s.repo.PointSetList(ctx, mineID, projectID)
	if err != nil {
		return nil, err
	}
	anomalies, err := s.repo.PointAnomalyCounts(ctx, mineID)
	if err != nil {
		return nil, err
	}
	out := make([]PointSetView, 0, len(rows))
	for i := range rows {
		out = append(out, viewOfPointSet(&rows[i], anomalies[rows[i].ID]))
	}
	return nonNil(out), nil
}

// GetPointSet 点集详情。
func (s *Service) GetPointSet(ctx context.Context, mineID, id int64) (*PointSetView, error) {
	ps, err := s.repo.PointSetGet(ctx, mineID, id)
	if err != nil {
		if err == ErrNotFound {
			return nil, notFound("点集")
		}
		return nil, err
	}
	anomalies, err := s.repo.PointAnomalyCounts(ctx, mineID)
	if err != nil {
		return nil, err
	}
	v := viewOfPointSet(ps, anomalies[id])
	return &v, nil
}

// ListPoints 点预览（最多 5000 条，前端画散点图足够；全量点走构网，不进前端）。
func (s *Service) ListPoints(ctx context.Context, mineID, id int64, limit int) ([]PointView, error) {
	if _, err := s.repo.PointSetGet(ctx, mineID, id); err != nil {
		if err == ErrNotFound {
			return nil, notFound("点集")
		}
		return nil, err
	}
	rows, err := s.repo.PointsPreview(ctx, mineID, id, limit)
	if err != nil {
		return nil, err
	}
	out := make([]PointView, 0, len(rows))
	for _, p := range rows {
		v := PointView{
			No: p.PointNo, E: p.Geom.E, N: p.Geom.N, Z: p.Geom.Z,
			IsAnomaly: p.IsAnomaly,
		}
		if p.PointCode != nil {
			v.Code = *p.PointCode
		}
		if p.AnomalyNote != nil {
			v.Note = *p.AnomalyNote
		}
		out = append(out, v)
	}
	return nonNil(out), nil
}

// DeletePointSet 软删除点集（DTM 若仍引用它，point_set_id 会由外键置空，不阻塞删除）。
func (s *Service) DeletePointSet(ctx context.Context, mineID, id int64) error {
	if err := s.repo.PointSetSoftDelete(ctx, mineID, id); err != nil {
		if err == ErrNotFound {
			return notFound("点集")
		}
		return err
	}
	return nil
}

// ImportPointSet 导入点集。
func (s *Service) ImportPointSet(ctx context.Context, mineID, userID int64, in ImportRequest) (*ImportResult, error) {
	if e := ValidateImport(&in); e != nil {
		return nil, e
	}
	rule := in.DedupeRule
	if rule == "" {
		rule = calc.DedupeAverage
	}
	dist := in.DedupeDist
	if dist == 0 {
		dist = 0.01
	}

	parsed, err := s.parseSource(ctx, mineID, in)
	if err != nil {
		return nil, err
	}
	if len(parsed.Points) > s.cfg.MaxImportRows {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"单次导入上限 %d 行，本文件 %d 行；请拆分文件或调整 geo.maxImportRows",
			s.cfg.MaxImportRows, len(parsed.Points)))
	}

	// 点号补全：CASS 偶尔有空白点号，补 P000001 这类占位号，保证唯一键可用。
	for i := range parsed.Points {
		if strings.TrimSpace(parsed.Points[i].No) == "" {
			parsed.Points[i].No = fmt.Sprintf("P%06d", i+1)
		}
	}

	deduped, stats := calc.DedupeSurfacePoints(parsed.Points, calc.DedupeOptions{Rule: rule, Dist: dist})
	deduped, dupNo := uniquifyByNo(deduped)
	stats.Merged += dupNo
	stats.Output = len(deduped)

	anomalyCount := calc.MarkPointAnomalies(deduped, in.ZMin, in.ZMax)
	zMin, zMax := zRange(deduped)
	valid := len(deduped) - anomalyCount

	ps := &PointSet{
		MineID: mineID, ProjectID: in.ProjectID,
		Code: in.Code, Name: importName(&in),
		SourceType: in.SourceType,
		PointCount: len(parsed.Points), ValidCount: valid,
		ZMin: zMin, ZMax: zMax,
		DedupeRule: rule, DedupeDist: dist,
		SrcFileID: srcFileID(in.FileID),
		CreatedBy: userID, Version: 1,
	}
	points := make([]Point, 0, len(deduped))
	for _, p := range deduped {
		z := p.Z
		row := Point{
			MineID: mineID, PointNo: p.No,
			Geom: geom.PointZ{E: p.E, N: p.N, Z: p.Z}, Elevation: &z,
			IsAnomaly: p.IsAnomaly, Attr: []byte("{}"),
		}
		if p.Code != "" {
			c := p.Code
			row.PointCode = &c
		}
		if p.IsAnomaly && p.Anomaly != "" {
			note := p.Anomaly
			row.AnomalyNote = &note
		}
		points = append(points, row)
	}

	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.repo.PointSetCreate(ctx, tx, ps); err != nil {
			if isUniqueViolation(err) {
				return errs.New(errs.CodeCodeDup, fmt.Sprintf("点集编码 %q 已存在", in.Code))
			}
			return err
		}
		for i := range points {
			points[i].PointSetID = ps.ID
		}
		if err := s.repo.PointInsertBatch(ctx, tx, points); err != nil {
			return err
		}
		return s.repo.PointSetUpdateStats(ctx, tx, ps.ID, ps.PointCount, ps.ValidCount, zMin, zMax)
	})
	if err != nil {
		return nil, err
	}

	return &ImportResult{
		PointSet:     viewOfPointSet(ps, anomalyCount),
		Dedupe:       stats,
		AnomalyCount: anomalyCount,
		SkippedLines: parsed.Skipped,
	}, nil
}

// parseSource 按来源类型取点集。
func (s *Service) parseSource(ctx context.Context, mineID int64, in ImportRequest) (*ParseResult, error) {
	switch in.SourceType {
	case "cass", "csv":
		buf, err := s.readFile(ctx, mineID, in.FileID)
		if err != nil {
			return nil, err
		}
		var res *ParseResult
		if in.SourceType == "cass" {
			res, err = ParseCASS(buf)
		} else {
			res, err = ParseCSV(buf, in.Mapping)
		}
		if err != nil {
			// 解析错误必须落成 60005（400），不能裸抛——裸 error 会被接入层归到
			// 10999「服务器内部错误」，而这明明是"文件第 N 行写错了"，
			// 前端能做的动作是"改文件"，不是"找运维"。原始原因（含行号）进 Details。
			return nil, errs.New(errs.CodeImportParse, "点集文件解析失败").Wrap(err)
		}
		return res, nil

	case "hole_collar":
		holes, err := s.repo.HoleCollars(ctx, mineID, in.DatasetID)
		if err != nil {
			return nil, err
		}
		if len(holes) == 0 {
			return nil, errs.New(errs.CodeBadParam, "该矿区没有钻孔孔口可导入（或指定数据集下没有钻孔）")
		}
		res := &ParseResult{Points: make([]calc.SurfacePoint, 0, len(holes))}
		for _, h := range holes {
			res.Points = append(res.Points, calc.SurfacePoint{No: h.HoleNo, E: h.E, N: h.N, Z: h.Z})
		}
		return res, nil
	}
	return nil, errs.New(errs.CodeImportUnsup, fmt.Sprintf("不支持的来源类型 %q", in.SourceType))
}

// uniquifyByNo 同一文件内点号重复时保留最后一条（与 srf_point 注释"最后一条覆盖"一致）。
//
// 返回保留顺序按"最后一次出现"的位置，merged 是被合并掉的条数。
func uniquifyByNo(pts []calc.SurfacePoint) ([]calc.SurfacePoint, int) {
	last := make(map[string]int, len(pts))
	for i := range pts {
		last[pts[i].No] = i
	}
	if len(last) == len(pts) {
		return pts, 0
	}
	out := make([]calc.SurfacePoint, 0, len(last))
	for i := range pts {
		if last[pts[i].No] == i {
			out = append(out, pts[i])
		}
	}
	return out, len(pts) - len(out)
}

// zRange 计算非异常点的高程范围（全异常时返回 nil，让前端显示"—"而不是 0）。
func zRange(pts []calc.SurfacePoint) (*float64, *float64) {
	var min, max float64
	found := false
	for _, p := range pts {
		if p.IsAnomaly {
			continue
		}
		if !found {
			min, max, found = p.Z, p.Z, true
			continue
		}
		if p.Z < min {
			min = p.Z
		}
		if p.Z > max {
			max = p.Z
		}
	}
	if !found {
		return nil, nil
	}
	return &min, &max
}

// srcFileID 0 表示"不是从文件导入"（从孔口建点集），落库为 NULL。
func srcFileID(id int64) *int64 {
	if id <= 0 {
		return nil
	}
	return &id
}
