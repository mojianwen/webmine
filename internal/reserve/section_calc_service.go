// section_calc_service.go 断面法计算与两法对比（ALG-12 / ALG-14，F-C17 / F-C16）。
//
// 覆盖 API-115（断面法计算）、API-116（逐段明细）、API-117（两法对比）、
// API-118（差异说明）。
//
// 三条不可让渡的口径（与 pkg/calc/section.go 一一对应）：
//
//	① 整批拒绝，不做"跳过坏断面"：任一断面未闭合或自交就整批不算。
//	   跳过坏断面的后果是总量少一块，而计算书上每一行都"正确"——
//	   这是最坏的一类错误（EX-33 明确要求整批拒绝）。
//	② 尖灭默认锥形（S·L/3，低估侧），改楔形必须人工指定并写理由（50026）。
//	③ 逐段累计必须等于总集成（50025），对不上就任务失败，不许出报告。
//
// 品位口径的现状（写在最前面，避免误以为这里是逐面算的）：
//
//	res_section 没有品位列，也没有"断面 × 矿段"的交集表。所以
//	section_avg / hole_weighted 目前都回落到「矿段长度加权平均」，
//	并在计算链 manifest 里记 gradeFallback=true、在 warnings 里明说。
//	这不是偷懒，是数据模型里确实没有逐面品位——与其编一个插值出来的
//	品位，不如把回落事实写进报告依据页。
package reserve

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/daoyuntech/webmine/internal/platform/task"
	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// ===== 结果类型 =====

// CategoryAmount 分类别汇总的一项。
type CategoryAmount struct {
	Category string  `json:"category"`
	Volume   float64 `json:"volume"`
	Tonnage  float64 `json:"tonnage"`
	Metal    float64 `json:"metalMass"`
	Segments int     `json:"segments"`
}

// SectionCalcSummary 断面法汇总（API-115 / API-116 的 summary 段）。
type SectionCalcSummary struct {
	CalcID        int64  `json:"calcId"`
	ChainID       int64  `json:"chainId"`
	SeriesID      int64  `json:"seriesId"`
	FormulaPolicy string `json:"formulaPolicy"`
	SegmentCount  int    `json:"segmentCount"`
	Skipped       int    `json:"skipped"`

	TotalVolume  float64 `json:"totalVolume"`
	TotalTonnage float64 `json:"totalTonnage"`
	ElementCode  string  `json:"elementCode"`
	AvgGrade     float64 `json:"avgGrade"`
	MetalMass    float64 `json:"metalMass"`

	ExtrapVolume float64 `json:"extrapVolume"`
	ExtrapRatio  float64 `json:"extrapRatio"`

	Density        float64 `json:"density"`
	DensityMode    string  `json:"densityMode"`
	DensitySamples int     `json:"densitySamples"`
	UnitFormula    string  `json:"unitFormula"`

	CategorySummary  []CategoryAmount `json:"categorySummary"`
	FormulaUsage     map[string]int   `json:"formulaUsage"`
	FormulaUsageText string           `json:"formulaUsageText"`

	// GradeFallback 品位是否回落到矿段加权（当前恒为 true，见文件头）。
	GradeFallback bool `json:"gradeFallback"`
}

// SectionCalcResult 断面法计算结果。
type SectionCalcResult struct {
	TaskID   int64              `json:"taskId,omitempty"`
	Summary  SectionCalcSummary `json:"summary"`
	Items    []SectionCalcItem  `json:"items"`
	Chain    *CalcChain         `json:"chain,omitempty"`
	Warnings []string           `json:"warnings"`
}

// ===== 断面法计算（API-115）=====

// CalcSection 断面法逐段积分。
func (s *Service) CalcSection(ctx context.Context, mineID, userID int64, in SectionCalcInput) (*SectionCalcResult, error) {
	if e := ValidateSectionCalc(&in); e != nil {
		return nil, e
	}
	series, err := s.repo.SeriesGet(ctx, mineID, in.SeriesID)
	if err != nil {
		return nil, notFoundOr(err, "断面系列不存在或不属于该矿山")
	}
	projectID := in.ProjectID
	if projectID <= 0 {
		projectID = series.ProjectID
	}
	if projectID != series.ProjectID {
		return nil, badParamf("断面系列属于项目 %d，与传入的 projectId %d 不一致", series.ProjectID, projectID)
	}

	// ① 锁输入（BR-01）。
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
				"数据集版本 v%d 的内容在本次计算期间已变更（manifest %s ≠ 提交时 %s），请重新获取输入凭据后再算",
				ver.VersionNo, cur, in.ManifestHash))
		}
	}

	// ② 方案（缺省元素与体重口径）。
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
		if scheme.DensityValue != nil && *scheme.DensityValue > 0 {
			in.DensityValue = *scheme.DensityValue
		} else {
			return nil, errs.New(errs.CodeGeomBad, "体重口径选了「手工指定」，但没给 densityValue")
		}
	}

	// ③ 单位方案与换算系数（缺一个 50031 拦死）。
	unitSchemeID, unitFactorID, factor, unitFormula, err := s.resolveUnit(ctx, mineID, 0, in.UnitFactorID)
	if err != nil {
		return nil, err
	}

	// ④ 断面整批校验（EX-33：任一坏断面 → 整批拒绝）。
	secs, err := s.repo.SectionSummariesBySeries(ctx, mineID, in.SeriesID)
	if err != nil {
		return nil, err
	}
	if len(secs) < 2 {
		return nil, errs.New(errs.CodeSectionTooFew, fmt.Sprintf(
			"系列 %s 只有 %d 条断面，无法积分：至少需要 2 条（断面数 = 1 时没有段可算）",
			series.Code, len(secs)))
	}
	if bad := unclosedSections(secs); len(bad) > 0 {
		return nil, newErrWithDetails(errs.CodeSectionOpen, fmt.Sprintf(
			"%d 条断面轮廓未闭合，整批拒绝计算（不做跳过坏断面——跳过后总量少一块且从计算书上看不出来）：%s",
			len(bad), strings.Join(bad, "、")), map[string]any{"unclosedSections": bad})
	}

	// ⑤ 组装逐段输入。
	subMap := subSegmentMap(in.SubSegments)
	cats, err := s.repo.SectionCategoryBySection(ctx, mineID, in.SeriesID)
	if err != nil {
		return nil, err
	}
	segs := make([]calc.SectionSegment, 0, len(secs)-1)
	for i := 0; i+1 < len(secs); i++ {
		a, b := secs[i], secs[i+1]
		dist, derr := s.repo.SectionTraceDistance(ctx, a.ID, b.ID)
		if derr != nil {
			return nil, derr
		}
		if dist <= 0 {
			return nil, errs.New(errs.CodeSectionTooFew, fmt.Sprintf(
				"断面 %s 与 %s 的位置线距离为 %v m：两条断面重合了，无法积分",
				a.SectionNo, b.SectionNo, dist))
		}
		seg := calc.SectionSegment{
			Seq:      i + 1,
			FromNo:   a.SectionNo,
			ToNo:     b.SectionNo,
			Area1:    deref(a.AreaTotal),
			Area2:    deref(b.AreaTotal),
			Distance: dist,
			AngleDeg: calc.AngleBetweenAzimuths(a.Azimuth, b.Azimuth),

			// 尖灭形态判据：断面真实存在且有实测轮廓才算"收敛于线"。
			FromExists: true, FromMeasured: a.MeasuredTrace,
			ToExists: true, ToMeasured: b.MeasuredTrace,

			SubSegments:     subMap[subKey(a.SectionNo, b.SectionNo)],
			IsExtrapolated:  a.IsExtrap || b.IsExtrap,
			ReserveCategory: conservativeCategory(cats[a.ID], cats[b.ID]),
		}
		segs = append(segs, seg)
	}

	// ⑥ 逐段积分。
	core, cerr := calc.CalcSection(segs, in.FormulaPolicy)
	if cerr != nil {
		return nil, mapSectionCalcErr(cerr)
	}

	// ⑦ 体重。
	density, densitySamples, denseWarn, err := s.resolveSectionDensity(ctx, mineID, densityMode, in.DensityValue)
	if err != nil {
		return nil, err
	}

	// ⑧ 品位（回落为矿段长度加权，见文件头）。
	grade, segCount, err := s.repo.SegGradeWeighted(ctx, mineID, projectID, in.DatasetVersionID, in.CutoffSchemeID, element)
	if err != nil {
		return nil, err
	}
	warnings := make([]string, 0, 4)
	if denseWarn != "" {
		warnings = append(warnings, denseWarn)
	}
	gradeFallback := true
	if segCount == 0 {
		warnings = append(warnings, fmt.Sprintf(
			"项目内没有元素 %s 的矿段品位，本次金属量按 0 计（体积与吨位不受影响）", element))
	} else if grade <= 0 {
		warnings = append(warnings, fmt.Sprintf("元素 %s 的加权平均品位为 0，金属量按 0 计", element))
	}
	if in.GradePolicy != GradePolicyBlockAvg {
		warnings = append(warnings, fmt.Sprintf(
			"品位口径选了 %s，但断面没有逐面品位存储，已回落为「矿段长度加权平均」（%d 个矿段）：该事实已写入计算链，报告依据页会说明",
			in.GradePolicy, segCount))
	} else {
		warnings = append(warnings, fmt.Sprintf(
			"品位按「矿段长度加权平均」取值（%d 个矿段、元素 %s）：断面法当前没有逐面品位", segCount, element))
	}
	if in.MoistureEnabled {
		warnings = append(warnings, "湿度修正尚未接入断面法（ALG-09 在体重模块实现），本次吨位按干体重计算")
	}

	// ⑨ 吨位 / 金属量 / 分类别。
	tonnage := core.TotalVolume * density
	metal := calc.MetalMassOf(tonnage, grade, factor)
	catSummary := summarizeSectionCategories(core, density, grade, factor)

	// ⑩ 计算链 + 汇总 + 明细（一个事务）。
	usage := core.FormulaUsage
	manifest := map[string]any{
		"datasetVersionId":   in.DatasetVersionID,
		"datasetVersionNo":   ver.VersionNo,
		"cutoffSchemeId":     in.CutoffSchemeID,
		"unitSchemeId":       unitSchemeID,
		"unitFactorId":       unitFactorID,
		"unitFormula":        unitFormula,
		"elementCode":        element,
		"formulaPolicy":      in.FormulaPolicy,
		"overrideReason":     strings.TrimSpace(in.OverrideReason),
		"gradePolicy":        in.GradePolicy,
		"gradeFallback":      gradeFallback,
		"gradeSamples":       segCount,
		"avgGrade":           grade,
		"densityMode":        densityMode,
		"density":            density,
		"densitySamples":     densitySamples,
		"seriesId":           series.ID,
		"sectionCount":       len(secs),
		"segmentCount":       len(core.Items),
		"skipped":            core.Skipped,
		"formulaUsage":       usage,
		"formulaUsageText":   calc.FormulaUsageText(usage),
		"areaRatioThreshold": calc.AreaRatioThreshold,
		"angleThresholdDeg":  calc.AngleThresholdDeg,
		"softwareVersion":    SoftwareVersion,
		"manifestHash":       in.ManifestHash,
	}

	calcRow := &SectionCalc{
		MineID:        mineID,
		ProjectID:     projectID,
		SeriesID:      series.ID,
		FormulaPolicy: in.FormulaPolicy,
		TotalVolume:   core.TotalVolume,
		TotalTonnage:  f64ptr(tonnage),
		AvgGrades:     mustJSON(map[string]float64{element: grade}),
		MetalMass:     mustJSON(map[string]float64{element: metal}),
		SegmentCount:  len(core.Items),
		ExtrapVolume:  core.ExtrapVolume,
		IsValid:       true,
	}
	catJSON, _ := json.Marshal(catSummary)
	calcRow.CategorySummary = catJSON

	itemRows := make([]*SectionCalcItem, 0, len(core.Items))
	for _, it := range core.Items {
		var ratio *float64
		if it.AreaRatio > 0 {
			ratio = f64ptr(it.AreaRatio)
		}
		var category *string
		if it.ReserveCategory != "" {
			c := it.ReserveCategory
			category = &c
		}
		// 无矿段（两端面积都为 0）不能落空串：formula 列 NOT NULL 且有 CHECK 白名单，
		// 空串会让整批计算在写入阶段 23514 回滚（0017 之前的真故障）。
		// 记 'skipped' 而不是删行，是为了让「逐段行数 = 断面数 − 1」始终成立。
		formula := it.Formula
		if it.Skipped {
			formula = "skipped"
		}
		itemRows = append(itemRows, &SectionCalcItem{
			MineID: mineID, Seq: it.Seq,
			FromSectionNo: it.FromNo, ToSectionNo: it.ToNo,
			Area1: it.Area1, Area2: it.Area2, AreaRatio: ratio,
			Distance: it.Distance, Formula: formula,
			ItemVolume: it.Volume, CumVolume: it.CumVolume,
			IsExtrapolated: it.IsExtrapolated, ReserveCategory: category,
		})
	}

	var chain *CalcChain
	var calcID int64
	var completedTaskID int64
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if in.ReuseChainID > 0 {
			old, gerr := s.repo.ChainGet(ctx, mineID, in.ReuseChainID)
			if gerr != nil {
				return notFoundOr(gerr, "要复用的计算链不存在")
			}
			chain = old
			if derr := s.repo.SectionCalcDeleteByChain(ctx, tx, mineID, old.ID); derr != nil {
				return derr
			}
		} else {
			row, cerr2 := s.newSectionChain(ctx, tx, mineID, userID, projectID, in,
				element, densityMode, unitSchemeID, unitFactorID, density, densitySamples,
				core, manifest)
			if cerr2 != nil {
				return cerr2
			}
			chain = row
		}
		calcRow.ChainID = chain.ID
		id, ierr := s.repo.SectionCalcInsert(ctx, tx, calcRow)
		if ierr != nil {
			if isUniqueViolation(ierr) {
				return errs.New(errs.CodeCodeDup, "同一系列在同一条计算链上已有结果，请换一条链或直接复用重算")
			}
			return ierr
		}
		calcID = id
		for _, r := range itemRows {
			r.SectionCalcID = calcID
		}
		if err := s.repo.SectionCalcItemInsertBatch(ctx, tx, itemRows); err != nil {
			return err
		}
		var recordErr error
		completedTaskID, recordErr = s.recordResult(ctx, tx, projectID, "res.section.calc", "断面法储量计算", in, task.Result{Kind: "calc", Table: "res_section_calc", ID: &calcID})
		return recordErr
	})
	if err != nil {
		return nil, err
	}

	summary := SectionCalcSummary{
		CalcID: calcID, ChainID: chain.ID, SeriesID: series.ID,
		FormulaPolicy:    in.FormulaPolicy,
		SegmentCount:     len(core.Items),
		Skipped:          core.Skipped,
		TotalVolume:      round6(core.TotalVolume),
		TotalTonnage:     round6(tonnage),
		ElementCode:      element,
		AvgGrade:         grade,
		MetalMass:        round6(metal),
		ExtrapVolume:     round6(core.ExtrapVolume),
		ExtrapRatio:      safeRatio(core.ExtrapVolume, core.TotalVolume),
		Density:          density,
		DensityMode:      densityMode,
		DensitySamples:   densitySamples,
		UnitFormula:      unitFormula,
		CategorySummary:  catSummary,
		FormulaUsage:     usage,
		FormulaUsageText: calc.FormulaUsageText(usage),
		GradeFallback:    gradeFallback,
	}

	// 明细在事务里用的是指针切片（批量插入需要），对外返回值切片，
	// 免得调用方拿到指针后误改到已落库的行。
	itemViews := make([]SectionCalcItem, len(itemRows))
	for i, r := range itemRows {
		itemViews[i] = *r
	}

	result := &SectionCalcResult{
		Summary: summary, Items: itemViews, Chain: chain, Warnings: warnings,
	}
	result.TaskID = completedTaskID
	return result, nil
}

// newSectionChain 新建断面法计算链。
func (s *Service) newSectionChain(ctx context.Context, tx *gorm.DB, mineID, userID, projectID int64,
	in SectionCalcInput, element, densityMode string, unitSchemeID, unitFactorID int64,
	density float64, densitySamples int, core *calc.SectionCalcResult, manifest map[string]any) (*CalcChain, error) {

	code, err := s.repo.ChainNextCode(ctx, projectID)
	if err != nil {
		return nil, err
	}
	// volume_formula 只在"全批同用一个公式"时才落值；混合公式写 NULL，
	// 真实分布看 manifest.formulaUsage。硬塞一个值会让人以为整批都是那个公式。
	var formula *string
	if len(core.FormulaUsage) == 1 {
		for f := range core.FormulaUsage {
			ff := f
			formula = &ff
		}
	}
	row := &CalcChain{
		MineID:           mineID,
		ProjectID:        projectID,
		Code:             code,
		CalcType:         ChainTypeSection,
		DatasetVersionID: in.DatasetVersionID,
		CutoffSchemeID:   &in.CutoffSchemeID,
		UnitSchemeID:     unitSchemeID,
		UnitFactorID:     unitFactorID,
		// 断面法按断面真面积积分，不涉及投影/厚度换算；这两个列是 NOT NULL，
		// 填真厚度 + 水平投影是把"没有这个维度"表达成最中性的取值。
		ThicknessType:      calc.ThicknessTrue,
		ProjectionType:     calc.ProjectionHorizontal,
		VolumeFormula:      formula,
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
			code2, e2 := s.repo.ChainNextCode(ctx, projectID)
			if e2 != nil {
				return nil, e2
			}
			row.Code = code2 + "-2"
			if err := s.repo.ChainInsert(ctx, tx, row); err != nil {
				return nil, err
			}
		} else {
			return nil, err
		}
	}
	return row, nil
}

// ListSectionCalcs 按系列列历史计算（PG-48 选历史结果）。
func (s *Service) ListSectionCalcs(ctx context.Context, mineID, seriesID int64, limit int) ([]SectionCalc, error) {
	if seriesID <= 0 {
		return nil, badParamf("必须指定断面系列（seriesId）")
	}
	rows, err := s.repo.SectionCalcListBySeries(ctx, mineID, seriesID, limit)
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []SectionCalc{}
	}
	return rows, nil
}

// GetSectionCalc 取断面法计算结果 + 逐段明细（API-116）。
func (s *Service) GetSectionCalc(ctx context.Context, mineID, calcID int64) (*SectionCalcResult, error) {
	row, err := s.repo.SectionCalcGet(ctx, mineID, calcID)
	if err != nil {
		return nil, notFoundOr(err, "断面法计算结果不存在或不属于该矿山")
	}
	items, err := s.repo.SectionCalcItemList(ctx, calcID)
	if err != nil {
		return nil, err
	}
	chain, err := s.repo.ChainGet(ctx, mineID, row.ChainID)
	if err != nil && err != ErrNotFound {
		return nil, err
	}

	grades := decodeFloatMap(row.AvgGrades)
	metals := decodeFloatMap(row.MetalMass)
	element := firstKey(grades)
	grade := grades[element]
	metal := metals[element]

	var cats []CategoryAmount
	if len(row.CategorySummary) > 0 {
		_ = json.Unmarshal(row.CategorySummary, &cats)
	}
	usage := map[string]int{}
	if chain != nil {
		var m map[string]any
		if json.Unmarshal(chain.InputManifest, &m) == nil {
			if u, ok := m["formulaUsage"].(map[string]any); ok {
				for k, v := range u {
					if f, ok := v.(float64); ok {
						usage[k] = int(f)
					}
				}
			}
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Seq < items[j].Seq })

	summary := SectionCalcSummary{
		CalcID: row.ID, ChainID: row.ChainID, SeriesID: row.SeriesID,
		FormulaPolicy:    row.FormulaPolicy,
		SegmentCount:     row.SegmentCount,
		TotalVolume:      row.TotalVolume,
		ElementCode:      element,
		AvgGrade:         grade,
		MetalMass:        metal,
		ExtrapVolume:     row.ExtrapVolume,
		ExtrapRatio:      safeRatio(row.ExtrapVolume, row.TotalVolume),
		CategorySummary:  cats,
		FormulaUsage:     usage,
		FormulaUsageText: calc.FormulaUsageText(usage),
		GradeFallback:    true,
	}
	if row.TotalTonnage != nil {
		summary.TotalTonnage = *row.TotalTonnage
	}
	if chain != nil {
		summary.Density = deref(chain.DensityValue)
		summary.DensityMode = chain.DensityMode
		if chain.DensitySampleCount != nil {
			summary.DensitySamples = *chain.DensitySampleCount
		}
	}
	if items == nil {
		items = []SectionCalcItem{}
	}
	return &SectionCalcResult{Summary: summary, Items: items, Chain: chain, Warnings: []string{}}, nil
}

// ===== 两法对比（API-117 / API-118）=====

// CompareResult 两法对比的响应体。
type CompareResult struct {
	CompareID        int64 `json:"compareId"`
	ReserveVersionID int64 `json:"reserveVersionId"`
	// Version 乐观锁版本号（API-118 补说明时要带上，0015 迁移补的列）。
	Version         int                `json:"version"`
	BlockTonnage    float64            `json:"blockTonnage"`
	SectionTonnage  float64            `json:"sectionTonnage"`
	TonnageDiffRate float64            `json:"tonnageDiffRate"`
	BlockMetal      map[string]float64 `json:"blockMetal"`
	SectionMetal    map[string]float64 `json:"sectionMetal"`
	MetalDiffRate   map[string]float64 `json:"metalDiffRate"`
	RequiresNote    bool               `json:"requiresNote"`
	IsExplained     bool               `json:"isExplained"`
	DiffNote        *string            `json:"diffNote"`

	TonnageTolerance float64                `json:"tonnageTolerance"`
	MetalTolerance   float64                `json:"metalTolerance"`
	Categories       []calc.CompareCategory `json:"categories"`
	OverTonnage      bool                   `json:"overTonnage"`
	OverMetal        []string               `json:"overMetal"`
	InputCheck       map[string]any         `json:"inputCheck"`
	SummaryText      string                 `json:"summaryText"`
}

// CreateCompare 两法对比（API-117）。
//
// 流程：四同校验 → 取两侧汇总 → 算差异率（分母断面法）→ 阈值判定 →
// 落 res_compare（同一成果版本一行，重复提交覆盖并返回同一 compareId，即幂等）。
func (s *Service) CreateCompare(ctx context.Context, mineID, userID int64, in CompareCreateInput) (*CompareResult, error) {
	if e := ValidateCompareCreate(&in); e != nil {
		return nil, e
	}
	if ok, err := s.repo.ProjectExists(ctx, mineID, in.ProjectID); err != nil {
		return nil, err
	} else if !ok {
		return nil, errBadParam("项目不存在或不属于该矿山")
	}

	blockChain, err := s.repo.ChainGet(ctx, mineID, in.BlockChainID)
	if err != nil {
		return nil, notFoundOr(err, "块段法计算链不存在")
	}
	if blockChain.CalcType != ChainTypeBlock {
		return nil, errs.New(errs.CodeChainUnusable, fmt.Sprintf(
			"计算链 %s 的类型是 %s，不是块段法（block）", blockChain.Code, blockChain.CalcType))
	}
	sectionCalc, err := s.repo.SectionCalcGet(ctx, mineID, in.SectionCalcID)
	if err != nil {
		return nil, notFoundOr(err, "断面法计算结果不存在")
	}
	if !sectionCalc.IsValid {
		return nil, errs.New(errs.CodeChainUnusable, fmt.Sprintf(
			"断面法计算结果 #%d 已标记为无效，请重算后再对比", sectionCalc.ID))
	}
	sectionChain, err := s.repo.ChainGet(ctx, mineID, sectionCalc.ChainID)
	if err != nil {
		return nil, notFoundOr(err, "断面法计算链不存在（结果与链不配对，请重算）")
	}

	blockTotals, err := s.repo.BlockTotalsByChain(ctx, mineID, blockChain.ID)
	if err != nil {
		return nil, err
	}
	if blockTotals.Count == 0 {
		return nil, errs.New(errs.CodeChainUnusable, fmt.Sprintf(
			"计算链 %s 上没有任何块段计算结果，请先执行块段计算", blockChain.Code))
	}
	sectionMetal := decodeFloatMap(sectionCalc.MetalMass)
	sectionCats := decodeCategoryTonnage(sectionCalc.CategorySummary)

	tolT := s.repo.SettingFloat(ctx, mineID, "reserve.compareThreshold", calc.DefaultTonnageTolerance)
	tolM := s.repo.SettingFloat(ctx, mineID, "reserve.compareMetalThreshold", calc.DefaultMetalTolerance)

	core, cerr := calc.CalcCompare(calc.CompareInput{
		Block: calc.CompareSide{
			Label: "block", Tonnage: blockTotals.Tonnage, Metal: blockTotals.Metal,
			DatasetVersionID:   blockChain.DatasetVersionID,
			CutoffSchemeID:     derefInt64(blockChain.CutoffSchemeID),
			UnitFactorID:       blockChain.UnitFactorID,
			DensityMode:        blockChain.DensityMode,
			DensityValue:       deref(blockChain.DensityValue),
			DensitySampleCount: derefInt(blockChain.DensitySampleCount),
		},
		Section: calc.CompareSide{
			Label: "section", Tonnage: deref(sectionCalc.TotalTonnage), Metal: sectionMetal,
			DatasetVersionID:   sectionChain.DatasetVersionID,
			CutoffSchemeID:     derefInt64(sectionChain.CutoffSchemeID),
			UnitFactorID:       sectionChain.UnitFactorID,
			DensityMode:        sectionChain.DensityMode,
			DensityValue:       deref(sectionChain.DensityValue),
			DensitySampleCount: derefInt(sectionChain.DensitySampleCount),
		},
		BlockCategories:   blockTotals.Categories,
		SectionCategories: sectionCats,
		TonnageTolerance:  tolT,
		MetalTolerance:    tolM,
	})

	// 口径不一致：50030，逐项列出差异（detail 里给数组，前端直接渲染成清单）。
	if cerr != nil && core != nil && !core.Comparable {
		return nil, newErrWithDetails(errs.CodeCompareScopeBad, cerr.Error(), map[string]any{
			"mismatchedFields": core.MismatchedFields,
		})
	}
	if cerr != nil {
		return nil, errs.New(errs.CodeBadParam, cerr.Error())
	}

	// 超差必须带说明。设计是"先存草稿再补说明"，但 DB 的 ck_compare_explained
	// 不允许 |rate| > 5% 且未解释的行存在，所以改成"同一次提交带说明"。
	note := strings.TrimSpace(in.DiffNote)
	if err := calc.CheckDiffNote(note, core.RequiresNote); err != nil {
		return nil, newErrWithDetails(errs.CodeDiffNoNote, err.Error(), map[string]any{
			"tonnageDiffRate": core.TonnageDiffRate,
			"metalDiffRate":   core.MetalDiffRate,
			"requiresNote":    true,
			"minLength":       calc.NoteMinLength,
		})
	}

	var versionID int64
	var compareID int64
	var compareVersion int
	var explained bool
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		versionID = in.ReserveVersionID
		if versionID <= 0 {
			id, derr := s.repo.ReserveVersionDraft(ctx, tx, mineID, in.ProjectID, userID)
			if derr != nil {
				return derr
			}
			versionID = id
		} else if _, verr := s.repo.ReserveVersionGet(ctx, mineID, versionID); verr != nil {
			return notFoundOr(verr, "储量成果版本不存在或不属于该矿山")
		}

		// 分类别只保留超差项进 note 附注没有意义，这里把完整分布放进 block/section_metal？
		// 不——分布留着响应里给前端渲染，落库只存标准字段。
		row := &Compare{
			MineID: mineID, ProjectID: in.ProjectID, ReserveVersionID: versionID,
			BlockTonnage:    f64ptr(blockTotals.Tonnage),
			SectionTonnage:  f64ptr(deref(sectionCalc.TotalTonnage)),
			TonnageDiffRate: f64ptr(core.TonnageDiffRate),
			BlockMetal:      mustJSON(blockTotals.Metal),
			SectionMetal:    mustJSON(sectionMetal),
			// metal_diff_rate 是 numeric(8,4)，装不下多元素；
			// 这里存"最大绝对差异率"，完整分布由两侧 metal jsonb 反算。
			MetalDiffRate: mustJSON(worstMetalRate(core.MetalDiffRate)),
			IsExplained:   core.RequiresNote, // 上面已校验说明必填且合格
			CreatedBy:     userID,
		}
		if note != "" {
			row.DiffNote = &note
		}
		id, ver, uerr := s.repo.CompareUpsert(ctx, tx, row)
		if uerr != nil {
			if isCheckViolation(uerr) {
				return errs.New(errs.CodeDiffNoNote,
					"差异率超过 5%，数据库要求必须填写差异说明（这是硬约束，防止未解释的超差被存档）")
			}
			return uerr
		}
		compareID = id
		compareVersion = ver
		explained = row.IsExplained
		return nil
	})
	if err != nil {
		return nil, err
	}

	res := &CompareResult{
		CompareID: compareID, ReserveVersionID: versionID, Version: compareVersion,
		BlockTonnage:    round6(blockTotals.Tonnage),
		SectionTonnage:  round6(deref(sectionCalc.TotalTonnage)),
		TonnageDiffRate: round4(core.TonnageDiffRate),
		BlockMetal:      blockTotals.Metal, SectionMetal: sectionMetal,
		MetalDiffRate: roundMap4(core.MetalDiffRate),
		RequiresNote:  core.RequiresNote, IsExplained: explained,
		TonnageTolerance: core.TonnageTolerance, MetalTolerance: core.MetalTolerance,
		Categories: core.Categories, OverTonnage: core.OverTonnage, OverMetal: core.OverMetal,
		InputCheck: map[string]any{
			"datasetVersionMatched": true, "cutoffSchemeMatched": true,
			"unitFactorMatched": true, "densityMatched": true, "mismatchedFields": []string{},
		},
	}
	if note != "" {
		res.DiffNote = &note
	}
	res.SummaryText = calc.CompareSummaryText(&calc.CompareResult{
		TonnageDiffRate: core.TonnageDiffRate, OverTonnage: core.OverTonnage,
		TonnageTolerance: core.TonnageTolerance, OverMetal: core.OverMetal,
		MetalTolerance: core.MetalTolerance,
	}, blockTotals.Tonnage, deref(sectionCalc.TotalTonnage))
	return res, nil
}

// SaveCompareNote 保存差异说明（API-118）。
func (s *Service) SaveCompareNote(ctx context.Context, mineID int64, id int64, in CompareNoteInput) (*CompareResult, error) {
	if e := ValidateCompareNote(&in); e != nil {
		return nil, e
	}
	row, err := s.repo.CompareGet(ctx, mineID, id)
	if err != nil {
		return nil, notFoundOr(err, "对比结果不存在或不属于该矿山")
	}
	rate := deref(row.TonnageDiffRate)
	tolT := calc.EffectiveTonnageTolerance(
		s.repo.SettingFloat(ctx, mineID, "reserve.compareThreshold", calc.DefaultTonnageTolerance))
	worstMetal := decodeFirstFloat(row.MetalDiffRate)
	tolM := calc.EffectiveMetalTolerance(
		s.repo.SettingFloat(ctx, mineID, "reserve.compareMetalThreshold", calc.DefaultMetalTolerance))
	requiresNote := math.Abs(rate) > tolT || math.Abs(worstMetal) > tolM

	note := strings.TrimSpace(in.DiffNote)
	if err := calc.CheckDiffNote(note, requiresNote); err != nil {
		return nil, errs.New(errs.CodeDiffNoNote, err.Error())
	}
	explained := requiresNote || note != ""
	if err := s.repo.CompareSetNote(ctx, nil, mineID, id, note, explained, in.Version); err != nil {
		if err == errVersionConflict {
			return nil, errs.New(errs.CodeVersionLocked, fmt.Sprintf(
				"该对比的差异说明已被他人修改（当前版本 %d，提交版本 %d），请刷新后再改", row.Version, in.Version))
		}
		if isCheckViolation(err) {
			return nil, errs.New(errs.CodeDiffNoNote, "差异率超过 5%，说明不能为空")
		}
		return nil, err
	}

	blockMetal := decodeFloatMap(row.BlockMetal)
	sectionMetal := decodeFloatMap(row.SectionMetal)
	rates := make(map[string]float64, len(blockMetal))
	for el, bv := range blockMetal {
		if sv, ok := sectionMetal[el]; ok && sv > 0 {
			rates[el] = round4((bv - sv) / sv)
		}
	}
	out := &CompareResult{
		CompareID: row.ID, ReserveVersionID: row.ReserveVersionID, Version: row.Version + 1,
		BlockTonnage: deref(row.BlockTonnage), SectionTonnage: deref(row.SectionTonnage),
		TonnageDiffRate: round4(rate),
		BlockMetal:      blockMetal, SectionMetal: sectionMetal, MetalDiffRate: rates,
		RequiresNote: requiresNote, IsExplained: explained,
		TonnageTolerance: tolT, MetalTolerance: tolM,
		InputCheck: map[string]any{"mismatchedFields": []string{}},
	}
	if note != "" {
		out.DiffNote = &note
	}
	out.SummaryText = calc.CompareSummaryText(&calc.CompareResult{
		TonnageDiffRate: rate, OverTonnage: math.Abs(rate) > tolT,
		TonnageTolerance: tolT, MetalTolerance: tolM,
	}, out.BlockTonnage, out.SectionTonnage)
	return out, nil
}

// GetCompare 取对比结果（PG-49 打开页面时回显）。
func (s *Service) GetCompare(ctx context.Context, mineID, id int64) (*CompareResult, error) {
	row, err := s.repo.CompareGet(ctx, mineID, id)
	if err != nil {
		return nil, notFoundOr(err, "对比结果不存在或不属于该矿山")
	}
	blockMetal := decodeFloatMap(row.BlockMetal)
	sectionMetal := decodeFloatMap(row.SectionMetal)
	rates := make(map[string]float64, len(blockMetal))
	for el, bv := range blockMetal {
		if sv, ok := sectionMetal[el]; ok && sv > 0 {
			rates[el] = round4((bv - sv) / sv)
		}
	}
	tolT := calc.EffectiveTonnageTolerance(
		s.repo.SettingFloat(ctx, mineID, "reserve.compareThreshold", calc.DefaultTonnageTolerance))
	tolM := calc.EffectiveMetalTolerance(
		s.repo.SettingFloat(ctx, mineID, "reserve.compareMetalThreshold", calc.DefaultMetalTolerance))
	rate := deref(row.TonnageDiffRate)
	out := &CompareResult{
		CompareID: row.ID, ReserveVersionID: row.ReserveVersionID, Version: row.Version,
		BlockTonnage: deref(row.BlockTonnage), SectionTonnage: deref(row.SectionTonnage),
		TonnageDiffRate: round4(rate),
		BlockMetal:      blockMetal, SectionMetal: sectionMetal, MetalDiffRate: rates,
		RequiresNote: math.Abs(rate) > tolT || math.Abs(decodeFirstFloat(row.MetalDiffRate)) > tolM,
		IsExplained:  row.IsExplained, DiffNote: row.DiffNote,
		TonnageTolerance: tolT, MetalTolerance: tolM,
		InputCheck: map[string]any{"mismatchedFields": []string{}},
	}
	out.SummaryText = calc.CompareSummaryText(&calc.CompareResult{
		TonnageDiffRate: rate, OverTonnage: math.Abs(rate) > tolT,
		TonnageTolerance: tolT, MetalTolerance: tolM,
	}, out.BlockTonnage, out.SectionTonnage)
	return out, nil
}

// ===== 内部工具 =====

// resolveSectionDensity 取断面法用的体重。
//
// 与块段法的 resolveDensity 分开写：块段那边能按"块段关联矿段的岩性"取，
// 断面没有岩性维度，只能全矿平均或手工值。合并成一个函数会让两边的
// 语义都变得含糊（"传 nil liths 表示什么？"）。
func (s *Service) resolveSectionDensity(ctx context.Context, mineID int64, mode string, manual float64) (float64, int, string, error) {
	if mode == "manual" {
		if manual <= 1 || manual >= 5 {
			return 0, 0, "", errs.New(errs.CodeGeomBad,
				fmt.Sprintf("手工体重必须在 1.0~5.0 t/m³ 之间（当前 %v）", manual))
		}
		return manual, 0, "", nil
	}
	avg, n, err := s.repo.DensityAvg(ctx, mineID, nil)
	if err != nil {
		return 0, 0, "", err
	}
	if !(avg > 1 && avg < 5) {
		return 0, 0, "", errs.New(errs.CodeChainUnusable,
			"该矿山还没有可用的体重样（geo_sample_density），吨位算不出来。请先导入体重数据，或在计算时选择「手工指定」体重")
	}
	warn := ""
	if mode == "lith_avg" {
		// 断面没有岩性维度，按岩性取体重这条路径在断面法里没有意义。
		warn = "断面法没有岩性维度，体重按全矿加权平均取值（未按岩性区分）"
	}
	return avg, n, warn, nil
}

// unclosedSections 找出「画了一半」的断面号（几何不完整，必须整批拒绝）。
//
// 关键区分：**零轮廓的断面不是未闭合，是无矿断面**。
//
// 几何上矿体总会在某条断面尖灭，那条断面上没有矿体轮廓，面积就是 0。
// 若把它一并判为"未闭合"，带尖灭的系列永远算不出来——而尖灭是常态而非异常。
// 更糟的是 ALG-12 的锥形/楔形两支会变成永不可达的死代码：
// 它们的入口条件正是"一端面积 ≤ 0"。
//
// 真正的"未闭合"是另一种情形：断面上画了轮廓，但某几条没闭合
// （多边形缺闭合点 / 导入器写了一半）。那种断面参与积分会让面积偏小
// 且从计算书上看不出来，所以整批拒绝（EX-33）。
func unclosedSections(secs []SectionSummary) []string {
	bad := make([]string, 0, 4)
	for _, x := range secs {
		if x.PolygonCount == 0 {
			continue // 无矿断面：面积 0，走尖灭分支，不是坏数据
		}
		if !x.IsClosed {
			bad = append(bad, x.SectionNo)
		}
	}
	return bad
}

// subSegmentMap 把请求里的分段数据整理成 by "from→to" 的索引。
func subSegmentMap(in []SectionSubSegmentInput) map[string][]calc.SubSegment {
	out := make(map[string][]calc.SubSegment, len(in))
	for _, s := range in {
		items := make([]calc.SubSegment, 0, len(s.Items))
		for _, it := range s.Items {
			items = append(items, calc.SubSegment{
				Area1: it.Area1, Area2: it.Area2, Distance: it.Distance,
			})
		}
		out[subKey(s.FromSectionNo, s.ToSectionNo)] = items
	}
	return out
}

func subKey(from, to string) string { return from + "\x00" + to }

// conservativeCategory 取两断面类别中更保守的一个（inferred > indicated > measured）。
func conservativeCategory(a, b string) string {
	rank := func(s string) int {
		switch s {
		case "measured":
			return 1
		case "indicated":
			return 2
		case "inferred":
			return 3
		}
		return 0
	}
	if rank(a) >= rank(b) {
		return a
	}
	return b
}

// summarizeSectionCategories 按类别汇总体积/吨位/金属量。
func summarizeSectionCategories(core *calc.SectionCalcResult, density, grade, factor float64) []CategoryAmount {
	idx := map[string]int{}
	out := make([]CategoryAmount, 0, 3)
	for _, it := range core.Items {
		if it.Skipped {
			continue
		}
		cat := it.ReserveCategory
		if cat == "" {
			cat = "unclassified"
		}
		i, ok := idx[cat]
		if !ok {
			i = len(out)
			idx[cat] = i
			out = append(out, CategoryAmount{Category: cat})
		}
		t := it.Volume * density
		out[i].Volume += it.Volume
		out[i].Tonnage += t
		out[i].Metal += t * grade * factor
		out[i].Segments++
	}
	order := map[string]int{"measured": 1, "indicated": 2, "inferred": 3, "unclassified": 9}
	sort.SliceStable(out, func(i, j int) bool { return order[out[i].Category] < order[out[j].Category] })
	for i := range out {
		out[i].Volume = round6(out[i].Volume)
		out[i].Tonnage = round6(out[i].Tonnage)
		out[i].Metal = round6(out[i].Metal)
	}
	return out
}

// mapSectionCalcErr 把 calc.CalcSection 的错误翻译成业务错误码。
//
// 三类的处置动作完全不同，所以必须分开：
//
//	间距类 → 50011（补断面 / 改位置）
//	分段数据缺失 → 50024（几何参数不完整，补分段数据）
//	面积非法 → 50024（改轮廓）
func mapSectionCalcErr(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "间距") || strings.Contains(msg, "距离"):
		return errs.New(errs.CodeSectionTooFew, msg)
	case strings.Contains(msg, "分段") || strings.Contains(msg, "subdivided"):
		return newErrWithDetails(errs.CodeGeomBad, msg, map[string]any{
			"hint": "两断面夹角 > 5°，需按对应点分段（segments.subSegments）后重算",
		})
	default:
		return errs.New(errs.CodeGeomBad, msg)
	}
}

// worstMetalRate 取金属量差异率中绝对值最大的那个（numeric 列只能存一个值）。
func worstMetalRate(m map[string]float64) float64 {
	var worst float64
	for _, v := range m {
		if math.Abs(v) > math.Abs(worst) {
			worst = v
		}
	}
	return worst
}

// safeRatio 安全除法（分母为 0 返回 0）。
func safeRatio(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}

// decodeFloatMap 解 jsonb → map[string]float64。
func decodeFloatMap(b []byte) map[string]float64 {
	out := map[string]float64{}
	if len(b) == 0 {
		return out
	}
	_ = json.Unmarshal(b, &out)
	return out
}

// decodeCategoryTonnage 从 category_summary 里抽"类别 → 吨位"。
func decodeCategoryTonnage(b []byte) map[string]float64 {
	out := map[string]float64{}
	if len(b) == 0 {
		return out
	}
	var rows []CategoryAmount
	if json.Unmarshal(b, &rows) != nil {
		return out
	}
	for _, r := range rows {
		out[r.Category] = r.Tonnage
	}
	return out
}

// decodeFirstFloat 取 jsonb 里的第一个数值（metal_diff_rate 存的是单值）。
func decodeFirstFloat(b []byte) float64 {
	if len(b) == 0 {
		return 0
	}
	var v float64
	if json.Unmarshal(b, &v) == nil {
		return v
	}
	var m map[string]float64
	if json.Unmarshal(b, &m) == nil {
		for _, x := range m {
			return x
		}
	}
	return 0
}

// firstKey 取 map 里唯一的键（单元素场景用）。
func firstKey(m map[string]float64) string {
	for k := range m {
		return k
	}
	return ""
}

// roundMap4 批量保留 4 位小数。
func roundMap4(m map[string]float64) map[string]float64 {
	out := make(map[string]float64, len(m))
	for k, v := range m {
		out[k] = round4(v)
	}
	return out
}

// derefInt64 取指针值（nil → 0）。
func derefInt64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// derefInt 取指针值（nil → 0）。
func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// isCheckViolation 判断 PostgreSQL CHECK 约束冲突（SQLSTATE 23514）。
//
// 两法对比里它只有一个来源：ck_compare_explained 拒绝了"超差但未解释"的行。
// 抓不到这个码，用户会看到"服务器内部错误"，而真正该做的是让他填说明。
func isCheckViolation(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "23514") || strings.Contains(s, "check constraint")
}

// newErrWithDetails 构造带结构化细节的业务错误。
//
// errs.New 只接受 (code, msg)，details 要用字段赋值；本文件有多处需要把
// 差异项/分段提示塞进 detail，抽一个构造器比每处写三行清楚。
func newErrWithDetails(code int, msg string, details any) *errs.Error {
	e := errs.New(code, msg)
	e.Details = details
	return e
}
