// validate.go 收集 M1 的全部业务规则，且刻意写成**纯函数**。
//
// 为什么单独拆一个文件：M1 六条验收判据里有四条（30001/30002/30003/30004）
// 本质是"给定输入该报哪个码"。把它们埋在 service 里就必须连库才能测，
// 而本机没有 Docker（testcontainers 跑不起来），这些判据就会退化成"看代码觉得对"。
// 抽成纯函数后，每条判据都能用表驱动单测钉死，集成测试只负责验证"落库确实发生了"。
package project

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/kernel/units"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// ===== 枚举（与 migrations 的 ck_* 约束逐条对齐）=====

var (
	projectTypes  = map[string]bool{"reserve": true, "model": true, "drawing": true, "survey": true}
	projectStatus = map[string]bool{"active": true, "historical": true, "archived": true}
	vdatumTypes   = map[string]bool{"1956_yellow_sea": true, "1985_national": true, "local": true, "other": true}
	gradeUnits    = map[string]bool{"g/t": true, "%": true, "g/m3": true, "kg/t": true, "ppm": true}
	oreUnits      = map[string]bool{"t": true, "m3": true}
	metalUnits    = map[string]bool{"t": true, "kg": true, "g": true, "oz": true}
	densityUnits  = map[string]bool{"t/m3": true, "g/cm3": true}
	ruleTypes     = map[string]bool{
		"project_no": true, "block_no": true, "section_no": true,
		"segment_no": true, "drawing_no": true, "tunnel_no": true,
	}
	resetScopes  = map[string]bool{"mine": true, "year": true, "level": true}
	levelTypes   = map[string]bool{"level": true, "sublevel": true, "bench": true}
	mapDirection = map[string]bool{"in": true, "out": true, "both": true}
)

// layerCodePattern DXF 图层名只允许 ASCII 字母数字与 _ - $：
// 中文图层名在 CAD 传递时会因 GBK/UTF-8 编码不一致变成乱码（设计 5.3 表 20 明令禁止）。
var layerCodePattern = regexp.MustCompile(`^[A-Za-z0-9_$\-]{1,64}$`)

// ===== 错误构造：统一文案，避免各 handler 各说各话 =====

func errBadParam(format string, a ...any) *errs.Error {
	return errs.New(errs.CodeBadParam, fmt.Sprintf(format, a...))
}

func errNoCRS(missing []string, mineID int64) *errs.Error {
	e := errs.New(errs.CodeNoCRS, "该矿山尚未绑定坐标系/高程基准/单位方案，请先在【坐标系配置】中完成绑定后再建项目")
	e.Details = map[string]any{"mineId": mineID, "missing": missing}
	return e
}

func errCRSInUse(resource string, refProjects int64) *errs.Error {
	e := errs.New(errs.CodeCRSInUse, fmt.Sprintf(
		"该%s已被 %d 个项目引用，不能修改，请新建版本", resource, refProjects))
	e.Details = map[string]any{"resource": resource, "refProjects": refProjects}
	return e
}

func errKnownPointBad(detail any, msg string) *errs.Error {
	e := errs.New(errs.CodeKnownPtBad, msg)
	e.Details = detail
	return e
}

func errNoUnit(grade, ore, metal string) *errs.Error {
	e := errs.New(errs.CodeNoUnit, fmt.Sprintf(
		"品位单位 %s 与矿石量单位 %s、金属量单位 %s 的组合缺少换算系数，请联系管理员补充", grade, ore, metal))
	e.Details = map[string]any{"gradeUnit": grade, "oreUnit": ore, "metalUnit": metal}
	return e
}

func errCodeRule(detail any, msg string) *errs.Error {
	e := errs.New(errs.CodeCodeRuleBad, msg)
	e.Details = detail
	return e
}

// ===== 矿山三件套（判据①，30001）=====

// MineBindings 建项目时要用到的矿山绑定信息。
type MineBindings struct {
	MineID       int64
	OriginX      float64
	OriginY      float64
	OriginZ      float64
	CurrentCrsID *int64
	VdatumID     *int64
	UnitSchemeID *int64
}

// MissingBindings 返回缺失的绑定项（中文，直接给前端提示用）。
func (b MineBindings) MissingBindings() []string {
	var missing []string
	if b.CurrentCrsID == nil || *b.CurrentCrsID == 0 {
		missing = append(missing, "坐标系")
	}
	if b.VdatumID == nil || *b.VdatumID == 0 {
		missing = append(missing, "高程基准")
	}
	if b.UnitSchemeID == nil || *b.UnitSchemeID == 0 {
		missing = append(missing, "单位方案")
	}
	return missing
}

// CheckMineBindings 判据①：矿山三件套缺任一 → 30001（409）。
//
// 建项目时必须先拦住，否则项目会带一个空坐标系落库，
// 后面所有坐标数据都没有转换依据，而这类错误在库里是查不出来的。
func CheckMineBindings(b MineBindings) error {
	if missing := b.MissingBindings(); len(missing) > 0 {
		return errNoCRS(missing, b.MineID)
	}
	return nil
}

// ===== 坐标系原地修改（判据②，30002）=====

// CheckCRSEditable 判据②：被项目引用的坐标系禁止原地改 → 30002（409）。
//
// refProjects 是引用该版本的项目数。只要 > 0 就必须走「新建版本」：
// 原地改会让历史项目在无人察觉的情况下换了坐标系，储量成果无法复现。
func CheckCRSEditable(resource string, refProjects int64, inPlace bool) error {
	if !inPlace {
		return nil
	}
	if refProjects > 0 {
		return errCRSInUse(resource, refProjects)
	}
	return nil
}

// ===== 单位三件套（30606 语义错配 + 30004 缺系数）=====

// CheckUnitCombo 校验三单位组合的合法性。
//
// 两道关：
//  1. 语义关（30606）：oz 是金衡盎司，只对贵金属有意义；% 是百分数，不可能直接换成克。
//     这类组合在物理上就不成立，不是"缺系数"能补救的，必须报错让用户改组合。
//  2. 枚举关（10001）：与 DB 的 ck_unit_* 约束一致，避免写库时才炸。
//
// 缺系数（30004）不在这里判——需要查库，见 Service.checkFactorRow。
func CheckUnitCombo(grade, ore, metal, density string) error {
	if !gradeUnits[grade] {
		return errBadParam("品位单位 %q 不支持（可选 g/t、%%、g/m3、kg/t、ppm）", grade)
	}
	if !oreUnits[ore] {
		return errBadParam("矿石量单位 %q 不支持（可选 t、m3）", ore)
	}
	if !metalUnits[metal] {
		return errBadParam("金属量单位 %q 不支持（可选 t、kg、g、oz）", metal)
	}
	if !densityUnits[density] {
		return errBadParam("体重单位 %q 不支持（可选 t/m3、g/cm3）", density)
	}

	// oz 只与"每吨/每立方米含克数"的品位配套（oz/t 是贵金属惯例）。
	if metal == "oz" && grade != "g/t" && grade != "g/m3" {
		e := errs.New(errs.CodeUnitElemBad, fmt.Sprintf(
			"金属量单位 oz 只能与品位单位 g/t 或 g/m3 组合，当前为 %s，是否想用 g/t？", grade))
		e.Details = map[string]any{"gradeUnit": grade, "metalUnit": metal, "suggest": "g/t"}
		return e
	}
	// % 换成克/盎司没有物理意义（1% 的 1 t = 10 kg，与"克"差三个量级）。
	if grade == "%" && (metal == "g" || metal == "oz") {
		e := errs.New(errs.CodeUnitElemBad, fmt.Sprintf(
			"品位单位 %% 与金属量单位 %s 不匹配，请改用 t 或 kg", metal))
		e.Details = map[string]any{"gradeUnit": grade, "metalUnit": metal, "suggest": "t"}
		return e
	}
	return nil
}

// ===== 高程基准 =====

// CheckVdatum 校验高程基准入参。
func CheckVdatum(code, name, vtype string, offsetM float64) error {
	if strings.TrimSpace(code) == "" || len(code) > 32 {
		return errBadParam("基准编码必填且长度 ≤ 32")
	}
	if strings.TrimSpace(name) == "" || len(name) > 64 {
		return errBadParam("基准名称必填且长度 ≤ 64")
	}
	if !vdatumTypes[vtype] {
		return errBadParam("基准类型 %q 不支持（可选 1956_yellow_sea、1985_national、local、other）", vtype)
	}
	// 与 1985 国家高程的差值：超过 ±500 m 基本是把"高程值"填进了"差值"。
	if math.Abs(offsetM) > 500 {
		return errBadParam("与 1985 国家高程的差值 %.3f m 超出合理范围（±500 m），请确认填的是差值而不是高程值", offsetM)
	}
	return nil
}

// ===== 项目 =====

// ProjectCreateInput 新建项目入参（对应 API-037 请求体）。
type ProjectCreateInput struct {
	Code         string  `json:"code"`
	Name         string  `json:"name"`
	ProjectType  string  `json:"projectType"`
	CalcYear     int     `json:"calcYear"`
	OwnerID      *int64  `json:"ownerId"`
	CrsID        *int64  `json:"crsId"`
	VdatumID     *int64  `json:"vdatumId"`
	UnitSchemeID *int64  `json:"unitSchemeId"`
	StartDate    *Date   `json:"startDate"`
	Remark       *string `json:"remark"`
}

// Validate 字段级校验（10001），不含任何库查询。
func (in ProjectCreateInput) Validate() error {
	if strings.TrimSpace(in.Name) == "" || len(in.Name) > 128 {
		return errBadParam("项目名称必填且长度 ≤ 128")
	}
	if !projectTypes[in.ProjectType] {
		return errBadParam("项目类型 %q 不支持（可选 reserve、model、drawing、survey）", in.ProjectType)
	}
	if in.CalcYear < 2000 || in.CalcYear > 2100 {
		return errBadParam("计算年度应在 2000~2100 之间，当前 %d", in.CalcYear)
	}
	if in.Code != "" && len(in.Code) > 32 {
		return errBadParam("项目编号长度 ≤ 32")
	}
	if in.Remark != nil && len(*in.Remark) > 500 {
		return errBadParam("备注长度 ≤ 500")
	}
	return nil
}

// ProjectUpdateInput 改项目入参（对应 API-039）。
type ProjectUpdateInput struct {
	Name     *string `json:"name"`
	OwnerID  *int64  `json:"ownerId"`
	CalcYear *int    `json:"calcYear"`
	Remark   *string `json:"remark"`
	Version  int     `json:"version"`
}

// Validate 字段级校验（10001）。
func (in ProjectUpdateInput) Validate() error {
	if in.Version <= 0 {
		return errBadParam("缺少乐观锁版本号 version")
	}
	if in.Name != nil && (strings.TrimSpace(*in.Name) == "" || len(*in.Name) > 128) {
		return errBadParam("项目名称不能为空且长度 ≤ 128")
	}
	if in.CalcYear != nil && (*in.CalcYear < 2000 || *in.CalcYear > 2100) {
		return errBadParam("计算年度应在 2000~2100 之间")
	}
	if in.Remark != nil && len(*in.Remark) > 500 {
		return errBadParam("备注长度 ≤ 500")
	}
	if in.Name == nil && in.OwnerID == nil && in.CalcYear == nil && in.Remark == nil {
		return errBadParam("没有需要修改的字段")
	}
	return nil
}

// ResolveProjectBindings 把请求里的三件套解析成最终值（请求优先、缺省继承矿山）。
//
// 判据① 在这里落地：只要矿山三件套缺任一，无论请求是否自带，一律 30001。
// 理由：请求带了自己的坐标系不等于矿山配好了基准——没有矿山级基准，
// 后续导入与出图仍然不知道该按哪套高程算。
func ResolveProjectBindings(in ProjectCreateInput, mine MineBindings) (crsID, vdatumID int64, unitID *int64, err error) {
	if err = CheckMineBindings(mine); err != nil {
		return 0, 0, nil, err
	}
	// 请求指定则用请求的；这里先做"非零"校验，归属校验由 service 查库完成。
	if in.CrsID != nil && *in.CrsID > 0 {
		crsID = *in.CrsID
	} else {
		crsID = *mine.CurrentCrsID
	}
	if in.VdatumID != nil && *in.VdatumID > 0 {
		vdatumID = *in.VdatumID
	} else {
		vdatumID = *mine.VdatumID
	}
	if in.UnitSchemeID != nil && *in.UnitSchemeID > 0 {
		id := *in.UnitSchemeID
		unitID = &id
	} else {
		id := *mine.UnitSchemeID
		unitID = &id
	}
	return crsID, vdatumID, unitID, nil
}

// ===== 坐标系 =====

// CRSInput 新建坐标系入参（API-042）。
type CRSInput struct {
	Code            string   `json:"code"`
	Name            string   `json:"name"`
	EPSG            int      `json:"epsg"`
	ProjString      string   `json:"projString"`
	Ellipsoid       *string  `json:"ellipsoid"`
	CentralMeridian *float64 `json:"centralMeridian"`
	ZoneNo          *int     `json:"zoneNo"`
	ZoneWidth       *int     `json:"zoneWidth"`
	YContainsZone   bool     `json:"yContainsZone"`
	FalseEasting    float64  `json:"falseEasting"`
	FalseNorthing   float64  `json:"falseNorthing"`
	ScaleFactor     float64  `json:"scaleFactor"`
	IsPartitionCRS  bool     `json:"isPartitionCrs"`
	IsCurrent       bool     `json:"isCurrent"`
	// Towgs84 七参数原文（如 "0,0,0,0,0,0,0"）。一期只接受平面四参数。
	Towgs84 string `json:"towgs84"`
	// InPlace 为 true 表示"原地修改"，被引用时服务层报 30002。
	InPlace bool `json:"inPlace"`
}

// Validate 校验坐标系入参。
//
// 30600 的触发点就在这里：towgs84 含 dz/rx/ry 非零，说明现场要的是三维七参数，
// 一期做不了，必须明确拒绝而不是悄悄忽略（忽略会让高程整体平移一个未知量）。
func (in CRSInput) Validate() error {
	if strings.TrimSpace(in.Code) == "" || len(in.Code) > 32 {
		return errBadParam("坐标系编码必填且长度 ≤ 32")
	}
	if strings.TrimSpace(in.Name) == "" || len(in.Name) > 64 {
		return errBadParam("坐标系名称必填且长度 ≤ 64")
	}
	if strings.TrimSpace(in.ProjString) == "" {
		return errBadParam("proj 参数字符串必填（它是坐标转换的唯一依据）")
	}
	if in.ZoneWidth != nil && *in.ZoneWidth != 3 && *in.ZoneWidth != 6 {
		return errBadParam("带宽只能是 3 或 6 度，当前 %d", *in.ZoneWidth)
	}
	if in.ZoneNo != nil && (*in.ZoneNo < 1 || *in.ZoneNo > 60) {
		return errBadParam("带号应在 1~60 之间，当前 %d", *in.ZoneNo)
	}
	if in.FalseEasting == 0 && in.EPSG == 0 {
		// 假东为 0 会让 Y 值落在中央子午线西侧并出现负号，现场几乎必然是填漏了。
		return errBadParam("假东（falseEasting）不能为 0，高斯投影通常为 500000")
	}
	if in.ScaleFactor != 0 && (in.ScaleFactor < 0.9 || in.ScaleFactor > 1.1) {
		return errBadParam("尺度因子 %.6f 超出合理范围（0.9~1.1）", in.ScaleFactor)
	}
	if _, err := calc.ParseTowgs84(in.Towgs84); err != nil {
		if errors.Is(err, calc.ErrThirdDimUnsupported) {
			e := errs.New(errs.CodeOnlyFourPar, calc.ErrThirdDimUnsupported.Reason)
			e.Details = map[string]any{"towgs84": in.Towgs84}
			return e
		}
		return errBadParam("towgs84 解析失败：%v", err)
	}
	return nil
}

// KnownPointInput 已知点入参（API-044）。
type KnownPointInput struct {
	Name   string      `json:"name"`
	Source CRSPointReq `json:"source"`
	Target CRSPointReq `json:"target"`
}

// CRSPointReq 平面点入参。
type CRSPointReq struct {
	E float64 `json:"e"`
	N float64 `json:"n"`
}

// Tolerance 限差（米）。
type Tolerance struct {
	Plan   float64 `json:"plan"`
	Height float64 `json:"height"`
}

// ValidateKnownPointsInput 已知点校验入参（API-044 请求体）。
type ValidateKnownPointsInput struct {
	CrsID       int64             `json:"crsId"`
	KnownPoints []KnownPointInput `json:"knownPoints"`
	Tolerance   *Tolerance        `json:"tolerance"`
	// Trim 需要剔除的点名。剔除数超过 ⌊n/5⌋ → 30602。
	Trim []string `json:"trim"`
	// Activate 为 true 时表示"校验通过就启用为矿山当前坐标系"，
	// 不通过则直接 30003（判据③）。
	Activate bool `json:"activate"`
}

// PointResidual 单点残差（对外）。
type PointResidual struct {
	Name   string  `json:"name"`
	DE     string  `json:"dE"`
	DN     string  `json:"dN"`
	DH     *string `json:"dH"`
	D      string  `json:"d"`
	Passed bool    `json:"passed"`
	Reason string  `json:"reason,omitempty"`
}

// KnownPointResult 已知点校验结论（对外，API-044 响应 data 段）。
type KnownPointResult struct {
	Passed            bool            `json:"passed"`
	Count             int             `json:"count"`
	MaxPlanResidual   string          `json:"maxPlanResidual"`
	MaxHeightResidual *string         `json:"maxHeightResidual"`
	RMS               string          `json:"rms"`
	WorstPoint        string          `json:"worstPoint"`
	Points            []PointResidual `json:"points"`
	Trimmed           []string        `json:"trimmed"`
	Reasons           []string        `json:"reasons"`
}

// EvaluateKnownPoints 判据③ 的核心：把已知点喂给 ALG-02 并翻译成业务结论。
//
// 顺序刻意如此：
//  1. 点数 < 5 → 30003（请求不合法，判据③ 的硬门槛）
//  2. 点名重复 → 30603（409）
//  3. 剔除数超 ⌊n/5⌋ → 30602（"删到通过"必须拦住）
//  4. 源坐标疑似局部坐标 → 30604（漏加显示原点）
//  5. 四参数算残差 → 位移 > 5 km 报 30601（带号没剥离）
//  6. 残差超限 → **不报错**，返回 passed=false（残差表本身是数据，前端要逐点标红）
//
// 剔除点不参与残差统计，但仍回传给前端（否则用户看不出"我删了什么"）。
func EvaluateKnownPoints(params calc.FourParams, in ValidateKnownPointsInput, mineOriginX float64) (*KnownPointResult, error) {
	n := len(in.KnownPoints)
	lim := calc.DefaultKnownPointLimits()
	if in.Tolerance != nil && in.Tolerance.Plan > 0 {
		lim.TolPoint = in.Tolerance.Plan
	}

	// ① 点数不足
	if n < lim.MinPoints {
		return nil, errKnownPointBad(map[string]any{
			"count": n, "minPoints": lim.MinPoints,
		}, fmt.Sprintf("已知点不足：当前 %d 个，至少需要 %d 个才能发现粗差", n, lim.MinPoints))
	}

	// ② 重名（30603）
	seen := make(map[string]int, n)
	var dups []string
	for _, p := range in.KnownPoints {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			return nil, errBadParam("已知点点号不能为空")
		}
		if seen[name] > 0 {
			dups = append(dups, name)
		}
		seen[name]++
	}
	if len(dups) > 0 {
		e := errs.New(errs.CodeKnownPtDup, "已知点点号重复："+strings.Join(dups, "、"))
		e.Details = map[string]any{"duplicates": dups}
		return nil, e
	}

	// ③ 剔除超限（30602）
	trimSet := make(map[string]bool, len(in.Trim))
	for _, t := range in.Trim {
		trimSet[strings.TrimSpace(t)] = true
	}
	if allowed := calc.MaxRemovable(n); len(trimSet) > allowed {
		e := errs.New(errs.CodeTrimOver, fmt.Sprintf(
			"剔除 %d 个已知点超过上限（%d 个点最多剔除 %d 个），如确需剔除请联系总工程师强制启用",
			len(trimSet), n, allowed))
		e.Details = map[string]any{"trimmed": len(trimSet), "allowed": allowed, "count": n}
		return nil, e
	}

	// ④ 疑似局部坐标（30604）：|E| 小于 1e5 而矿山原点 E 大于 1e5，
	//    说明现场交上来的可能是"减掉了显示原点"的局部坐标。
	if mineOriginX > 1e5 {
		for _, p := range in.KnownPoints {
			if math.Abs(p.Source.E) < 1e5 {
				e := errs.New(errs.CodeLocalCoord, fmt.Sprintf(
					"点 %s 的 E=%.3f 疑似未加显示原点（该矿显示原点 E=%.3f），请加回原点后再提交",
					p.Name, p.Source.E, mineOriginX))
				e.Details = map[string]any{
					"point": p.Name, "e": p.Source.E, "originX": mineOriginX,
				}
				return nil, e
			}
		}
	}

	// ⑤ 组装参与计算的点（剔除的不参与）
	pts := make([]calc.KnownPoint, 0, n)
	for _, p := range in.KnownPoints {
		if trimSet[strings.TrimSpace(p.Name)] {
			continue
		}
		pts = append(pts, calc.KnownPoint{
			Name: strings.TrimSpace(p.Name),
			SE:   p.Source.E, SN: p.Source.N,
			DE: p.Target.E, DN: p.Target.N,
		})
	}
	if len(pts) < lim.MinPoints {
		// 剔除后剩余点数不足，仍然按"点数不足"处理——不能让剔除变成绕过门槛的手段。
		return nil, errKnownPointBad(map[string]any{
			"count": len(pts), "minPoints": lim.MinPoints, "trimmed": len(trimSet),
		}, fmt.Sprintf("剔除后仅剩 %d 个已知点，少于最低要求 %d 个", len(pts), lim.MinPoints))
	}

	// ⑥ 位移异常（30601）：带号没剥离的典型信号
	src := make([]calc.Point2D, len(pts))
	dst := make([]calc.Point2D, len(pts))
	for i, p := range pts {
		src[i] = calc.Point2D{E: p.SE, N: p.SN}
		dst[i] = calc.Point2D{E: p.DE, N: p.DN}
	}
	if shift := calc.MaxShift(src, dst); shift > calc.MaxShiftThreshold {
		e := errs.New(errs.CodeShiftAbnorm, fmt.Sprintf(
			"点位位移 %.0f m 超过 %.0f m 阈值，通常是 Y 值带号未剥离，请核对坐标", shift, calc.MaxShiftThreshold))
		e.Details = map[string]any{"maxShift": round3(shift), "threshold": calc.MaxShiftThreshold}
		return nil, e
	}

	// ⑦ 残差评审
	rep, err := calc.CheckKnownPoints(params, pts, lim)
	if err != nil {
		if errors.Is(err, calc.ErrTooFewPoints) {
			return nil, errKnownPointBad(map[string]any{"count": len(pts)}, err.Error())
		}
		return nil, errBadParam("%v", err)
	}

	out := &KnownPointResult{
		Passed:          rep.Passed,
		Count:           rep.Count,
		MaxPlanResidual: format3(rep.MaxResidual),
		RMS:             format3(rep.RMSE),
		WorstPoint:      rep.WorstPoint,
		Trimmed:         in.Trim,
		Reasons:         rep.Reasons,
	}
	for _, r := range rep.Residuals {
		pr := PointResidual{
			Name:   r.Name,
			DE:     format3(r.DE),
			DN:     format3(r.DN),
			D:      format3(r.D),
			Passed: r.D <= lim.TolPoint,
		}
		if !pr.Passed {
			pr.Reason = fmt.Sprintf("点位误差 %s m 超过限差 %s m", format3(r.D), format3(lim.TolPoint))
		}
		out.Points = append(out.Points, pr)
	}
	if out.Trimmed == nil {
		out.Trimmed = []string{}
	}
	return out, nil
}

// RequirePassedForActivate 启用前置条件：残差必须通过（判据③：0.87 m 必须拒绝启用）。
//
// 设计明确"没有强制通过开关"（SF-04 分支①）——只能改参数重试。
func RequirePassedForActivate(r *KnownPointResult) error {
	if r == nil || r.Passed {
		return nil
	}
	worst := ""
	if len(r.Points) > 0 {
		for _, p := range r.Points {
			if !p.Passed {
				worst = fmt.Sprintf("第 %s 点 %s，", p.Name, p.Reason)
				break
			}
		}
	}
	return errKnownPointBad(map[string]any{
		"maxPlanResidual": r.MaxPlanResidual,
		"rms":             r.RMS,
		"worstPoint":      r.WorstPoint,
		"points":          r.Points,
		"reasons":         r.Reasons,
	}, fmt.Sprintf("已知点校验未通过，禁止启用：%s最大点位误差 %s m、中误差 %s m",
		worst, r.MaxPlanResidual, r.RMS))
}

// ===== 图层 =====

// LayerInput 新建/修改图层入参（API-053 / API-054）。
type LayerInput struct {
	LayerCode  string  `json:"layerCode"`
	LayerName  string  `json:"layerName"`
	Discipline string  `json:"discipline"`
	ColorRGB   *int    `json:"colorRgb"`
	LineType   *string `json:"lineType"`
	LineWeight *int    `json:"lineWeight"`
	SortNo     *int    `json:"sortNo"`
	InLegend   *bool   `json:"inLegend"`
	IsActive   *bool   `json:"isActive"`
}

// Validate 图层入参校验。
func (in LayerInput) Validate(requireCode bool) error {
	if requireCode {
		if !layerCodePattern.MatchString(in.LayerCode) {
			return errBadParam("图层代号只能是 ASCII 字母、数字与 _ - $（禁止中文：写进 DXF 会变乱码）")
		}
		if strings.TrimSpace(in.LayerName) == "" || len(in.LayerName) > 128 {
			return errBadParam("图层中文名必填且长度 ≤ 128")
		}
	}
	if in.ColorRGB != nil && (*in.ColorRGB < 0 || *in.ColorRGB > 16777215) {
		return errBadParam("颜色 RGB 应在 0~16777215 之间")
	}
	if in.LineWeight != nil && (*in.LineWeight < 0 || *in.LineWeight > 211) {
		return errBadParam("线宽应在 0~211（DXF 1/100 mm）之间")
	}
	return nil
}

// ===== 图层映射 =====

// LayerMapInput 保存映射入参（API-056）。
type LayerMapInput struct {
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	Direction   string  `json:"direction"`
	SrcLayer    string  `json:"srcLayer"`
	LayerID     int64   `json:"layerId"`
	EntityTypes *string `json:"entityTypes"`
	UnitScale   float64 `json:"unitScale"`
}

// Validate 映射入参校验。
func (in LayerMapInput) Validate() error {
	if strings.TrimSpace(in.Code) == "" || len(in.Code) > 64 {
		return errBadParam("方案编码必填且长度 ≤ 64")
	}
	if strings.TrimSpace(in.Name) == "" || len(in.Name) > 128 {
		return errBadParam("方案名称必填且长度 ≤ 128")
	}
	if !mapDirection[in.Direction] {
		return errBadParam("方向 %q 不支持（可选 in、out、both）", in.Direction)
	}
	if strings.TrimSpace(in.SrcLayer) == "" {
		return errBadParam("源图层名必填")
	}
	if in.LayerID <= 0 {
		return errBadParam("目标标准图层必填")
	}
	if in.UnitScale <= 0 {
		return errBadParam("单位换算系数必须大于 0（mm→m 填 0.001）")
	}
	return nil
}

// ===== 中段 =====

// LevelInput 新建中段入参（API-058）。
type LevelInput struct {
	Code      string  `json:"code"`
	Name      string  `json:"name"`
	Elevation float64 `json:"elevation"`
	LevelType string  `json:"levelType"`
	SortNo    *int    `json:"sortNo"`
	IsActive  *bool   `json:"isActive"`
}

// Validate 中段入参校验。
func (in LevelInput) Validate() error {
	if strings.TrimSpace(in.Code) == "" || len(in.Code) > 32 {
		return errBadParam("中段代号必填且长度 ≤ 32")
	}
	if strings.TrimSpace(in.Name) == "" || len(in.Name) > 64 {
		return errBadParam("中段名称必填且长度 ≤ 64")
	}
	if in.LevelType == "" {
		in.LevelType = "level"
	}
	if !levelTypes[in.LevelType] {
		return errBadParam("中段类型 %q 不支持（可选 level、sublevel、bench）", in.LevelType)
	}
	// 标高范围：地表最高峰 8848 m、最深矿井 -4000 m，留足余量防止把米当成毫米填。
	if in.Elevation < -5000 || in.Elevation > 9000 {
		return errBadParam("中段标高 %.3f m 超出合理范围（-5000~9000）", in.Elevation)
	}
	return nil
}

// ===== 编号规则（ALG-26 / 30607）=====

// CodeRuleInput 改编号规则入参（API-060：水位只增不减）。
type CodeRuleInput struct {
	Template   *string `json:"template"`
	SeqWidth   *int    `json:"seqWidth"`
	ResetScope *string `json:"resetScope"`
	// CurrentSeq 只能上调：传小于库中水位的值会被拒绝（防止重号）。
	CurrentSeq *int64 `json:"currentSeq"`
	// ConfirmReset 必须显式为 true 才允许把水位调低（现场"重置年度流水"场景）。
	ConfirmReset bool `json:"confirmReset"`
}

// Validate 规则入参校验。
func (in CodeRuleInput) Validate() error {
	if in.Template == nil && in.SeqWidth == nil && in.ResetScope == nil && in.CurrentSeq == nil {
		return errBadParam("没有需要修改的字段")
	}
	if in.Template != nil {
		if err := CheckCodeTemplate(*in.Template); err != nil {
			return err
		}
	}
	if in.SeqWidth != nil && (*in.SeqWidth < 1 || *in.SeqWidth > 8) {
		return errBadParam("流水号位数应在 1~8 之间")
	}
	if in.ResetScope != nil && !resetScopes[*in.ResetScope] {
		return errBadParam("重置粒度 %q 不支持（可选 mine、year、level）", *in.ResetScope)
	}
	if in.CurrentSeq != nil && *in.CurrentSeq < 0 {
		return errBadParam("流水水位不能为负")
	}
	return nil
}

// CheckCodeTemplate 模板必须含 {seq}，且变量必须是已知集合（30607）。
//
// 为什么"缺 {seq}"是硬错误而不是警告：没有流水号位，同类型编号会全部撞车，
// 而 prj_code_rule 的唯一索引只约束 (mine_id, rule_type)，挡不住业务表重号。
func CheckCodeTemplate(tpl string) error {
	t := strings.TrimSpace(tpl)
	if t == "" {
		return errCodeRule(map[string]any{"template": tpl}, "编号模板不能为空")
	}
	if !strings.Contains(t, "{seq}") {
		return errCodeRule(map[string]any{"template": tpl},
			"编号模板必须包含 {seq} 流水号占位符，否则同类型编号会重复")
	}
	if _, _, err := calc.RenderCode(t, 1, 3, map[string]string{
		"level": "1400", "year": "2026", "type": "KC", "mine": "M001",
	}); err != nil {
		if errors.Is(err, calc.ErrUnknownVar) {
			return errCodeRule(map[string]any{"template": tpl},
				"编号模板含未知变量："+err.Error()+"（可用 {level} {year} {type} {seq} {mine}）")
		}
		return errCodeRule(map[string]any{"template": tpl}, err.Error())
	}
	return nil
}

// CodeVars 编号模板可用的变量值。
func CodeVars(levelCode, typeCode, mineCode string, year int) map[string]string {
	return map[string]string{
		"level": strings.TrimSpace(levelCode),
		"type":  strings.TrimSpace(typeCode),
		"mine":  strings.TrimSpace(mineCode),
		"year":  fmt.Sprintf("%d", year),
	}
}

// CheckCodeRuleType 规则类型白名单。
func CheckCodeRuleType(ruleType string) error {
	if !ruleTypes[ruleType] {
		return errBadParam("规则类型 %q 不支持", ruleType)
	}
	return nil
}

// ===== 小工具 =====

// format3 把米制残差格式化成设计要求的 3 位小数字符串。
//
// 用字符串而不是浮点：设计响应里 "maxPlanResidual": "0.074" 是字符串，
// 且 0.074 这类值在 float64 里是 0.07400000000000001，直接输出会变成一长串。
func format3(v float64) string {
	return fmt.Sprintf("%.3f", v)
}

func round3(v float64) float64 {
	return math.Round(v*1000) / 1000
}

// LookupFactor 在系数矩阵里查一行，把"缺行"翻译成 30004。
//
// 抽成独立函数而不是留在 service 里，是为了让判据④ 可以纯函数单测：
// 给定 6 组标准系数 + 一个非标准组合，必须报 30004 且 detail 里带三单位。
func LookupFactor(m *units.Matrix, grade, ore, metal string) (units.Factor, error) {
	f, err := m.Lookup(grade, ore, metal)
	if err != nil {
		if errors.Is(err, units.ErrNoFactor) {
			return units.Factor{}, errNoUnit(grade, ore, metal)
		}
		return units.Factor{}, err
	}
	return f, nil
}

// MatrixFrom 把库里的系数行组装成 kernel/units 的矩阵。
func MatrixFrom(rows []UnitFactor) *units.Matrix {
	fs := make([]units.Factor, 0, len(rows))
	ver := 0
	for _, r := range rows {
		note := ""
		if r.OverrideNote != nil {
			note = *r.OverrideNote
		}
		fs = append(fs, units.Factor{
			ID:        r.ID,
			GradeUnit: r.GradeUnit, OreUnit: r.OreUnit, MetalUnit: r.MetalUnit,
			Factor: r.Factor, FormulaText: r.FormulaText,
			IsOverride: r.IsOverride, OverrideNote: note,
			TableVersion: r.TableVersion,
		})
		if r.TableVersion > ver {
			ver = r.TableVersion
		}
	}
	return units.NewMatrix(fs)
}
