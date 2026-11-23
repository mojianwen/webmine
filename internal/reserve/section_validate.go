// section_validate.go 断面法的输入校验与几何构造（纯函数 + 错误码判定）。
//
// 分工与主线1/2 一致：这里只回答"给定输入该报哪个码"，不碰数据库。
// 需要连库的判定（项目存在、断面归属、外推距离上限）在 service 层，
// 但错误码的选择仍集中在这里，方便单测逐条钉死。
package reserve

import (
	"fmt"
	"strings"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// ===== 请求结构 =====

// SectionSeriesCreateInput 创建断面系列（API-110）。
//
// 数值字段用 JSON number（与主线1/2 一致）。设计示例里写成 "90.00" 这种
// 字符串形态是文档排版习惯，前端按数字发；若将来要兼容字符串，
// 在 handler 层加一个 flexFloat 即可，不必改这一层。
type SectionSeriesCreateInput struct {
	ProjectID        int64   `json:"projectId"`
	Code             string  `json:"code"` // 可空，空则自动 SS1/SS2
	Name             string  `json:"name"`
	DirectionMode    string  `json:"directionMode"`
	Azimuth          float64 `json:"azimuth"`
	Spacing          float64 `json:"spacing"`
	StartStation     float64 `json:"startStation"`
	EndStation       float64 `json:"endStation"`
	CutThickness     float64 `json:"cutThickness"`
	LevelID          *int64  `json:"levelId"`
	DatasetVersionID int64   `json:"datasetVersionId"`
	ManifestHash     string  `json:"manifestHash"`
}

// SectionPolygonInput 单条轮廓（API-112）。
//
// Coordinates 是断面局部坐标 [U, V]：U = 水平距基线，V = 高程。
// 首尾可以不重复，服务端自动闭合（设计要求）。
type SectionPolygonInput struct {
	PolygonNo       string       `json:"polygonNo"`
	Kind            string       `json:"kind"`
	Coordinates     [][2]float64 `json:"coordinates"`
	SourceSegmentID *int64       `json:"sourceSegmentId"`
	IsExtrapolated  bool         `json:"isExtrapolated"`
}

// SectionPolygonsInput 保存断面轮廓（API-112，全量覆盖）。
type SectionPolygonsInput struct {
	Version  int                   `json:"version"`
	Polygons []SectionPolygonInput `json:"polygons"`
}

// SectionTaperInput 尖灭（API-113）。
type SectionTaperInput struct {
	PolygonID     int64       `json:"polygonId"`
	TaperType     string      `json:"taperType"`  // to_point / to_line
	TaperPoint    *[2]float64 `json:"taperPoint"` // to_point 必填
	TaperObjectID *int64      `json:"taperObjectId"`
	BasisType     string      `json:"basisType"`
	AreaAfter     *float64    `json:"areaAfter"`
}

// SectionExtrapInput 外推（API-114）。
type SectionExtrapInput struct {
	ExtrapType  string   `json:"extrapType"` // scale_area / distance / azimuth_dip
	Distance    *float64 `json:"distance"`
	ScaleRatio  *float64 `json:"scaleRatio"`
	Azimuth     *float64 `json:"azimuth"`
	Dip         *float64 `json:"dip"`
	VolumeAdded *float64 `json:"volumeAdded"`
	BasisType   string   `json:"basisType"`
}

// SectionSubSegmentItem 一个分段的面积与距离。
type SectionSubSegmentItem struct {
	Area1    float64 `json:"area1"`
	Area2    float64 `json:"area2"`
	Distance float64 `json:"distance"`
}

// SectionSubSegmentInput 分段梯形的分段数据（公式④）。
//
// 设计说"把两断面按对应点连线拆成 i 段"，切分本身是几何活（有两条断面的
// 轮廓才能切）。所以这里允许客户端把切好的段传上来，传了就用，
// 没传且 γ > 5° 就报错——绝不悄悄退化用梯形（设计算例：少算 25%）。
type SectionSubSegmentInput struct {
	FromSectionNo string                  `json:"fromSectionNo"`
	ToSectionNo   string                  `json:"toSectionNo"`
	Items         []SectionSubSegmentItem `json:"items"`
}

// SectionCalcInput 断面法计算（API-115）。
type SectionCalcInput struct {
	SeriesID         int64   `json:"seriesId"`
	ProjectID        int64   `json:"projectId"`
	FormulaPolicy    string  `json:"formulaPolicy"`  // auto / 五分支之一
	OverrideReason   string  `json:"overrideReason"` // policy ≠ auto 时必填（50026）
	DensityMode      string  `json:"densityMode"`
	DensityValue     float64 `json:"densityValue"`
	GradePolicy      string  `json:"gradePolicy"`
	ElementCode      string  `json:"elementCode"`
	DatasetVersionID int64   `json:"datasetVersionId"`
	CutoffSchemeID   int64   `json:"cutoffSchemeId"`
	UnitFactorID     int64   `json:"unitFactorId"` // 0 = 用当前方案自动解析
	ManifestHash     string  `json:"manifestHash"`
	ReuseChainID     int64   `json:"reuseChainId"`
	MoistureEnabled  bool    `json:"moistureEnabled"`

	// SubSegments 分段梯形的分段数据（按断面对给出，可选）。
	SubSegments []SectionSubSegmentInput `json:"subSegments"`
}

// CompareCreateInput 两法对比（API-117）。
type CompareCreateInput struct {
	ProjectID        int64 `json:"projectId"`
	BlockChainID     int64 `json:"blockChainId"`
	SectionCalcID    int64 `json:"sectionCalcId"`
	ReserveVersionID int64 `json:"reserveVersionId"`

	// DiffNote 差异说明。
	//
	// 设计是「POST 先存草稿（is_explained=false）→ PATCH 补说明」两步。
	// 但 res_compare 的 ck_compare_explained 写死了
	// 「|tonnage_diff_rate| > 0.05 时 is_explained 必须为 true」，
	// 两步走根本插不进去（23514）。所以这里让 POST 直接带上说明：
	// 超差又没带 → 50012，并且把算好的差异塞进 detail 供前端渲染。
	DiffNote string `json:"diffNote"`
}

// CompareNoteInput 保存差异说明（API-118）。
type CompareNoteInput struct {
	Version  int    `json:"version"`
	DiffNote string `json:"diffNote"`
}

// ===== 校验：系列（API-110）=====

// DefaultCutThickness 切图厚度默认值（与 DDL 的 DEFAULT 3 一致）。
//
// 设计原文写"≥ 0，默认 0"，但 0004 的 ck_series_cut 要求 cut_thickness > 0。
// 两者冲突时按 DDL 走（它是硬约束，写 0 会被 23514 拒），
// 传 0 或省略时落到 3 m——这是本模块唯一一处"静默取默认值"，
// 因为它有明确业务含义（切图厚度决定哪些工程被纳入断面），
// 而不是一个可以取 0 的开关。
const DefaultCutThickness = 3.0

// ValidateSectionSeries 校验系列创建参数。
//
// 返回估算的断面条数（≥ 2），供 service 直接用来生成。
func ValidateSectionSeries(in *SectionSeriesCreateInput) (int, error) {
	if in.ProjectID <= 0 {
		return 0, badParamf("必须指定项目（projectId）")
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return 0, badParamf("系列名称不能为空")
	}
	if len([]rune(in.Name)) > 128 {
		return 0, badParamf("系列名称不能超过 128 字")
	}
	switch in.DirectionMode {
	case SectionDirectionExploreLine, SectionDirectionAzimuth, SectionDirectionManual:
	case "":
		in.DirectionMode = SectionDirectionAzimuth
	default:
		return 0, badParamf("定位方式 %q 非法（explore_line / azimuth / manual）", in.DirectionMode)
	}
	if in.Azimuth < 0 || in.Azimuth >= 360 {
		return 0, badParamf("断面方位角必须落在 [0, 360) 度（当前 %v）", in.Azimuth)
	}
	if in.Spacing <= 0 {
		return 0, badParamf("断面间距必须大于 0（当前 %v m）", in.Spacing)
	}
	if in.EndStation <= in.StartStation {
		return 0, badParamf("终止桩号必须大于起始桩号（当前 %v ≤ %v）", in.EndStation, in.StartStation)
	}
	if in.CutThickness <= 0 {
		in.CutThickness = DefaultCutThickness
	}
	if in.DatasetVersionID <= 0 {
		return 0, badParamf("必须锁定数据集版本（datasetVersionId），否则断面切制结果不可追溯")
	}

	n := sectionCountOf(in.StartStation, in.EndStation, in.Spacing)
	if n < 2 {
		return 0, errs.New(errs.CodeSectionTooFew, fmt.Sprintf(
			"桩号区间 %v~%v 按 %v m 间距只能切出 %d 条断面，至少需要 2 条才能积分：请缩小间距或扩大桩号区间",
			in.StartStation, in.EndStation, in.Spacing, n))
	}
	if n > SectionMaxSections {
		return 0, badParamf(
			"按当前间距会切出 %d 条断面，超过单次上限 %d 条：请先确认间距单位是不是米（常见误填：把 50 m 填成 0.5）",
			n, SectionMaxSections)
	}
	return n, nil
}

// sectionCountOf 桩号区间内的断面条数。
//
// 用 floor((end-start)/spacing) + 1，并且对浮点误差留 1e-9 容差：
// start=0、end=1500、spacing=50 时 (1500/50)=30.000000000000004，
// 不加容差会算出 31 条，最后一条落在 1500.0000000000002 上——
// 断面位置凭空多出 2e-13 m，肉眼看不见但会让"桩号=1500"这条断面
// 既不是 1500 也不是下一条，验收时对不上。
func sectionCountOf(start, end, spacing float64) int {
	if spacing <= 0 || end <= start {
		return 0
	}
	k := (end - start) / spacing
	n := int(k + 1e-9)
	return n + 1
}

// ===== 校验：轮廓（API-112）=====

// PolygonWKT 由断面局部坐标构造 WKT 多边形（自动闭合，Z=0）。
//
// 断面局部坐标是二维的（U 水平、V 高程），而列类型是 PolygonZ，
// 所以每条坐标补一个 z=0。用 ST_Force3D 也可以，但那样多一层函数调用，
// 日志里看到的 SQL 也更难读。
func PolygonWKT(coords [][2]float64) string {
	var sb strings.Builder
	sb.WriteString("POLYGON((")
	for i, c := range coords {
		if i > 0 {
			sb.WriteString(", ")
		}
		fmt.Fprintf(&sb, "%s %s 0", num6(c[0]), num6(c[1]))
	}
	// 闭合：首尾不同则补首点
	if len(coords) > 0 {
		first, last := coords[0], coords[len(coords)-1]
		if first[0] != last[0] || first[1] != last[1] {
			fmt.Fprintf(&sb, ", %s %s 0", num6(first[0]), num6(first[1]))
		}
	}
	sb.WriteString("))")
	return sb.String()
}

// num6 六位小数定点输出（坐标精度到微米，远高于测量精度，且避免科学计数法）。
//
// WKT 里出现 1e-07 这种写法是合法的，但 GEOS 解析后坐标会有 1e-7 的抖动，
// ST_Area 与鞋带公式的交叉校验就会被这点抖动放大成"不一致"。
func num6(v float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.6f", v), "0"), ".")
}

// ValidateSectionPolygons 校验轮廓数组（API-112）。
//
// 三条硬规矩（对应 ALG-11 的 C1~C3 与错误码 50004 / 50007）：
//
//	① 顶点 ≥ 3 个不同点（去重后），否则构不成多边形 → 50004；
//	② 面积 > 0（三点共线时 ST_Area = 0）→ 50007；
//	③ 夹石面积必须严格小于所在矿体面积（C3）→ 50007。
//
// 自交（ST_IsValid）在这里不做——那要几何引擎，交给 service 用 SQL 判。
func ValidateSectionPolygons(in *SectionPolygonsInput) error {
	if in.Version <= 0 {
		return badParamf("必须带上断面当前版本号（version），否则并发保存会互相覆盖")
	}
	if len(in.Polygons) > 20 {
		return badParamf("单个断面最多 20 条轮廓（当前 %d 条）：更多请拆断面", len(in.Polygons))
	}
	seen := make(map[string]bool, len(in.Polygons))
	var oreArea, wasteArea float64
	for i := range in.Polygons {
		p := &in.Polygons[i]
		p.PolygonNo = strings.TrimSpace(p.PolygonNo)
		if p.PolygonNo == "" {
			return badParamf("第 %d 条轮廓缺少编号（polygonNo）", i+1)
		}
		if seen[p.PolygonNo] {
			return badParamf("轮廓编号 %q 在同一断面内重复", p.PolygonNo)
		}
		seen[p.PolygonNo] = true

		kind, ok := normalizePolygonKind(p.Kind)
		if !ok {
			return badParamf("轮廓 %s 的类型 %q 非法（ore 矿体 / waste 夹石 / hole 空洞）", p.PolygonNo, p.Kind)
		}
		p.Kind = kind

		pts := dedupeRing(p.Coordinates)
		if len(pts) < 3 {
			return errs.New(errs.CodeSectionOpen, fmt.Sprintf(
				"轮廓 %s 只有 %d 个不同顶点，构不成闭合多边形：至少需要 3 个点",
				p.PolygonNo, len(pts)))
		}
		area := calc.ShoelaceSignedArea(toPoint2D(pts))
		if area == 0 {
			return errs.New(errs.CodeSectionSelfInt, fmt.Sprintf(
				"轮廓 %s 的面积为 0（顶点共线或顺序混乱）：请检查轮廓顶点", p.PolygonNo))
		}
		switch kind {
		case PolygonKindOre:
			oreArea += absFloat(area)
		case PolygonKindWaste:
			wasteArea += absFloat(area)
		}
		p.Coordinates = pts
	}
	// C3：夹石面积必须严格小于矿体面积，否则"扣完是负数"
	if len(in.Polygons) > 0 && wasteArea >= oreArea && oreArea > 0 {
		return errs.New(errs.CodeSectionSelfInt, fmt.Sprintf(
			"夹石总面积 %.2f m² 不小于矿体面积 %.2f m²：查一下是不是把夹石和矿体标反了，或夹石画到了矿体之外",
			wasteArea, oreArea))
	}
	return nil
}

// normalizePolygonKind 归一化轮廓类型。
//
// 设计与 DDL 在这里不一致：API-112 写 kind ∈ ore/waste/hole，
// 但 ck_polygon_kind 只允许 ore/waste/outline。两边都要能用，
// 所以把 hole 归一到 outline——空洞在面积计算里本来就不参与，
// 与 outline 的处置完全一样。
func normalizePolygonKind(k string) (string, bool) {
	switch strings.TrimSpace(k) {
	case PolygonKindOre:
		return PolygonKindOre, true
	case PolygonKindWaste:
		return PolygonKindWaste, true
	case PolygonKindOutline, "hole":
		return PolygonKindOutline, true
	default:
		return "", false
	}
}

// dedupeRing 去掉首尾重复点与相邻重复点。
func dedupeRing(coords [][2]float64) [][2]float64 {
	out := make([][2]float64, 0, len(coords))
	for _, c := range coords {
		if len(out) > 0 {
			last := out[len(out)-1]
			if sameCoord(last, c) {
				continue
			}
		}
		out = append(out, c)
	}
	// 首尾相同再砍一次
	for len(out) >= 2 && sameCoord(out[0], out[len(out)-1]) {
		out = out[:len(out)-1]
	}
	return out
}

// sameCoord 两点是否重合（1e-9，远小于任何测量精度）。
func sameCoord(a, b [2]float64) bool {
	return absFloat(a[0]-b[0]) <= 1e-9 && absFloat(a[1]-b[1]) <= 1e-9
}

// toPoint2D 断面局部坐标 → calc 的点类型（E 当 U、N 当 V）。
func toPoint2D(coords [][2]float64) []calc.Point2D {
	out := make([]calc.Point2D, len(coords))
	for i, c := range coords {
		out[i] = calc.Point2D{E: c[0], N: c[1]}
	}
	return out
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// ===== 校验：尖灭（API-113）=====

// ValidateSectionTaper 校验尖灭参数。
func ValidateSectionTaper(in *SectionTaperInput) error {
	if in.PolygonID <= 0 {
		return badParamf("必须指定要尖灭的轮廓（polygonId）")
	}
	switch in.TaperType {
	case TaperTypePoint:
		if in.TaperPoint == nil {
			return badParamf("尖灭到点必须给尖灭点坐标（taperPoint: [U, V]）")
		}
	case TaperTypeLine:
		if in.TaperObjectID == nil || *in.TaperObjectID <= 0 {
			// 设计原话："到线时必填，禁止随手画线"——线必须来自已有图形对象，
			// 否则尖灭依据无法复核。
			return badParamf("尖灭到线必须指定界线对象（taperObjectId）：不允许随手画一条线当依据")
		}
	default:
		return badParamf("尖灭方式 %q 非法（to_point 到点 / to_line 到线）", in.TaperType)
	}
	switch in.BasisType {
	case TaperBasisHoleBoundary, TaperBasisFault, TaperBasisLithology, TaperBasisLevel, TaperBasisManual:
	case "":
		in.BasisType = TaperBasisManual
	default:
		return badParamf("尖灭依据 %q 非法（hole_boundary / fault / lithology / level / manual）", in.BasisType)
	}
	if in.AreaAfter != nil && *in.AreaAfter < 0 {
		return badParamf("尖灭后面积不能为负（当前 %v m²）", *in.AreaAfter)
	}
	return nil
}

// ===== 校验：外推（API-114）=====

// ValidateSectionExtrap 校验外推参数。
//
// maxDistance 是允许的外推距离上限（工程间距 × 倍数，TBD-02）。
// 传 0 表示不做上限校验（间距未知时）。
func ValidateSectionExtrap(in *SectionExtrapInput, maxDistance float64) error {
	switch in.ExtrapType {
	case ExtrapTypeDistance:
		if in.Distance == nil || *in.Distance <= 0 {
			return badParamf("按距离外推必须给外推距离（distance > 0）")
		}
	case ExtrapTypeScaleArea:
		if in.ScaleRatio == nil || *in.ScaleRatio <= 0 {
			return badParamf("按面积缩放外推必须给缩放比例（scaleRatio > 0）")
		}
		if *in.ScaleRatio > 3 {
			return badParamf("面积缩放比例 %v 过大：超过 3 倍等于凭空造出两个断面", *in.ScaleRatio)
		}
	case ExtrapTypeAzimuthDip:
		if in.Azimuth == nil || in.Dip == nil {
			return badParamf("按方位倾角外推必须同时给 azimuth 与 dip")
		}
	default:
		return badParamf("外推方式 %q 非法（scale_area / distance / azimuth_dip）", in.ExtrapType)
	}
	if in.Distance != nil && *in.Distance < 0 {
		return badParamf("外推距离不能为负（当前 %v m）", *in.Distance)
	}
	// 外推距离上限（50005）：超过工程间距的若干倍就要求改小或写理由。
	// 这里只在明确给了距离时校验——面积缩放/方位倾角外推没有"距离"这个量。
	if in.Distance != nil && maxDistance > 0 && *in.Distance > maxDistance {
		return errs.New(errs.CodeExtrapOver, fmt.Sprintf(
			"外推距离 %v m 超过上限 %v m（工程间距 × 倍数）：请改小，或在依据里写明超限理由",
			*in.Distance, maxDistance))
	}
	if in.VolumeAdded != nil && *in.VolumeAdded < 0 {
		return badParamf("外推新增体积不能为负（当前 %v m³）", *in.VolumeAdded)
	}
	return nil
}

// ===== 校验：断面法计算（API-115）=====

// formulaPolicyAllowed 公式策略白名单（与 ck_seccalc_policy 逐字对齐）。
var formulaPolicyAllowed = []string{
	calc.PolicyAuto, calc.FormulaTrapezoid, calc.FormulaFrustum,
	calc.FormulaWedge, calc.FormulaCone, calc.FormulaSubdivided,
}

// ValidateSectionCalc 校验断面法计算参数。
func ValidateSectionCalc(in *SectionCalcInput) error {
	if in.SeriesID <= 0 {
		return badParamf("必须指定断面系列（seriesId）")
	}
	if in.FormulaPolicy == "" {
		in.FormulaPolicy = calc.PolicyAuto
	}
	if !containsStr(formulaPolicyAllowed, in.FormulaPolicy) {
		return badParamf("公式策略 %q 非法（auto / trapezoid / frustum / wedge / cone / subdivided）",
			in.FormulaPolicy)
	}
	// 50026：人工覆盖公式必须写理由。
	//
	// 为什么这条不能省：把锥形改成楔形会让总量瞬间大 33%，
	// 而报告上只会显示"楔形 9 段"。没有理由，审计时无法判断这是
	// "有沿脉工程证实的面状尖灭"还是"手滑点错了一个下拉框"。
	if in.FormulaPolicy != calc.PolicyAuto {
		reason := strings.TrimSpace(in.OverrideReason)
		if len([]rune(reason)) < 10 {
			return errs.New(errs.CodeFormulaNoReason, fmt.Sprintf(
				"人工指定公式 %s 必须填写理由（不少于 10 字，当前 %d 字）：公式选择会直接改变储量，报告无法解释没有理由的覆盖",
				in.FormulaPolicy, len([]rune(reason))))
		}
	}
	switch in.GradePolicy {
	case GradePolicySectionAvg, GradePolicyBlockAvg, GradePolicyHoleWeight:
	case "":
		in.GradePolicy = GradePolicyBlockAvg
	default:
		return badParamf("品位口径 %q 非法（section_avg / block_avg / hole_weighted）", in.GradePolicy)
	}
	if in.DatasetVersionID <= 0 {
		return badParamf("必须锁定数据集版本（datasetVersionId）")
	}
	if in.CutoffSchemeID <= 0 {
		return badParamf("必须锁定工业指标方案（cutoffSchemeId）")
	}
	if in.DensityMode == "manual" && in.DensityValue <= 0 {
		return errs.New(errs.CodeGeomBad, "体重口径选了「手工指定」，但没给体重值（densityValue）")
	}
	// 分段数据的基本形状校验（深度校验在 calc.CalcSection 里）
	for i, s := range in.SubSegments {
		if len(s.Items) == 0 {
			return badParamf("第 %d 组分段数据（%s→%s）没有任何分段", i+1, s.FromSectionNo, s.ToSectionNo)
		}
		for j, it := range s.Items {
			if it.Distance <= 0 {
				return badParamf("第 %d 组第 %d 个分段的距离必须大于 0（当前 %v）", i+1, j+1, it.Distance)
			}
			if it.Area1 < 0 || it.Area2 < 0 {
				return badParamf("第 %d 组第 %d 个分段的面积不能为负（%v / %v）", i+1, j+1, it.Area1, it.Area2)
			}
		}
	}
	return nil
}

// ===== 校验：两法对比（API-117/118）=====

// ValidateCompareCreate 校验两法对比参数。
func ValidateCompareCreate(in *CompareCreateInput) error {
	if in.ProjectID <= 0 {
		return badParamf("必须指定项目（projectId）")
	}
	if in.BlockChainID <= 0 {
		return badParamf("必须指定块段法计算链（blockChainId）")
	}
	if in.SectionCalcID <= 0 {
		return badParamf("必须指定断面法计算结果（sectionCalcId）")
	}
	return nil
}

// ValidateCompareNote 校验差异说明。
func ValidateCompareNote(in *CompareNoteInput) error {
	if in.Version <= 0 {
		return badParamf("必须带上对比结果当前版本号（version）")
	}
	return nil
}

// ===== 小工具 =====

// containsStr 字符串是否在集合内。
func containsStr(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// badParamf 带格式化的参数错误（10001）。
//
// 不复用 validate.go 的 errBadParam：那个只收单个成品字符串，
// 而本文件的文案几乎都带变量（间距、桩号、顶点数），每次调用前都写
// fmt.Sprintf 会让判定逻辑淹没在排版里。
func badParamf(format string, args ...any) *errs.Error {
	return errs.New(errs.CodeBadParam, fmt.Sprintf(format, args...))
}
