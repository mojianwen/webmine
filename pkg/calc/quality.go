// quality.go 数据质量评分（F-B14），纯函数。
//
// 设计依据：5.4 表 41 geo_quality_report（score 百分制 + dims 六维 + deductions 扣分明细）。
//
// 维度定义（每维 0~100，总分等权平均）：
//
//	进尺完整度  孔深>0 的孔占比
//	测斜完整度  **实测**测斜点≥2 且首点深度≈0 的孔占比（推算点不算）
//	轨迹可用性  实测或推算点≥2 的孔占比（与上一维分开计：补推算不能冒充实测）
//	样品覆盖    样品总长 / 应采段（矿体段）总长（封顶 100；无编录时不参与评分）
//	编录覆盖    有样品或岩性的孔占比（整孔无编录是最容易被"0 问题"掩盖的缺资料）
//	品位完整度  有**有效**品位值的样品占比（整元素全 0 的占位不算有效）
//	体重覆盖    有体重记录的样品（或岩性）占比
//	区间合规    无重叠/无超孔深/无倒挂的样品占比
//	内外检      内检≥10%、外检≥5% 的达成率（规范硬指标）
package calc

import "fmt"

// QualityDim 维度键（与 geo_quality_report.dims 的 jsonb 键一致，用中文便于报告直出）。
const (
	DimDrilling     = "进尺完整度"
	DimSurvey       = "测斜完整度"
	DimSurveyUsable = "轨迹可用性"
	DimSampleCov    = "样品覆盖"
	DimLogging      = "编录覆盖"
	DimGrade        = "品位完整度"
	DimDensity      = "体重覆盖"
	DimCompliance   = "区间合规"
	DimCheck        = "内外检"
)

// QualityInput 质量评分输入：由 service 层用聚合 SQL 得到，避免把全表拉进内存。
type QualityInput struct {
	HoleCount         int     // 钻孔总数
	HoleWithDepth     int     // 孔深>0 的孔数
	HoleWithSurvey    int     // 实测测斜完整（≥2 点且首点≈0）的孔数
	HoleSurveyUsable  int     // 实测或推算测斜可用（≥2 点）的孔数；0 表示未提供该维
	HoleWithLogging   int     // 有样品或有岩性的孔数；0 表示未提供该维
	TotalDepth        float64 // 孔深总和（仅用于报告说明，不再当样品覆盖分母）
	SampleCovBase     float64 // 应采段总长（矿体段 ORE 的区间合计）；<=0 表示该维不参与评分
	SampleTotalLen    float64 // 样品总长度
	SampleCount       int     // 样品总数
	SampleWithGrade   int     // 至少有一个非空品位值的样品数
	SampleGradeValid  int     // 至少有一个"有效"品位值（排除整元素全 0 占位）；0 时回退 SampleWithGrade
	SampleWithDensity int     // 有体重记录（含岩性/全矿均值）的样品数
	SampleCompliant   int     // 区间合规（无重叠/无超深/无倒挂）的样品数
	InnerCheckCount   int     // 内检记录数
	OuterCheckCount   int     // 外检记录数
	// ExtraProvided 是否提供了"轨迹可用性/编录覆盖/内外检"三项数据。
	//
	// 用显式标志而不是"值为 0 就当作未提供"：内外检 0 条是**真实的 0 分**（规范硬指标缺失），
	// 不能因为 0 就悄悄退出评分——那正是这次要修的"假绿灯"。
	ExtraProvided bool
}

// Deduction 扣分明细项（报告"扣在哪"必须能下钻）。
type Deduction struct {
	Dim    string  `json:"dim"`
	Item   string  `json:"item"`
	Points float64 `json:"points"` // 扣掉的分数；0 表示仅说明、未扣分
	Reason string  `json:"reason"`
}

// QualityResult 质量评分结果。
type QualityResult struct {
	Score      float64            `json:"score"`
	Dims       map[string]float64 `json:"dims"`
	Deductions []Deduction        `json:"deductions"`
}

// dimWeights 各维权重（等权；若日后要按矿种调整，改这里一处）。
var dimWeights = map[string]float64{
	DimDrilling:     1.0,
	DimSurvey:       1.0,
	DimSurveyUsable: 1.0,
	DimSampleCov:    1.0,
	DimLogging:      1.0,
	DimGrade:        1.0,
	DimDensity:      1.0,
	DimCompliance:   1.0,
	DimCheck:        1.0,
}

// QualityScore 计算百分制质量评分。
//
// 空数据集（无孔）直接返回 0 分并在 deductions 里说明原因——不返回 100 分，
// 那会让"空库"看起来质量完美。
func QualityScore(in QualityInput) QualityResult {
	res := QualityResult{Dims: map[string]float64{}, Deductions: []Deduction{}}

	if in.HoleCount == 0 {
		res.Score = 0
		res.Deductions = append(res.Deductions, Deduction{
			Dim: DimDrilling, Item: "钻孔", Points: 100,
			Reason: "数据集中没有任何钻孔，无法评分",
		})
		return res
	}

	ratio := func(num, den int) float64 {
		if den <= 0 {
			return 0
		}
		return float64(num) / float64(den) * 100
	}

	// 1 进尺完整度
	res.Dims[DimDrilling] = clamp100(ratio(in.HoleWithDepth, in.HoleCount))
	// 2 测斜完整度（只认实测：补推算点不能把这一维刷上去）
	res.Dims[DimSurvey] = clamp100(ratio(in.HoleWithSurvey, in.HoleCount))
	// 3 样品覆盖（封顶 100，超采不影响评分）
	// 分母必须是"应采段（矿体段）"而不是全孔深：刻槽采样不采围岩，
	// 用全孔深会把正常的选区采样误判成数据缺失（南坪库 15.2% 的假扣分）。
	// 没有岩性编录就没有分母，此时该维退出评分，不按 0 分冤枉数据。
	if in.SampleCovBase > 0 {
		res.Dims[DimSampleCov] = clamp100(in.SampleTotalLen / in.SampleCovBase * 100)
	}
	// 4 品位完整度（有效值口径：整元素全 0 的占位不算"有品位"）
	gradeNum := in.SampleWithGrade
	if in.SampleGradeValid > 0 {
		gradeNum = in.SampleGradeValid
	}
	res.Dims[DimGrade] = clamp100(ratio(gradeNum, in.SampleCount))
	// 5 体重覆盖
	res.Dims[DimDensity] = clamp100(ratio(in.SampleWithDensity, in.SampleCount))
	// 6 区间合规
	res.Dims[DimCompliance] = clamp100(ratio(in.SampleCompliant, in.SampleCount))

	// 7~9 复验补充的三维（只有调用方明确提供时才参与，存量调用行为不变）
	if in.ExtraProvided {
		res.Dims[DimSurveyUsable] = clamp100(ratio(in.HoleSurveyUsable, in.HoleCount))
		res.Dims[DimLogging] = clamp100(ratio(in.HoleWithLogging, in.HoleCount))
		if in.SampleCount > 0 {
			// 规范：内检 ≥10%、外检 ≥5%（占基本分析样品数）。达成率取两者均值，
			// 任一未达标都按同比例扣分——不搞"内检好就抵外检缺"的互相抵消。
			inner := clamp100(float64(in.InnerCheckCount) / (float64(in.SampleCount) * 0.10) * 100)
			outer := clamp100(float64(in.OuterCheckCount) / (float64(in.SampleCount) * 0.05) * 100)
			res.Dims[DimCheck] = round2((inner + outer) / 2)
		}
	}

	// 加权总分：只对实际参与评分的维度求平均（无分母的维度不拉低总分）
	var sumW, sumWV float64
	for dim, w := range dimWeights {
		if _, ok := res.Dims[dim]; !ok {
			continue
		}
		sumW += w
		sumWV += w * res.Dims[dim]
	}
	res.Score = 0
	if sumW > 0 {
		res.Score = round2(sumWV / sumW)
	}

	// 扣分明细：低于 100 的维度逐条列出，points = 权重×差距/总权重
	for dim, v := range res.Dims {
		if v >= 99.995 {
			continue
		}
		gap := 100 - v
		w := dimWeights[dim]
		if sumW > 0 {
			gap = gap * w / sumW
		}
		res.Deductions = append(res.Deductions, Deduction{
			Dim:    dim,
			Item:   dimItem(dim),
			Points: round2(gap),
			Reason: dimReason(dim, in),
		})
	}
	// 未参与评分的维度也要在报告里留痕，否则用户不知道六维为何少了一维
	if in.SampleCovBase <= 0 {
		res.Deductions = append(res.Deductions, Deduction{
			Dim: DimSampleCov, Item: "样品覆盖未参与评分", Points: 0,
			Reason: "数据集无矿体段编录，缺少评分分母",
		})
	}
	return res
}

func clamp100(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func round2(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}

func dimItem(dim string) string {
	switch dim {
	case DimDrilling:
		return "孔深缺失或为 0"
	case DimSurvey:
		return "实测测斜点不足或首点深度不为 0"
	case DimSurveyUsable:
		return "轨迹点不足（实测与推算合计仍 <2 点）"
	case DimSampleCov:
		return "样品未覆盖应采段"
	case DimLogging:
		return "存在整孔无编录（既无样品也无岩性）"
	case DimGrade:
		return "样品缺有效化验品位"
	case DimDensity:
		return "样品缺体重记录"
	case DimCompliance:
		return "样品区间重叠/超孔深/深度倒挂"
	case DimCheck:
		return "内检/外检数量未达规范比例"
	}
	return dim
}

func dimReason(dim string, in QualityInput) string {
	switch dim {
	case DimDrilling:
		return fmt.Sprintf("%d/%d 个钻孔有有效孔深", in.HoleWithDepth, in.HoleCount)
	case DimSurvey:
		return fmt.Sprintf("%d/%d 个钻孔有实测测斜（≥2 点且首点深度 0，推算点不计）", in.HoleWithSurvey, in.HoleCount)
	case DimSurveyUsable:
		return fmt.Sprintf("%d/%d 个钻孔轨迹可用（实测或推算 ≥2 点）", in.HoleSurveyUsable, in.HoleCount)
	case DimSampleCov:
		return fmt.Sprintf("样品总长 %.2f m / 应采段总长 %.2f m", in.SampleTotalLen, in.SampleCovBase)
	case DimLogging:
		return fmt.Sprintf("%d/%d 个钻孔有编录（样品或岩性）", in.HoleWithLogging, in.HoleCount)
	case DimGrade:
		gradeNum := in.SampleWithGrade
		if in.SampleGradeValid > 0 {
			gradeNum = in.SampleGradeValid
		}
		return fmt.Sprintf("%d/%d 个样品有有效品位（整元素全 0 的占位不算）", gradeNum, in.SampleCount)
	case DimDensity:
		return fmt.Sprintf("%d/%d 个样品有体重记录（含岩性均值）", in.SampleWithDensity, in.SampleCount)
	case DimCompliance:
		return fmt.Sprintf("%d/%d 个样品区间合规", in.SampleCompliant, in.SampleCount)
	case DimCheck:
		needInner := float64(in.SampleCount) * 0.10
		needOuter := float64(in.SampleCount) * 0.05
		return fmt.Sprintf("内检 %d 条（应≥%.0f）/ 外检 %d 条（应≥%.0f），均按基本分析样品数计",
			in.InnerCheckCount, needInner, in.OuterCheckCount, needOuter)
	}
	return ""
}
