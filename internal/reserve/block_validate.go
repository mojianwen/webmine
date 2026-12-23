// block_validate.go 块段（M3 主线2）的输入校验与 WKT 组装。
//
// 与 validate.go 同一分工：这里只做"给定输入该报哪个码"的判定，纯函数、可单测；
// 需要连库才知道的事（块段号是否撞、几何是否自交、块段是否重叠）留在 repo/service。
//
// 一条口径说明：多边形合法性不在这里做。
// 在 Go 里写自交判定永远会漏掉某类退化情形（重合边、尖刺、孔洞穿越），
// 交给 PostGIS 的 ST_IsValid（GEOS 完整规则集）。这里只做"形状像不像一个多边形"的初筛。
package reserve

import (
	"fmt"
	"math"
	"strings"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// ===== 划分（API-105）=====

// BlockShapeInput 单个手工块段的形状与属性。
type BlockShapeInput struct {
	BlockNo string `json:"blockNo"`
	// Coordinates 顶点数组，每项 [东坐标, 北坐标]（平面坐标，与 prj_crs 一致）。
	// 首尾可不重复，服务端自动闭合。
	Coordinates [][2]float64 `json:"coordinates"`

	BlockName       string  `json:"blockName"`
	SegmentID       int64   `json:"segmentId"`
	ReserveCategory string  `json:"reserveCategory"`
	LevelID         int64   `json:"levelId"`
	ExploreLine     string  `json:"exploreLine"`
	HoleCount       int     `json:"holeCount"`
	IsExtrapolated  bool    `json:"isExtrapolated"`
	Remark          string  `json:"remark"`
	OreDip          float64 `json:"oreDip"`
}

// BlockDivideInput 划分请求（API-105）。
type BlockDivideInput struct {
	ProjectID  int64  `json:"projectId"`
	SourceMode string `json:"sourceMode"`
	// ReserveCategory 批次默认类别；单个块段可覆盖。
	ReserveCategory string `json:"reserveCategory"`
	// OreDip 批次默认倾角；用于同时填 area_vertical / area_true（可留空，计算阶段再换算）。
	OreDip float64           `json:"oreDip"`
	Blocks []BlockShapeInput `json:"blocks"`

	// TargetArea 可选：矿段投影面积（m²）。给了就做 EX-30 的 0.1% 覆盖校验。
	TargetArea float64 `json:"targetArea"`
}

// ValidateBlockDivide 校验划分请求。
func ValidateBlockDivide(in BlockDivideInput) *errs.Error {
	if in.ProjectID <= 0 {
		return errBadParam("必须指定项目")
	}
	switch in.SourceMode {
	case BlockSourceManual:
	case BlockSourceTIN:
		return errs.New(errs.CodeGeomBad,
			"三角网块段（F-C08）依赖曲面/图形模块，当前版本尚未开放；请先用手工划块（sourceMode=manual）")
	case BlockSourceAutoLine:
		return errs.New(errs.CodeGeomBad,
			"按勘探线自动划分依赖勘探线数据与剖分算法，当前版本尚未开放；请用手工划块或按矿段逐块录入")
	case "":
		return errBadParam("必须指定划分方式（当前仅支持 manual）")
	default:
		return errBadParam(fmt.Sprintf("划分方式 %q 非法（当前仅支持 manual）", in.SourceMode))
	}
	if len(in.Blocks) == 0 {
		return errBadParam("至少提交 1 个块段")
	}
	if len(in.Blocks) > 2000 {
		return errBadParam(fmt.Sprintf("单次最多提交 2000 个块段（当前 %d 个），请分批", len(in.Blocks)))
	}
	if in.TargetArea < 0 {
		return errBadParam("目标面积不能为负")
	}
	if in.OreDip < 0 || in.OreDip >= 90 {
		return errs.New(errs.CodeGeomBad, fmt.Sprintf("矿体倾角必须介于 0 与 90 度之间（当前 %v）", in.OreDip))
	}

	seen := make(map[string]int, len(in.Blocks))
	for i := range in.Blocks {
		b := &in.Blocks[i]
		if e := validateBlockShape(b, i+1, in.ReserveCategory); e != nil {
			return e
		}
		no := strings.TrimSpace(b.BlockNo)
		if j, dup := seen[no]; dup {
			return errs.New(errs.CodeCodeDup,
				fmt.Sprintf("块段号 %s 在本批次里重复（第 %d 个与第 %d 个）", no, j, i+1))
		}
		seen[no] = i + 1
	}
	return nil
}

// validateBlockShape 校验单个块段的形状与属性。
func validateBlockShape(b *BlockShapeInput, idx int, batchCategory string) *errs.Error {
	no := strings.TrimSpace(b.BlockNo)
	if no == "" {
		return errBadParam(fmt.Sprintf("第 %d 个块段缺少块段号", idx))
	}
	if len([]rune(no)) > 64 {
		return errBadParam(fmt.Sprintf("块段号 %s 超过 64 个字符", no))
	}

	if len(b.Coordinates) < 3 {
		return errs.New(errs.CodeSegOpen,
			fmt.Sprintf("块段 %s 的边界只有 %d 个点，至少需要 3 个不同顶点", no, len(b.Coordinates)))
	}
	// 去掉首尾重复点后再判"不同顶点数"：前端常把闭合点也传上来。
	pts := b.Coordinates
	if len(pts) > 1 && samePoint(pts[0], pts[len(pts)-1]) {
		pts = pts[:len(pts)-1]
	}
	if len(pts) < 3 {
		return errs.New(errs.CodeSegOpen,
			fmt.Sprintf("块段 %s 的边界去重后只剩 %d 个顶点，构成不了面", no, len(pts)))
	}
	for i, p := range b.Coordinates {
		if !isFinite64(p[0]) || !isFinite64(p[1]) {
			return errs.New(errs.CodeGeomBad,
				fmt.Sprintf("块段 %s 的第 %d 个顶点坐标不是有限数值（%v, %v）", no, i+1, p[0], p[1]))
		}
	}

	cat := strings.TrimSpace(b.ReserveCategory)
	if cat == "" {
		cat = strings.TrimSpace(batchCategory)
	}
	if cat == "" {
		return errs.New(errs.CodeCategoryEmpty,
			fmt.Sprintf("块段 %s 未指定储量类别（measured / indicated / inferred）", no))
	}
	if !validCategory(cat) {
		return errs.New(errs.CodeCategoryEmpty,
			fmt.Sprintf("块段 %s 的储量类别 %q 非法（measured / indicated / inferred）", no, cat))
	}
	if b.HoleCount < 0 {
		return errBadParam(fmt.Sprintf("块段 %s 的参与工程数不能为负", no))
	}
	if b.OreDip != 0 && (b.OreDip < 0 || b.OreDip >= 90) {
		return errs.New(errs.CodeGeomBad,
			fmt.Sprintf("块段 %s 的矿体倾角必须介于 0 与 90 度之间（当前 %v）", no, b.OreDip))
	}
	return nil
}

// WKTFromCoords 把顶点数组组装成 POLYGON WKT（自动闭合、去掉重复闭合点）。
//
// 只做形状组装，不做合法性判定（见文件头）。
func WKTFromCoords(pts [][2]float64) (string, error) {
	if len(pts) < 3 {
		return "", fmt.Errorf("至少需要 3 个顶点")
	}
	// 去掉尾部重复的闭合点，后面统一补一次
	body := pts
	if len(body) > 1 && samePoint(body[0], body[len(body)-1]) {
		body = body[:len(body)-1]
	}
	if len(body) < 3 {
		return "", fmt.Errorf("去重后不足 3 个顶点")
	}
	var sb strings.Builder
	sb.WriteString("POLYGON((")
	for i, p := range body {
		if i > 0 {
			sb.WriteString(", ")
		}
		// %.6f 与设计 5.5「坐标 6 位小数」一致：1e-6 m ≈ 1 µm，足够表达测量精度，
		// 又不至于把 float64 的尾数噪声写进库。
		fmt.Fprintf(&sb, "%.6f %.6f", p[0], p[1])
	}
	// 闭合：首点再写一次
	fmt.Fprintf(&sb, ", %.6f %.6f))", body[0][0], body[0][1])
	return sb.String(), nil
}

// samePoint 判两点是否重合（1e-9 ≈ 1 nm，远小于测量精度，够用来判"显式闭合点"）。
func samePoint(a, b [2]float64) bool {
	return math.Abs(a[0]-b[0]) < 1e-9 && math.Abs(a[1]-b[1]) < 1e-9
}

// ===== 计算（API-106）=====

// BlockCalcInput 块段计算请求（API-106）。
type BlockCalcInput struct {
	ProjectID        int64    `json:"projectId"`
	BlockIDs         []int64  `json:"blockIds"`
	DatasetVersionID int64    `json:"datasetVersionId"`
	CutoffSchemeID   int64    `json:"cutoffSchemeId"`
	ThicknessType    string   `json:"thicknessType"`
	ProjectionType   string   `json:"projectionType"`
	UnitFactorID     int64    `json:"unitFactorId"`
	UnitSchemeID     int64    `json:"unitSchemeId"`
	DensityMode      string   `json:"densityMode"`
	DensityValue     float64  `json:"densityValue"`
	OreDip           float64  `json:"oreDip"`
	OreDipDirection  *float64 `json:"oreDipDirection,omitempty"`
	ManifestHash     string   `json:"manifestHash"`
	ElementCode      string   `json:"elementCode"`
	MoistureEnabled  bool     `json:"moistureEnabled"`

	// ThicknessSource 厚度来源（默认 measured_avg）。
	ThicknessSource string `json:"thicknessSource"`
	// ManualThickness 手工厚度（thicknessSource=manual 时必填）。
	ManualThickness float64 `json:"manualThickness"`

	// ReuseChainID 非 0 时复用已有粒度口径重算（同一条链覆盖写，便于"改了块段再算一遍"）。
	ReuseChainID int64 `json:"reuseChainId"`
}

// ValidateBlockCalc 校验计算请求，返回配套后的口径。
//
// 顺序刻意是「先口径后数据」：口径错（配错面积与厚度）时体积会错 30%~200%
// 且从结果上看不出来，必须在读库之前就拦住。
//
// 收指针是有意的：ThicknessSource / 厚度默认值要回写给调用方（传值会让默认值悄悄丢失）。
func ValidateBlockCalc(in *BlockCalcInput) (calc.Pairing, *errs.Error) {
	if in.ProjectID <= 0 {
		return calc.Pairing{}, errBadParam("必须指定项目")
	}
	if len(in.BlockIDs) == 0 {
		return calc.Pairing{}, errBadParam("必须指定参与计算的块段")
	}
	if in.DatasetVersionID <= 0 {
		return calc.Pairing{}, errBadParam("必须指定数据集版本（先调 manifest 接口拿版本）")
	}
	if in.CutoffSchemeID <= 0 {
		return calc.Pairing{}, errBadParam("必须指定圈矿方案")
	}
	if in.ThicknessType == "" || in.ProjectionType == "" {
		return calc.Pairing{}, errBadParam("必须指定厚度口径（thicknessType）与投影方式（projectionType）")
	}

	pair, err := calc.PairingOf(in.ProjectionType, in.ThicknessType)
	if err != nil {
		// ALG-10 步骤 3 / EX-31：这是"配错就静默错 30%~200%"的那一类，必须硬拦。
		return calc.Pairing{}, errs.New(errs.CodeAreaThickBad, err.Error())
	}

	if direction := in.OreDipDirection; direction != nil && !(*direction >= 0 && *direction < 360) {
		return calc.Pairing{}, errs.New(errs.CodeGeomBad, "矿体倾向必须在 [0°, 360°) 内（正北为 0°，顺时针）")
	}
	if in.OreDip <= 0 || in.OreDip >= 90 {
		return calc.Pairing{}, errs.New(errs.CodeGeomBad,
			fmt.Sprintf("矿体倾角必须严格介于 0° 与 90° 之间（当前 %v°）：0° 时水平厚度无穷大，90° 时垂直厚度无穷大", in.OreDip))
	}

	switch in.ThicknessSource {
	case "":
		in.ThicknessSource = ThicknessSourceMeasuredAvg
	case ThicknessSourceMeasuredAvg, ThicknessSourceDipConvert,
		ThicknessSourceManual, ThicknessSourceExtrapolated:
	default:
		return calc.Pairing{}, errBadParam(fmt.Sprintf(
			"厚度来源 %q 非法（measured_avg / dip_convert / manual / extrapolated）", in.ThicknessSource))
	}
	if in.ThicknessSource == ThicknessSourceManual && in.ManualThickness <= 0 {
		return calc.Pairing{}, errs.New(errs.CodeGeomBad,
			"厚度来源选了「手工填」，就必须给 manualThickness 且大于 0")
	}
	if in.ManualThickness < 0 {
		return calc.Pairing{}, errs.New(errs.CodeGeomBad, "手工厚度不能为负")
	}

	switch in.DensityMode {
	case "", "sample", "lith_avg", "mine_avg", "manual":
	default:
		return calc.Pairing{}, errBadParam(fmt.Sprintf(
			"体重取值方式 %q 非法（sample / lith_avg / mine_avg / manual）", in.DensityMode))
	}
	if in.DensityMode == "manual" && (in.DensityValue <= 1 || in.DensityValue >= 5) {
		// DB 有 ck_density_value(1,5)，但那是 geo_sample_density 的约束；
		// res_block_calc.density 只有 >0 的软约束，所以这里必须自己拦。
		return calc.Pairing{}, errs.New(errs.CodeGeomBad,
			fmt.Sprintf("手工体重必须在 1.0~5.0 t/m³ 之间（当前 %v，填 2700 多半是 kg/m³）", in.DensityValue))
	}
	return pair, nil
}

// validCategory 储量类别白名单（与 ck_block_category 一致）。
func validCategory(c string) bool {
	switch c {
	case CategoryMeasured, CategoryIndicated, CategoryInferred:
		return true
	}
	return false
}

// BlockNoTaken 把项目内已占用的块段号收成集合。
//
// 只收未软删的行：uq_res_block_no 是 (project_id, block_no) WHERE deleted_at IS NULL，
// 软删的块段不占号——合并吃掉旧块段后，同一个号可以被新块段继续用。
func BlockNoTaken(rows []BlockView) map[string]bool {
	out := make(map[string]bool, len(rows))
	for _, r := range rows {
		out[r.BlockNo] = true
	}
	return out
}

// UniqueBlockNo 在已占用集合里避让块段号：撞号就加 -2 / -3 后缀。
func UniqueBlockNo(base string, taken map[string]bool) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = blockNoPrefix
	}
	if !taken[base] {
		taken[base] = true
		return base
	}
	for i := 2; i < 10000; i++ {
		cand := fmt.Sprintf("%s-%d", base, i)
		if !taken[cand] {
			taken[cand] = true
			return cand
		}
	}
	return fmt.Sprintf("%s-%d", base, len(taken)+1)
}

// isFinite64 判断有限数值（与 pkg/calc 的同名判定保持同一口径，但那边不导出）。
func isFinite64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// ParseCoordText 解析"每行一个点、逗号或空格分隔"的坐标文本（PG-43 粘贴框用）。
//
// 现场最常见的输入方式是从 Excel / CAD 里复制一列坐标粘进来，而不是一个个点。
// 支持：`东,北`、`东 北`、`东 北 高程`（高程忽略）。
func ParseCoordText(text string) ([][2]float64, error) {
	var out [][2]float64
	lines := strings.Split(text, "\n")
	for i, ln := range lines {
		ln = strings.TrimSpace(strings.ReplaceAll(ln, "\t", " "))
		if ln == "" {
			continue
		}
		fields := strings.FieldsFunc(ln, func(r rune) bool {
			return r == ',' || r == '，' || r == ' ' || r == ';'
		})
		if len(fields) < 2 {
			return nil, fmt.Errorf("第 %d 行只有 %d 列，至少需要「东坐标,北坐标」", i+1, len(fields))
		}
		var e, n float64
		if _, err := fmt.Sscanf(fields[0], "%f", &e); err != nil {
			return nil, fmt.Errorf("第 %d 行的东坐标 %q 不是数字", i+1, fields[0])
		}
		if _, err := fmt.Sscanf(fields[1], "%f", &n); err != nil {
			return nil, fmt.Errorf("第 %d 行的北坐标 %q 不是数字", i+1, fields[1])
		}
		out = append(out, [2]float64{e, n})
	}
	if len(out) < 3 {
		return nil, fmt.Errorf("坐标点不足 3 个（当前 %d 个），构不成一个块段边界", len(out))
	}
	return out, nil
}
