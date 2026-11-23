// composite_service.go 组合样（F-B13 / ALG-06）。
//
// 取数铁律（ALG-07 C7）：只取 topgrade_mode IS NULL OR 'cap' 的样品。
// 写成"不过滤"会把 separate/exclude 的特高品位样品混回来，等于特高品位白做；
// 写成"topgrade_mode IS NULL"会把 cap 掉的样品也丢掉，等于把超限样品的金属量全扔了。
package geo

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// CompositeSchemeCreate 建组合方案入参。
type CompositeSchemeCreate struct {
	DatasetID         int64    `json:"datasetId"`
	Code              string   `json:"code"`
	Name              string   `json:"name"`
	Mode              string   `json:"mode"`
	CompositeLength   float64  `json:"compositeLength"`
	MinValidLength    float64  `json:"minValidLength"`
	AllowCrossLith    bool     `json:"allowCrossLith"`
	AllowCrossSegment bool     `json:"allowCrossSegment"`
	TailMode          string   `json:"tailMode"`
	CutoffSchemeID    *int64   `json:"cutoffSchemeId"`
	ElementCodes      []string `json:"elementCodes"`
}

// CreateCompositeScheme 建组合方案。
func (s *Service) CreateCompositeScheme(ctx context.Context, mineID, userID int64, in CompositeSchemeCreate) (*CompositeScheme, error) {
	if _, err := s.repo.DatasetGet(ctx, mineID, in.DatasetID); err != nil {
		return nil, err
	}
	if e := ValidateCompositeScheme(in.Mode, in.TailMode, in.Code, in.Name,
		in.CompositeLength, in.MinValidLength, in.ElementCodes); e != nil {
		return nil, e
	}
	scheme := &CompositeScheme{
		MineID:            mineID,
		DatasetID:         in.DatasetID,
		Code:              in.Code,
		Name:              in.Name,
		Mode:              in.Mode,
		CompositeLength:   in.CompositeLength,
		MinValidLength:    in.MinValidLength,
		AllowCrossLith:    in.AllowCrossLith,
		AllowCrossSegment: in.AllowCrossSegment,
		TailMode:          in.TailMode,
		CutoffSchemeID:    in.CutoffSchemeID,
		ElementCodes:      StringSlice(in.ElementCodes),
		CreatedBy:         userID,
	}
	if err := s.repo.CompositeSchemeInsert(ctx, scheme); err != nil {
		return nil, WrapUniqueViolation(err, errs.CodeCodeDup, "组合方案编码在数据集内已存在")
	}
	return scheme, nil
}

// ListCompositeSchemes 方案列表。
func (s *Service) ListCompositeSchemes(ctx context.Context, mineID, datasetID int64) ([]CompositeScheme, error) {
	return s.repo.CompositeSchemeList(ctx, mineID, datasetID)
}

// CompositeRunResult 组合结果摘要。
type CompositeRunResult struct {
	SchemeID    int64              `json:"schemeId"`
	VersionID   int64              `json:"versionId"`
	TotalCount  int                `json:"totalCount"`
	HoleCount   int                `json:"holeCount"`
	ShortTail   int                `json:"shortTailCount"`
	DroppedLen  float64            `json:"droppedLength"`
	MetalBefore map[string]float64 `json:"metalBefore"`
	MetalAfter  map[string]float64 `json:"metalAfter"`
}

// RunComposite 执行组合（覆盖写该方案的结果 + 生成新版本）。
func (s *Service) RunComposite(ctx context.Context, mineID, userID, schemeID int64) (*CompositeRunResult, error) {
	scheme, err := s.repo.CompositeSchemeGet(ctx, mineID, schemeID)
	if err != nil {
		return nil, err
	}
	elements := []string(scheme.ElementCodes)
	if len(elements) == 0 {
		return nil, errs.New(errs.CodeBadParam, "组合方案没有指定元素清单")
	}

	// 取数：按孔 + 深度排序，过滤 topgrade_mode（ALG-07 C7）
	type row struct {
		HoleID     int64    `gorm:"column:hole_id"`
		DepthFrom  float64  `gorm:"column:depth_from"`
		DepthTo    float64  `gorm:"column:depth_to"`
		LithCode   *string  `gorm:"column:lith_code"`
		Element    string   `gorm:"column:element_code"`
		GradeValue *float64 `gorm:"column:grade_value"`
	}
	var rows []row
	err = s.repo.DB().WithContext(ctx).Raw(`
		SELECT s.hole_id, s.depth_from, s.depth_to, s.lith_code,
		       g.element_code, g.grade_value
		FROM geo_sample s
		JOIN geo_sample_grade g ON g.sample_id = s.id
		WHERE s.mine_id = ? AND s.dataset_id = ? AND s.deleted_at IS NULL
		  AND (g.topgrade_mode IS NULL OR g.topgrade_mode = 'cap')
		  AND g.element_code = ANY(?::varchar[])
		ORDER BY s.hole_id, s.depth_from`, mineID, scheme.DatasetID, StringSlice(elements)).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errs.New(errs.CodeTrajNoSample, "没有可组合的样品（请确认已导入样品与品位，且未被特高品位剔除）")
	}

	// 按孔分组 → 转 CompositeItem
	byHole := map[int64][]calc.CompositeItem{}
	holeOrder := make([]int64, 0)
	index := map[[2]float64]int{} // (hole, depthFrom) → item 下标
	for _, r := range rows {
		items, ok := byHole[r.HoleID]
		if !ok {
			holeOrder = append(holeOrder, r.HoleID)
		}
		key := [2]float64{float64(r.HoleID), r.DepthFrom}
		if i, exist := index[key]; exist {
			if r.GradeValue != nil {
				items[i].Grades[r.Element] = *r.GradeValue
			}
			byHole[r.HoleID] = items
			continue
		}
		it := calc.CompositeItem{
			DepthFrom: r.DepthFrom, DepthTo: r.DepthTo,
			Grades: map[string]float64{},
		}
		if r.LithCode != nil {
			it.LithCode = *r.LithCode
		}
		if r.GradeValue != nil {
			it.Grades[r.Element] = *r.GradeValue
		}
		byHole[r.HoleID] = append(items, it)
		index[key] = len(items)
	}

	p := calc.CompositeScheme{
		Mode:              "length",
		CompositeLength:   scheme.CompositeLength,
		MinValidLength:    scheme.MinValidLength,
		TailMode:          scheme.TailMode,
		AllowCrossLith:    scheme.AllowCrossLith,
		AllowCrossSegment: scheme.AllowCrossSegment,
		ElementCodes:      elements,
	}

	// 逐孔组合
	all := make([]CompositeSample, 0, 512)
	res := &CompositeRunResult{
		SchemeID: schemeID, HoleCount: len(holeOrder),
		MetalBefore: map[string]float64{}, MetalAfter: map[string]float64{},
	}
	seq := 0
	for _, holeID := range holeOrder {
		r, e := calc.Composite(p, byHole[holeID])
		if e != nil {
			return nil, errs.New(errs.CodeCompositeFail,
				fmt.Sprintf("孔 #%d 组合失败：%v", holeID, e))
		}
		res.ShortTail += r.ShortTailCount
		res.DroppedLen += r.DroppedLength
		for k, v := range r.MetalBefore {
			res.MetalBefore[k] += v
		}
		for k, v := range r.MetalAfter {
			res.MetalAfter[k] += v
		}
		for _, sm := range r.Samples {
			seq++
			grades, _ := json.Marshal(sm.Grades)
			var lith *string
			if sm.LithCode != "" {
				l := sm.LithCode
				lith = &l
			}
			all = append(all, CompositeSample{
				MineID:      mineID,
				SchemeID:    schemeID,
				HoleID:      holeID,
				CompositeNo: fmt.Sprintf("%s-%04d", scheme.Code, seq),
				DepthFrom:   sm.DepthFrom,
				DepthTo:     sm.DepthTo,
				Grades:      grades,
				SampleCount: sm.SampleCount,
				IsTail:      sm.IsTail,
				LithCode:    lith,
			})
		}
	}
	res.TotalCount = len(all)

	// 落库 + 新版本（同事务）
	var newVersionID int64
	txErr := s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if e := s.repo.CompositeSampleReplace(ctx, tx, schemeID, all); e != nil {
			return e
		}
		maxNo, e := s.repo.VersionNextNo(ctx, tx, scheme.DatasetID)
		if e != nil {
			return e
		}
		// 组合样只写结果表，不改事实表 → 水位沿用当前水位即可
		var curSeq int64
		if e := tx.Raw(`SELECT COALESCE(MAX(id),0) FROM geo_dataset_change
			WHERE dataset_id = ?`, scheme.DatasetID).Scan(&curSeq).Error; e != nil {
			return e
		}
		nv := &DatasetVersion{
			MineID:    mineID,
			DatasetID: scheme.DatasetID,
			VersionNo: maxNo,
			ChangeSeq: curSeq,
			Summary: []byte(fmt.Sprintf(
				`{"composite":{"schemeId":%d,"count":%d,"droppedLength":%.3f}}`,
				schemeID, len(all), res.DroppedLen)),
			Note:        fmt.Sprintf("组合样：%s（%d 段）", scheme.Name, len(all)),
			Status:      "committed",
			CommittedBy: userID,
		}
		if e := s.repo.VersionInsert(ctx, tx, nv); e != nil {
			return e
		}
		newVersionID = nv.ID
		if e := s.repo.CompositeSchemeSetResultVersion(ctx, schemeID, nv.ID); e != nil {
			return e
		}
		return s.repo.DatasetSetCurrentVersion(ctx, tx, scheme.DatasetID, nv.ID)
	})
	if txErr != nil {
		return nil, txErr
	}
	res.VersionID = newVersionID
	_ = s.repo.QualityReportMarkStale(ctx, scheme.DatasetID)
	return res, nil
}

// ListCompositeSamples 组合样列表。
func (s *Service) ListCompositeSamples(ctx context.Context, mineID, schemeID, holeID int64, limit int) ([]CompositeSample, error) {
	if _, err := s.repo.CompositeSchemeGet(ctx, mineID, schemeID); err != nil {
		return nil, err
	}
	return s.repo.CompositeSampleList(ctx, schemeID, holeID, limit)
}

// ValidateCompositeScheme 校验组合方案（ck_comp_* 约束的纯函数前置）。
func ValidateCompositeScheme(mode, tailMode, code, name string, compLen, minValid float64, elements []string) *errs.Error {
	if strings.TrimSpace(code) == "" || len(code) > 32 {
		return errBadParam("方案编码必填且不超过 32 位")
	}
	if strings.TrimSpace(name) == "" || len(name) > 128 {
		return errBadParam("方案名称必填且不超过 128 位")
	}
	if mode != "by_cutoff" && mode != "fixed_length" {
		return errBadParam("组合方式必须是 by_cutoff（按圈矿指标）或 fixed_length（按固定长度）")
	}
	if compLen <= 0 {
		return errBadParam("组合长度必须大于 0")
	}
	if minValid <= 0 {
		return errBadParam("最小有效长度必须大于 0")
	}
	if minValid > compLen {
		return errBadParam("最小有效长度（%.3f）不能大于组合长度（%.3f）——两者是两个参数，不能填反", minValid, compLen)
	}
	if tailMode != "merge_prev" && tailMode != "separate" && tailMode != "discard" {
		return errBadParam("残段处理必须是 merge_prev（并入上一段）/ separate（单独成段）/ discard（丢弃）")
	}
	if len(elements) == 0 {
		return errBadParam("参与组合的元素清单不能为空")
	}
	for _, e := range elements {
		if !elementCodePattern.MatchString(e) {
			return errBadParam("元素代号 %q 不合法", e)
		}
	}
	return nil
}
