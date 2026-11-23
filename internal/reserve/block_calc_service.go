// block_calc_service.go 块段计算与块段报告（F-C07/F-C10/F-C12，API-106/108/109）。
//
// 这是整套系统"最贵的 7 条"里占 3 条的一节（ALG-10 三厚度配对、ALG-15 汇总）。
// 三条不可让渡的口径：
//
//	① 三厚度同时输出（BR-18）：Tm / Tv / Th 一个都不能少，否则下游各自补算必然岔开；
//	② 面积与厚度成对（BR-19）：配错体积会错 30%~200%，且从结果上看不出来；
//	③ 吨位用未舍入体积（ALG-10 C5）：先舍入再乘体重每块差 0.01 t，
//	   2 万块段汇总差 200 t，两法对比时会被误判成"算法差异"。
//
// 为什么同步算完再返回（设计要求 202 + taskId）：
// 块段计算是 O(n) 的乘加，万级块段也就百毫秒；异步只会让前端多一次轮询。
// 与主线1 的圈矿同一处理：登记任务记录（前端在任务中心能看到）但直接返回结果。
package reserve

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform/task"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// SoftwareVersion 写进计算链的软件版本（BR-01：少了它结果不可追溯）。
const SoftwareVersion = "1.0.0"

// nearVerticalDipThreshold 近垂直孔的孔倾角阈值（度）。
//
// |孔倾角| ≥ 此值时，沿孔实测长 ≈ 垂直厚度（误差 = 1−cos(90°−|dip|) < 1.6%），
// 块段计算的 measured_avg 厚度应按「垂直厚度」处理，跳过 Tv=Tm/cosα 的换算。
// 否则（斜孔斜穿矿体）沿孔长是真厚度，仍走原换算链。
const nearVerticalDipThreshold = 80.0

// ===== 结果类型 =====

// BlockCalcItem 单块计算结果（API-108 的 items 一行）。
type BlockCalcItem struct {
	BlockID   int64   `json:"blockId"`
	BlockNo   string  `json:"blockNo"`
	BlockName string  `json:"blockName"`
	SegmentNo string  `json:"segmentNo"`
	LevelCode string  `json:"levelCode"`
	AreaValue float64 `json:"areaValue"`
	AreaType  string  `json:"areaType"`

	ThicknessTrue       float64 `json:"thicknessTrue"`
	ThicknessVertical   float64 `json:"thicknessVertical"`
	ThicknessHorizontal float64 `json:"thicknessHorizontal"`
	ThicknessUsed       float64 `json:"thicknessUsed"`
	ThicknessSource     string  `json:"thicknessSource"`

	Volume    float64            `json:"volume"`
	Density   float64            `json:"density"`
	Tonnage   float64            `json:"tonnage"`
	Grades    map[string]float64 `json:"grades"`
	MetalMass map[string]float64 `json:"metalMass"`

	ReserveCategory string `json:"reserveCategory"`
	IsExtrapolated  bool   `json:"isExtrapolated"`
	IsValid         bool   `json:"isValid"`
}

// CalcCategory 分类别小计。
type CalcCategory struct {
	ReserveCategory string  `json:"reserveCategory"`
	BlockCount      int     `json:"blockCount"`
	Volume          float64 `json:"volume"`
	Tonnage         float64 `json:"tonnage"`
	MetalMass       float64 `json:"metalMass"`
	AvgGrade        float64 `json:"avgGrade"`
}

// CalcLevel 按中段小计。
type CalcLevel struct {
	LevelCode  string  `json:"levelCode"`
	BlockCount int     `json:"blockCount"`
	Volume     float64 `json:"volume"`
	Tonnage    float64 `json:"tonnage"`
	MetalMass  float64 `json:"metalMass"`
	AvgGrade   float64 `json:"avgGrade"`
}

// CalcSummary 汇总（ALG-15）。
type CalcSummary struct {
	BlockCount          int                `json:"blockCount"`
	TotalVolume         float64            `json:"totalVolume"`
	TotalTonnage        float64            `json:"totalTonnage"`
	AvgGrade            float64            `json:"avgGrade"`
	MetalMass           map[string]float64 `json:"metalMass"`
	ElementCode         string             `json:"elementCode"`
	ByCategory          []CalcCategory     `json:"byCategory"`
	ByLevel             []CalcLevel        `json:"byLevel"`
	ExtrapolatedCount   int                `json:"extrapolatedCount"`
	ExtrapolatedTonnage float64            `json:"extrapolatedTonnage"`
}

// BlockCalcResult 计算结果（API-106 / API-108 同一形状）。
type BlockCalcResult struct {
	TaskID   int64           `json:"taskId,omitempty"`
	ChainID  int64           `json:"chainId"`
	Chain    *CalcChain      `json:"chain,omitempty"`
	Summary  CalcSummary     `json:"summary"`
	Items    []BlockCalcItem `json:"items"`
	Warnings []string        `json:"warnings"`
}

// ===== 计算（API-106）=====

// CalcBlocks 块段计算：面积 × 配套厚度 = 体积，× 体重 = 吨位，× 品位 × 系数 = 金属量。
func (s *Service) CalcBlocks(ctx context.Context, mineID, userID int64, in BlockCalcInput) (*BlockCalcResult, error) {
	pair, e := ValidateBlockCalc(&in)
	if e != nil {
		return nil, e
	}
	if ok, err := s.repo.ProjectExists(ctx, mineID, in.ProjectID); err != nil {
		return nil, err
	} else if !ok {
		return nil, errs.New(errs.CodeBadParam, "项目不存在或不属于该矿山")
	}

	// ① 数据集版本 + 输入凭据（BR-01：算之前先证明"算的是哪个版本"）。
	ver, err := s.repo.VersionInfoGet(ctx, mineID, in.DatasetVersionID)
	if err != nil {
		return nil, notFoundOr(err, "数据集版本不存在或不属于该矿山")
	}
	if s.guard != nil && strings.TrimSpace(in.ManifestHash) != "" {
		cur, err := s.guard.HashByVersion(ctx, mineID, in.DatasetVersionID)
		if err != nil {
			return nil, err
		}
		if cur != "" && cur != strings.TrimSpace(in.ManifestHash) {
			return nil, errs.New(errs.CodeInputChanged, fmt.Sprintf(
				"数据集版本 v%d 的内容在本次计算期间已变更（manifest %s ≠ 提交时 %s），请重新获取输入凭据后再算",
				ver.VersionNo, cur, in.ManifestHash))
		}
	}

	// ② 方案：拿缺省元素、缺省体重口径、指标倾角。
	scheme, err := s.repo.CutoffSchemeGet(ctx, mineID, in.CutoffSchemeID)
	if err != nil {
		return nil, notFoundOr(err, "圈矿方案不存在或不属于该矿山")
	}
	element := strings.TrimSpace(in.ElementCode)
	if element == "" {
		element = scheme.ElementCode
	}
	if element == "" {
		return nil, errBadParam("必须指定品位元素（elementCode），否则金属量算不出来")
	}
	densityMode := strings.TrimSpace(in.DensityMode)
	if densityMode == "" {
		densityMode = scheme.DensityMode
	}
	if densityMode == "manual" && in.DensityValue <= 0 {
		// 方案里存了固定体重时沿用它，省得前端重复填。
		if scheme.DensityValue != nil && *scheme.DensityValue > 0 {
			in.DensityValue = *scheme.DensityValue
		} else {
			return nil, errs.New(errs.CodeGeomBad, "体重口径选了「手工指定」，但没给 densityValue")
		}
	}

	// ③ 单位方案与换算系数（缺一个就出不了金属量，按 50031 拦死）。
	unitSchemeID, unitFactorID, factor, formula, err := s.resolveUnit(ctx, mineID, in.UnitSchemeID, in.UnitFactorID)
	if err != nil {
		return nil, err
	}

	// ④ 取块段。
	blocks, err := s.repo.BlocksByIDs(ctx, mineID, in.BlockIDs)
	if err != nil {
		return nil, err
	}
	if len(blocks) != len(in.BlockIDs) {
		got := make(map[int64]bool, len(blocks))
		for _, b := range blocks {
			got[b.ID] = true
		}
		missing := make([]string, 0, len(in.BlockIDs)-len(blocks))
		for _, id := range in.BlockIDs {
			if !got[id] {
				missing = append(missing, fmt.Sprintf("%d", id))
			}
		}
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"有 %d 个块段不存在或不属于该矿山：%s", len(missing), strings.Join(missing, "、")))
	}

	// ⑤ 矿段厚度与品位（块段厚度的唯一实测来源）。
	segIDs := make([]int64, 0, len(blocks))
	for _, b := range blocks {
		if b.SegmentID != nil && *b.SegmentID > 0 {
			segIDs = append(segIDs, *b.SegmentID)
		}
	}
	segMap, err := s.repo.SegmentsThickByIDs(ctx, mineID, segIDs)
	if err != nil {
		return nil, err
	}

	// ⑥ 体重。
	density, densitySamples, denseWarn, err := s.resolveDensity(ctx, mineID, densityMode, in.DensityValue, blocks, segMap)
	if err != nil {
		return nil, err
	}

	result := &BlockCalcResult{Warnings: make([]string, 0), Items: make([]BlockCalcItem, 0, len(blocks))}
	if denseWarn != "" {
		result.Warnings = append(result.Warnings, denseWarn)
	}
	if in.MoistureEnabled {
		result.Warnings = append(result.Warnings, "湿度修正尚未接入块段计算（ALG-09 在体重模块实现），本次吨位按干体重计算")
	}

	// ⑦ 逐块计算。
	calcRows := make([]*BlockCalc, 0, len(blocks))
	items := make([]BlockCalcItem, 0, len(blocks))
	for i := range blocks {
		b := &blocks[i]
		var seg *SegmentThick
		if b.SegmentID != nil {
			if sv, ok := segMap[*b.SegmentID]; ok {
				seg = &sv
			}
		}

		tm, source, isVertical, werr := pickBlockThickness(b, seg, &in)
		if werr != nil {
			return nil, werr
		}

		geom, cerr := calc.CalcBlockGeom(calc.BlockGeomInput{
			OreDipDeg:           in.OreDip,
			ThicknessTrue:       tm,
			ThicknessIsVertical: isVertical,
			Density:             density,
			AreaHorizontal:      deref(b.AreaHorizontal),
			AreaVertical:        deref(b.AreaVertical),
			AreaTrue:            deref(b.AreaTrue),
		})
		if cerr != nil {
			// 面积缺失 / 三对体积不一致 / 倾角使厚度无穷大，处置动作都是"改参数/补面积"。
			return nil, errs.New(errs.CodeGeomBad, fmt.Sprintf("块段 %s：%v", b.BlockNo, cerr))
		}

		areaValue := pickAreaValue(geom.Areas, pair.AreaType)
		thicknessUsed := pickThicknessValue(geom.Thickness, pair.ThicknessType)

		grades := map[string]float64{}
		if seg != nil {
			grades = decodeGrades(seg.Grades)
		}
		grade, hasGrade := grades[element]
		if !hasGrade {
			grade = 0
			result.Warnings = append(result.Warnings, fmt.Sprintf(
				"块段 %s 关联的矿段没有元素 %s 的品位，金属量按 0 计（吨位不受影响）", b.BlockNo, element))
		}
		metal := calc.MetalMassOf(geom.Tonnage, grade, factor)

		row := &BlockCalc{
			MineID:              mineID,
			ProjectID:           in.ProjectID,
			BlockID:             b.ID,
			AreaValue:           areaValue,
			AreaType:            pair.AreaType,
			ThicknessTrue:       round3(geom.Thickness.True),
			ThicknessVertical:   round3(geom.Thickness.Vertical),
			ThicknessHorizontal: round3(geom.Thickness.Horizontal),
			ThicknessUsed:       round3(thicknessUsed),
			ThicknessSource:     source,
			Volume:              round6(geom.Volume),
			Density:             round4(density),
			Tonnage:             f64ptr(round6(geom.Tonnage)),
			Grades:              mustJSON(map[string]float64{element: grade}),
			MetalMass:           mustJSON(map[string]float64{element: round6(metal)}),
			ReserveCategory:     b.ReserveCategory,
			IsExtrapolated:      b.IsExtrapolated,
			IsValid:             true,
		}
		calcRows = append(calcRows, row)

		items = append(items, BlockCalcItem{
			BlockID: b.ID, BlockNo: b.BlockNo, BlockName: derefStr(b.BlockName),
			SegmentNo: b.SegmentNo, LevelCode: b.LevelCode,
			AreaValue: areaValue, AreaType: pair.AreaType,
			ThicknessTrue:       round3(geom.Thickness.True),
			ThicknessVertical:   round3(geom.Thickness.Vertical),
			ThicknessHorizontal: round3(geom.Thickness.Horizontal),
			ThicknessUsed:       round3(thicknessUsed),
			ThicknessSource:     source,
			Volume:              round6(geom.Volume),
			Density:             round4(density),
			Tonnage:             round6(geom.Tonnage),
			Grades:              map[string]float64{element: grade},
			MetalMass:           map[string]float64{element: round6(metal)},
			ReserveCategory:     b.ReserveCategory,
			IsExtrapolated:      b.IsExtrapolated,
			IsValid:             true,
		})
	}
	if len(items) == 0 {
		return nil, errs.New(errs.CodeBlockGap, "没有可计算的块段：请先划分块段")
	}

	// ⑧ 计算链快照（BR-01：口径、版本、系数、软件版本一个都不能少）。
	manifest := map[string]any{
		"datasetVersionId": in.DatasetVersionID,
		"datasetVersionNo": ver.VersionNo,
		"cutoffSchemeId":   in.CutoffSchemeID,
		"unitSchemeId":     unitSchemeID,
		"unitFactorId":     unitFactorID,
		"unitFormula":      formula,
		"elementCode":      element,
		"thicknessType":    in.ThicknessType,
		"projectionType":   in.ProjectionType,
		"thicknessSource":  in.ThicknessSource,
		"oreDip":           in.OreDip,
		"densityMode":      densityMode,
		"density":          density,
		"densitySamples":   densitySamples,
		"blockIds":         in.BlockIDs,
		"softwareVersion":  SoftwareVersion,
		"manifestHash":     in.ManifestHash,
	}

	var chainID int64
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var chain *CalcChain
		var ierr error
		if in.ReuseChainID > 0 {
			// 复用同一条链重算：先清旧结果再整批换掉（不逐行 UPDATE，
			// 因为改了口径后旧行的 area_type 与新口径对不上）。
			old, gerr := s.repo.ChainGet(ctx, mineID, in.ReuseChainID)
			if gerr != nil {
				return notFoundOr(gerr, "要复用的计算链不存在")
			}
			chain = old
			if derr := s.repo.BlockCalcDeleteByChain(ctx, tx, old.ID); derr != nil {
				return derr
			}
		} else {
			chain, ierr = s.newChain(ctx, tx, mineID, userID, in, pair, element, densityMode,
				unitSchemeID, unitFactorID, density, densitySamples, manifest)
			if ierr != nil {
				return ierr
			}
		}
		chainID = chain.ID
		for _, r := range calcRows {
			r.ChainID = chainID
		}
		if err := s.repo.BlockCalcInsertBatch(ctx, tx, calcRows); err != nil {
			if isUniqueViolation(err) {
				return errs.New(errs.CodeCodeDup, "同一块段在同一条计算链里重复出现，请重试")
			}
			return err
		}
		_, err := s.repo.BlockSetCalcStatus(ctx, tx, in.BlockIDs, BlockCalcCalculated, userID)
		return err
	})
	if err != nil {
		return nil, err
	}

	result.ChainID = chainID
	result.Items = items
	result.Summary = summarizeItems(items, element)
	if err := checkSummary(result.Summary); err != nil {
		// 分类别之和与总量对不上只可能是本模块的汇总逻辑出错。
		return nil, errs.New(errs.CodeSumMismatch, err.Error())
	}
	result.TaskID = s.submitBlockTask(ctx, "res.block.calc", "块段储量计算", in.ProjectID, in,
		fmt.Sprintf("%d|%d", in.DatasetVersionID, chainID))
	return result, nil
}

// newChain 新建一条计算链（编号撞号时重试一次）。
func (s *Service) newChain(ctx context.Context, tx *gorm.DB, mineID, userID int64,
	in BlockCalcInput, pair calc.Pairing, element, densityMode string,
	unitSchemeID, unitFactorID int64, density float64, densitySamples int,
	manifest map[string]any) (*CalcChain, error) {

	code, err := s.repo.ChainNextCode(ctx, in.ProjectID)
	if err != nil {
		return nil, err
	}
	dip := in.OreDip
	row := &CalcChain{
		MineID:             mineID,
		ProjectID:          in.ProjectID,
		Code:               code,
		CalcType:           ChainTypeBlock,
		DatasetVersionID:   in.DatasetVersionID,
		CutoffSchemeID:     &in.CutoffSchemeID,
		UnitSchemeID:       unitSchemeID,
		UnitFactorID:       unitFactorID,
		ThicknessType:      in.ThicknessType,
		ProjectionType:     in.ProjectionType,
		OreDip:             &dip,
		VolumeFormula:      &pair.Formula,
		DensityMode:        densityMode,
		DensityValue:       f64ptr(density),
		DensitySampleCount: intPtr(densitySamples),
		MoistureEnabled:    in.MoistureEnabled,
		InputManifest:      mustJSON(manifest),
		SoftwareVersion:    SoftwareVersion,
		CreatedBy:          userID,
	}
	if err := s.repo.ChainInsert(ctx, tx, row); err != nil {
		if isUniqueViolation(err) {
			// 并发提交撞上同一个编号：重新取一次（MAX+1 是乐观的）。
			code2, e2 := s.repo.ChainNextCode(ctx, in.ProjectID)
			if e2 != nil {
				return nil, e2
			}
			row.Code = code2 + "-2"
			if err := s.repo.ChainInsert(ctx, tx, row); err != nil {
				return nil, err
			}
			return row, nil
		}
		return nil, err
	}
	return row, nil
}

// pickBlockThickness 决定块段用哪个厚度，并给出 thickness_source。
//
// 返回值：
//   - thickness：厚度数值（m）。isVertical=false 时是真厚度 Tm；isVertical=true 时是垂直厚度 Tv。
//   - source：厚度来源。
//   - isVertical：厚度数值应否按「垂直厚度」解释。
//
// 优先级：手工值 > 关联矿段实测 > 手工值兜底 > 报错。
// 之所以"没矿段的块段"要报错而不是给个 0：厚度 0 会算出体积 0，
// 报表上只表现为"这块没有储量"，比报错更难发现。
//
// isVertical 只在「实测厚度 + 近垂直孔」这一种组合下为 true（B 方案）：
// 近垂直孔的沿孔长本身就是垂直厚度，若仍当 Tm 走 Tv=Tm/cosα 会把它放大
// 1/cosα 倍，出现「垂直厚度 > 孔内穿过长度」的物理不可能值。
// 手工厚度 / 外推厚度由人填，语义上仍是真厚度，不走此分支。
func pickBlockThickness(b *BlockView, seg *SegmentThick, in *BlockCalcInput) (thickness float64, source string, isVertical bool, err error) {
	switch in.ThicknessSource {
	case ThicknessSourceManual:
		if in.ManualThickness > 0 {
			return in.ManualThickness, ThicknessSourceManual, false, nil
		}
		return 0, "", false, errs.New(errs.CodeGeomBad,
			fmt.Sprintf("块段 %s：厚度来源选了手工填，但 manualThickness 缺失", b.BlockNo))
	case ThicknessSourceDipConvert:
		// 视厚度换算需要法距，当前接口没有该字段；退化到实测，并如实标注。
		if seg != nil && seg.SegLength > 0 {
			return seg.SegLength, ThicknessSourceMeasuredAvg, nearVerticalHole(seg), nil
		}
		if in.ManualThickness > 0 {
			return in.ManualThickness, ThicknessSourceManual, false, nil
		}
	case ThicknessSourceExtrapolated:
		if in.ManualThickness > 0 {
			return in.ManualThickness, ThicknessSourceExtrapolated, false, nil
		}
		if seg != nil && seg.SegLength > 0 {
			return seg.SegLength, ThicknessSourceMeasuredAvg, nearVerticalHole(seg), nil
		}
	}

	if seg != nil && seg.SegLength > 0 {
		return seg.SegLength, ThicknessSourceMeasuredAvg, nearVerticalHole(seg), nil
	}
	if in.ManualThickness > 0 {
		return in.ManualThickness, ThicknessSourceManual, false, nil
	}
	return 0, "", false, errs.New(errs.CodeGeomBad, fmt.Sprintf(
		"块段 %s 没有关联矿段，也就没有实测厚度可用；请给 manualThickness（手工厚度）或先把块段挂到矿段上",
		b.BlockNo))
}

// nearVerticalHole 该矿段所属孔是否近垂直（|孔倾角| ≥ 80°）。
// 无钻孔信息（手工矿段）或倾角缺失时返回 false（保持旧行为：按真厚度处理）。
func nearVerticalHole(seg *SegmentThick) bool {
	if seg == nil || seg.HoleDip == nil {
		return false
	}
	return math.Abs(*seg.HoleDip) >= nearVerticalDipThreshold
}

// pickAreaValue 按面积口径取对应的面积列（与 ck_blockcalc_pairing 同口径）。
func pickAreaValue(a calc.Areas, areaType string) float64 {
	switch areaType {
	case AreaTypeHorizontal:
		return a.Horizontal
	case AreaTypeVerticalLong, AreaTypeVerticalCross:
		return a.Vertical
	case AreaTypeTrue:
		return a.True
	}
	return 0
}

// pickThicknessValue 按厚度口径取对应的厚度列。
func pickThicknessValue(t calc.ThreeThickness, thicknessType string) float64 {
	switch thicknessType {
	case calc.ThicknessVertical:
		return t.Vertical
	case calc.ThicknessHorizontal:
		return t.Horizontal
	case calc.ThicknessTrue:
		return t.True
	}
	return t.True
}

// resolveUnit 取单位方案与换算系数（缺任一项按 50031 拦死）。
//
// 50031 的处置动作是"去项目设置补单位方案/系数行"，与"参数填错"是两条不同的引导，
// 所以单独给码而不是复用 10001。
func (s *Service) resolveUnit(ctx context.Context, mineID, schemeID, factorID int64) (int64, int64, float64, string, error) {
	var scheme *UnitScheme
	if schemeID > 0 {
		// 指定了方案时仍要确认它属于该矿山（防跨矿越权取系数）。
		cur, err := s.repo.UnitSchemeCurrent(ctx, mineID)
		if err != nil && err != ErrNotFound {
			return 0, 0, 0, "", err
		}
		if cur != nil && cur.ID == schemeID {
			scheme = cur
		}
	}
	if scheme == nil {
		cur, err := s.repo.UnitSchemeCurrent(ctx, mineID)
		if err != nil {
			if err == ErrNotFound {
				return 0, 0, 0, "", errs.New(errs.CodeChainUnusable,
					"该矿山还没有生效的单位方案（品位/矿石量/金属量单位组合），请先到项目设置里配置")
			}
			return 0, 0, 0, "", err
		}
		scheme = cur
	}

	if factorID > 0 {
		// 指定了系数行：仍需方案 ID 落库（res_calc_chain.unit_scheme_id NOT NULL）。
		var row struct {
			Factor  float64 `gorm:"column:factor"`
			Formula string  `gorm:"column:formula_text"`
		}
		if err := s.repo.DB().WithContext(ctx).Raw(`
			SELECT factor, formula_text FROM prj_unit_factor WHERE id = ? AND mine_id = ?`,
			factorID, mineID).Scan(&row).Error; err != nil {
			return 0, 0, 0, "", err
		}
		if row.Factor <= 0 {
			return 0, 0, 0, "", errs.New(errs.CodeChainUnusable,
				fmt.Sprintf("换算系数行 %d 不存在或不属于该矿山", factorID))
		}
		return scheme.ID, factorID, row.Factor, row.Formula, nil
	}

	f, err := s.repo.UnitFactorByUnits(ctx, mineID, scheme.GradeUnit, scheme.OreUnit, scheme.MetalUnit)
	if err != nil {
		if err == ErrNotFound {
			return 0, 0, 0, "", errs.New(errs.CodeChainUnusable, fmt.Sprintf(
				"该矿山缺少「%s / %s / %s」这一组换算系数，金属量算不出来；请到项目设置里补这一行",
				scheme.GradeUnit, scheme.OreUnit, scheme.MetalUnit))
		}
		return 0, 0, 0, "", err
	}
	return scheme.ID, f.ID, f.Factor, f.FormulaText, nil
}

// resolveDensity 取块段体重并返回样本数（报告必须打印"取值基于几个样本"）。
func (s *Service) resolveDensity(ctx context.Context, mineID int64, mode string, manual float64,
	blocks []BlockView, segMap map[int64]SegmentThick) (float64, int, string, error) {

	switch mode {
	case "manual":
		if manual <= 1 || manual >= 5 {
			return 0, 0, "", errs.New(errs.CodeGeomBad,
				fmt.Sprintf("手工体重必须在 1.0~5.0 t/m³ 之间（当前 %v）", manual))
		}
		return manual, 0, "", nil
	}

	// lith_avg：按块段关联矿段的岩性取体重；没有岩性就退到全矿平均。
	if mode == "lith_avg" {
		liths := make([]string, 0, len(blocks))
		for _, b := range blocks {
			if b.SegmentID == nil {
				continue
			}
			if seg, ok := segMap[*b.SegmentID]; ok && seg.LithCode != "" {
				liths = append(liths, seg.LithCode)
			}
		}
		if len(liths) > 0 {
			avg, n, err := s.repo.DensityAvg(ctx, mineID, liths)
			if err != nil {
				return 0, 0, "", err
			}
			if avg > 1 && avg < 5 {
				return avg, n, "", nil
			}
		}
	}

	avg, n, err := s.repo.DensityAvg(ctx, mineID, nil)
	if err != nil {
		return 0, 0, "", err
	}
	if !(avg > 1 && avg < 5) {
		// F-B05 规则②：没有体重数据禁止计算吨位——用默认值蒙一个 2.7 会悄悄错 10% 以上。
		return 0, 0, "", errs.New(errs.CodeChainUnusable,
			"该矿山还没有可用的体重样（geo_sample_density），吨位算不出来。请先导入体重数据，或在计算时选择「手工指定」体重")
	}
	warn := ""
	if mode == "lith_avg" {
		warn = "部分块段没有岩性可查，体重回退为全矿平均"
	}
	return avg, n, warn, nil
}

// summarizeItems 把计算结果汇总成 ALG-15 的口径。
// summarizeItems 按 ALG-15 汇总（只统计有效块、外推单列、品位加权、分类别/中段小计）。
//
// 品位口径说清一件事：平均品位是 Σ(Qᵢ·Cᵢ)/ΣQᵢ，不是金属量除以吨位。
// 两者的区别是单位：金属量除以吨位得到的是「金属量单位/矿石量单位」（kg/t），
// 再乘换算系数才是品位单位（g/t）。直接拿 M/T 当品位会整整差一个系数——
// 1e-3 量级的数字混进 3.x 的报表里，一眼看不出错，但读者会以为矿贫化了 1000 倍。
// 用 Qᵢ·Cᵢ 加权还顺带免除了对系数的依赖：品位单位换了，结果单位跟着换，不需要改这里。
func summarizeItems(items []BlockCalcItem, element string) CalcSummary {
	out := CalcSummary{
		MetalMass:   map[string]float64{},
		ElementCode: element,
		ByCategory:  make([]CalcCategory, 0, 3),
		ByLevel:     make([]CalcLevel, 0, 8),
	}
	catIdx := make(map[string]int, 3)
	lvlIdx := make(map[string]int, 8)
	// gradeQ 是 Σ(Qᵢ·Cᵢ)，与 TotalTonnage 配对后就是加权平均品位；
	// catGradeQ / lvlGradeQ 同理，让分类别、分中段的平均品位各按自己的吨位重算
	// （不能把总量品位套给每一类，否则「全是推断块」的小计也会显示富矿品位）。
	var gradeQ float64
	var catGradeQ, lvlGradeQ []float64

	for _, it := range items {
		if !it.IsValid {
			continue
		}
		metal := it.MetalMass[element]
		if it.IsExtrapolated {
			// 外推量单列，不进主表（ALG-15 步骤 1）。
			out.ExtrapolatedCount++
			out.ExtrapolatedTonnage += it.Tonnage
			continue
		}
		qg := it.Tonnage * it.Grades[element]
		out.BlockCount++
		out.TotalVolume += it.Volume
		out.TotalTonnage += it.Tonnage
		out.MetalMass[element] += metal
		gradeQ += qg

		ci, ok := catIdx[it.ReserveCategory]
		if !ok {
			ci = len(out.ByCategory)
			catIdx[it.ReserveCategory] = ci
			out.ByCategory = append(out.ByCategory, CalcCategory{ReserveCategory: it.ReserveCategory})
			catGradeQ = append(catGradeQ, 0)
		}
		out.ByCategory[ci].BlockCount++
		out.ByCategory[ci].Volume += it.Volume
		out.ByCategory[ci].Tonnage += it.Tonnage
		out.ByCategory[ci].MetalMass += metal
		catGradeQ[ci] += qg

		li, ok := lvlIdx[it.LevelCode]
		if !ok {
			li = len(out.ByLevel)
			lvlIdx[it.LevelCode] = li
			out.ByLevel = append(out.ByLevel, CalcLevel{LevelCode: it.LevelCode})
			lvlGradeQ = append(lvlGradeQ, 0)
		}
		out.ByLevel[li].BlockCount++
		out.ByLevel[li].Volume += it.Volume
		out.ByLevel[li].Tonnage += it.Tonnage
		out.ByLevel[li].MetalMass += metal
		lvlGradeQ[li] += qg
	}

	out.AvgGrade = safeDiv(gradeQ, out.TotalTonnage)
	for i := range out.ByCategory {
		out.ByCategory[i].AvgGrade = safeDiv(catGradeQ[i], out.ByCategory[i].Tonnage)
	}
	for i := range out.ByLevel {
		out.ByLevel[i].AvgGrade = safeDiv(lvlGradeQ[i], out.ByLevel[i].Tonnage)
	}
	return out
}

// checkSummary 校验 Σ分类别 = 总量（ALG-15 步骤 4）。
func checkSummary(s CalcSummary) error {
	var t, m float64
	for _, c := range s.ByCategory {
		t += c.Tonnage
		m += c.MetalMass
	}
	if !nearlyEqualF(t, s.TotalTonnage, 1e-9) {
		return fmt.Errorf("分类别吨位之和 %.6f 与总量 %.6f 不一致（相对差 %.2g）",
			t, s.TotalTonnage, relDiffF(t, s.TotalTonnage))
	}
	if !nearlyEqualF(m, s.MetalMass[s.ElementCode], 1e-9) {
		return fmt.Errorf("分类别金属量之和 %.6f 与总量 %.6f 不一致（相对差 %.2g）",
			m, s.MetalMass[s.ElementCode], relDiffF(m, s.MetalMass[s.ElementCode]))
	}
	return nil
}

// ===== 结果查询（API-108/109）=====

// CalcBatchGet 取一次计算的整批结果 + 计算链摘要（API-108）。
//
// 路径参数在设计里写的是 {calcId}，语义是"一次计算"的标识。本实现的"一次计算"
// 就是一条 res_calc_chain（br_block_calc 的唯一分组键），所以按 chain_id 取。
// 响应里同时给 chainId 与 chain，前端不必再猜。
func (s *Service) CalcBatchGet(ctx context.Context, mineID, calcID int64) (*BlockCalcResult, error) {
	chain, err := s.repo.ChainGet(ctx, mineID, calcID)
	if err != nil {
		return nil, notFoundOr(err, "计算结果不存在或不属于该矿山")
	}
	rows, err := s.repo.BlockCalcListByChain(ctx, chain.ID)
	if err != nil {
		return nil, err
	}
	element := elementOfChain(chain)

	items := make([]BlockCalcItem, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		grades := decodeGrades(r.Grades)
		metal := decodeGrades(r.MetalMass)
		tonnage := deref(r.Tonnage)
		items = append(items, BlockCalcItem{
			BlockID: r.BlockID, BlockNo: r.BlockNo, BlockName: r.BlockName,
			SegmentNo: r.SegmentNo, LevelCode: r.LevelCode,
			AreaValue: r.AreaValue, AreaType: r.AreaType,
			ThicknessTrue:       r.ThicknessTrue,
			ThicknessVertical:   r.ThicknessVertical,
			ThicknessHorizontal: r.ThicknessHorizontal,
			ThicknessUsed:       r.ThicknessUsed,
			ThicknessSource:     r.ThicknessSource,
			Volume:              r.Volume,
			Density:             r.Density,
			Tonnage:             tonnage,
			Grades:              grades,
			MetalMass:           metal,
			ReserveCategory:     r.ReserveCategory,
			IsExtrapolated:      r.IsExtrapolated,
			IsValid:             r.IsValid,
		})
	}
	res := &BlockCalcResult{
		ChainID:  chain.ID,
		Chain:    chain,
		Items:    items,
		Summary:  summarizeItems(items, element),
		Warnings: make([]string, 0),
	}
	return res, nil
}

// ChainGet 取计算链快照（API-109，BR-01 全字段）。
func (s *Service) ChainGet(ctx context.Context, mineID, id int64) (*CalcChain, error) {
	chain, err := s.repo.ChainGet(ctx, mineID, id)
	if err != nil {
		return nil, notFoundOr(err, "计算链不存在或不属于该矿山")
	}
	return chain, nil
}

// ChainList 项目内的历史计算链（PG-44/PG-45 选历史结果用）。
//
// calcType 为空 = 返回块段法与断面法两种链；储量成果页两种都要，只给块段链会让
// 「断面法 / 两法」两个选项在界面上没有可选项。
func (s *Service) ChainList(ctx context.Context, mineID, projectID int64, calcType string, limit int) ([]CalcChain, error) {
	rows, err := s.repo.ChainListByProject(ctx, mineID, projectID, calcType, limit)
	if err != nil {
		return nil, err
	}
	return nonNil(rows), nil
}

// ===== 小工具 =====

// submitBlockTask 登记一条块段任务记录（设计要求返回 taskId；计算已同步完成）。
func (s *Service) submitBlockTask(ctx context.Context, typ, title string, projectID int64, in any, idemExtra string) int64 {
	if s.tasks == nil {
		return 0
	}
	pid := projectID
	id, _, err := s.tasks.Submit(ctx, task.Submit{
		Type:      typ,
		Title:     title,
		Params:    in,
		ProjectID: &pid,
		IdemExtra: idemExtra,
	})
	if err != nil {
		return 0 // 任务登记失败不影响已落库的结果
	}
	return id
}

// elementOfChain 从计算链的输入清单里取元素代号（汇总时要知道按哪个元素加权）。
func elementOfChain(c *CalcChain) string {
	if len(c.InputManifest) == 0 {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(c.InputManifest, &m) != nil {
		return ""
	}
	if v, ok := m["elementCode"].(string); ok {
		return v
	}
	return ""
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return b
}

// deref 见 service.go 同名函数（同包共享，勿重复定义）。

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func f64ptr(v float64) *float64 { return &v }

func intPtr(v int) *int { return &v }

func round4(v float64) float64 { return roundTo(v, 4) }

func round6(v float64) float64 { return roundTo(v, 6) }

// roundTo 四舍五入到 n 位（落库 numeric 前统一口径，避免 Go 与 PG 各舍一次）。
func roundTo(v float64, n int) float64 {
	p := 1.0
	for i := 0; i < n; i++ {
		p *= 10
	}
	return truncHalfUp(v, p) / p
}

// truncHalfUp 用 math.Round 实现 ROUND_HALF_UP（Go 的 Round 就是"远离零"四舍五入）。
func truncHalfUp(v, p float64) float64 {
	if v >= 0 {
		return float64(int64(v*p + 0.5))
	}
	return float64(int64(v*p - 0.5))
}

func nearlyEqualF(a, b, tol float64) bool {
	if a == b {
		return true
	}
	scale := maxF(absF64(a), absF64(b))
	if scale == 0 {
		return true
	}
	return absF64(a-b)/scale <= tol
}

func relDiffF(a, b float64) float64 {
	scale := maxF(absF64(a), absF64(b))
	if scale == 0 {
		return 0
	}
	return absF64(a-b) / scale
}

func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
