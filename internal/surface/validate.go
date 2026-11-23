// validate.go M4 第一批（点集导入 + DTM 构网）的业务校验，刻意写成纯函数。
//
// 与 geo/reserve 的 validate.go 同构：这里只回答"给定输入该报哪个码"，
// 需要连库才能判的事（编码是否重复、边界 WKT 是否合法、点数是否够）留给 service。
package surface

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
)

var (
	// codePattern 点集/DTM 编码：字母数字与 _-，与 srf_point_set.code varchar(32) 对齐。
	codePattern = regexp.MustCompile(`^[A-Za-z0-9_\-]{1,32}$`)

	sourceTypes = map[string]bool{"cass": true, "csv": true, "hole_collar": true}
	dedupeRules = map[string]bool{
		"highest": true, "lowest": true, "average": true, "first": true,
	}
	buildModes = map[string]bool{"scatter": true, "inside": true}
)

func errBad(format string, a ...any) *errs.Error {
	return errs.New(errs.CodeBadParam, fmt.Sprintf(format, a...))
}

// validatePointSetMeta 校验点集/DTM 的公共元信息（编码与名称）。
func validatePointSetMeta(code, name, what string) *errs.Error {
	if strings.TrimSpace(code) == "" {
		return errBad("%s编码不能为空", what)
	}
	if !codePattern.MatchString(code) {
		return errBad("%s编码只允许字母、数字、下划线与连字符，长度 1~32", what)
	}
	if strings.TrimSpace(name) == "" {
		return errBad("%s名称不能为空", what)
	}
	if len([]rune(name)) > 128 {
		return errBad("%s名称不能超过 128 个字符", what)
	}
	return nil
}

// ValidateImport 校验点集导入请求。
func ValidateImport(in *ImportRequest) *errs.Error {
	if in == nil {
		return errBad("请求体不能为空")
	}
	if e := validatePointSetMeta(in.Code, importName(in), "点集"); e != nil {
		return e
	}
	switch in.SourceType {
	case "cass", "csv":
		if in.FileID <= 0 {
			return errBad("来源为 %s 时必须先上传文件并传 fileId", in.SourceType)
		}
	case "hole_collar":
		// 从钻孔孔口建点集，不读文件
	case "dxf":
		return errs.New(errs.CodeImportUnsup, "DXF 点位导入在 B-07（等高线/剖面导出）一并提供，本期请先另存为 CSV")
	case "":
		return errBad("sourceType 不能为空（cass / csv / hole_collar）")
	default:
		return errs.New(errs.CodeImportUnsup, fmt.Sprintf("不支持的来源类型 %q（cass / csv / hole_collar）", in.SourceType))
	}
	if in.ProjectID != nil && *in.ProjectID <= 0 {
		return errBad("projectId 必须是正整数")
	}

	rule := in.DedupeRule
	if rule == "" {
		rule = "average"
	}
	if !dedupeRules[rule] {
		return errBad("去重规则必须是 highest / lowest / average / first 之一")
	}
	dist := in.DedupeDist
	if dist == 0 {
		dist = 0.01
	}
	if dist < 0.001 || dist > 10 {
		return errBad("重复点判定距离必须在 0.001~10 米之间")
	}
	if in.ZMin != nil && in.ZMax != nil && *in.ZMin >= *in.ZMax {
		return errBad("高程围栏下限必须小于上限")
	}
	return nil
}

// importName 点集名称缺省取编码（前端只填编码时也能建）。
func importName(in *ImportRequest) string {
	if strings.TrimSpace(in.Name) != "" {
		return in.Name
	}
	return in.Code
}

// ValidateBuild 校验 DTM 构网请求。
func ValidateBuild(in *BuildRequest) *errs.Error {
	if in == nil {
		return errBad("请求体不能为空")
	}
	if e := validatePointSetMeta(in.Code, buildName(in), "DTM"); e != nil {
		return e
	}
	if in.PointSetID <= 0 {
		return errBad("pointSetId 必须是正整数")
	}
	if in.ProjectID != nil && *in.ProjectID <= 0 {
		return errBad("projectId 必须是正整数")
	}
	mode := in.Mode
	if mode == "" {
		mode = "scatter"
	}
	if !buildModes[mode] {
		return errBad("构网方式必须是 scatter（散点）或 inside（闭合线内）")
	}
	if mode == "inside" && strings.TrimSpace(in.BoundaryWKT) == "" {
		return errBad("闭合线内构网必须提供 boundaryWkt")
	}
	if len(in.BoundaryWKT) > 2<<20 {
		return errBad("边界 WKT 超过 2 MB，请简化边界线")
	}
	if in.MaxEdge < 0 || in.MaxEdge > 5000 {
		return errBad("最大边长过滤必须在 0~5000 米之间（0 表示不过滤）")
	}
	if in.MinAngle < 0 || in.MinAngle >= 90 {
		return errBad("最小角参数必须在 0~89.9 度之间（仅用于质量统计）")
	}
	return nil
}

func buildName(in *BuildRequest) string {
	if strings.TrimSpace(in.Name) != "" {
		return in.Name
	}
	return in.Code
}

// resultCodePattern 结果编号（srf_volume_result / srf_balance 的 code 都是 varchar(64)）：
// 自动生成的形如 VOL-TIN-20261121-A1B2C3 / BAL-20261124-A1B2C3，
// 用户自定义也走同一白名单——留着中文/空格进去，导出 Excel 时的编码问题会拖很久才暴露。
var resultCodePattern = regexp.MustCompile(`^[A-Za-z0-9_\-\.]{1,64}$`)

// ValidateVolume 校验体积计算请求（tin / grid 共用）。
func ValidateVolume(in *VolumeRequest, method string) *errs.Error {
	if in == nil {
		return errBad("请求体不能为空")
	}
	if method != VolumeMethodTin && method != VolumeMethodGrid {
		return errBad("method 必须是 tin 或 grid")
	}
	if in.UpperDtmID <= 0 || in.LowerDtmID <= 0 {
		return errBad("upperDtmId 与 lowerDtmId 都必须是正整数")
	}
	if in.UpperDtmID == in.LowerDtmID {
		// 同一期自己做差恒为 0，让它跑完只会产出一行无意义的结果。
		return errBad("上期与下期不能是同一个 DTM")
	}
	if in.ProjectID != nil && *in.ProjectID <= 0 {
		return errBad("projectId 必须是正整数")
	}
	code := strings.TrimSpace(in.Code)
	if code != "" && !resultCodePattern.MatchString(code) {
		return errBad("结果编号只允许字母、数字、下划线、连字符与点，长度 1~64")
	}
	if len(in.BoundaryWKT) > 2<<20 {
		return errBad("计算范围 WKT 超过 2 MB，请简化边界线")
	}
	if strings.TrimSpace(in.BoundaryWKT) != "" {
		up := strings.ToUpper(strings.TrimSpace(in.BoundaryWKT))
		if !strings.HasPrefix(up, "POLYGON") && !strings.HasPrefix(up, "MULTIPOLYGON") {
			return errBad("计算范围必须是 POLYGON 或 MULTIPOLYGON（当前看起来不是 WKT 面）")
		}
	}

	if method == VolumeMethodGrid {
		if in.GridSpacing == 0 {
			in.GridSpacing = 1.0 // 设计默认 1 m
		}
		if in.GridSpacing < 0.1 || in.GridSpacing > 10 {
			return errBad("格距必须在 0.1~10 米之间")
		}
		// 最小厚度是 grid 法的必填口径（F-D09 规则②）：不给默认值，
		// 让调用方明确表态"要不要滤掉薄层"，因为这个参数会改变结论。
		if in.MinThickness == 0 {
			in.MinThickness = 0.05
		}
	} else if in.GridSpacing != 0 {
		// tin 法不接受格距：静默忽略会让人以为"设了 2 m 格距"，结果其实是逐三角积分。
		return errBad("三角网法（tin）不接受 gridSpacing；要按格距算请用 /surface/volumes/grid")
	}
	if in.MinThickness < 0 {
		return errBad("最小厚度不能为负")
	}
	if in.MinThickness > 10 {
		return errBad("最小厚度不应超过 10 米（会把真实薄层全部滤掉）")
	}
	if len(in.LayerDSL) > calc.MaxLayerDSLLength {
		// 长度上限跟着落库列（varchar(255)）走，见 calc.MaxLayerDSLLength 的说明。
		return errBad("分层表达式过长（%d 字符，上限 %d），可用步距写法表达同样的分层",
			len(in.LayerDSL), calc.MaxLayerDSLLength)
	}
	if strings.TrimSpace(in.LayerDSL) != "" && method != VolumeMethodGrid {
		return errs.New(errs.CodeLayerSemantic, "分层报量只支持格网法（grid）")
	}
	if strings.TrimSpace(in.LayerDSL) != "" {
		// 分层表达式在受理阶段就完整解析一遍：语法/语义错误带着 line:col 直接回 400。
		// 留给任务里报的话，用户只会看到"任务失败"，还得翻日志才知道是第几列写错了。
		// 解析是纯函数、微秒级，重复解析一次比"受理成功但必然失败"划算。
		if _, err := calc.ParseLayerDSL(in.LayerDSL); err != nil {
			return translateLayerError(err)
		}
	}
	return nil
}

// ValidateBalance 校验土方平衡请求（B-05）。
//
// 这里唯一"不直观"的规则是：balance 模式**禁止**带 targetElevation。
// 带了说明调用方自己都没想清要"求平衡"还是"验算某个标高"——两种模式的
// 结果含义完全不同（一个是被求解出来的、一个是被指定的），混着收下会让
// 报表上分不清这个标高到底是谁给的。
func ValidateBalance(in *BalanceRequest) *errs.Error {
	if in == nil {
		return errBad("请求体不能为空")
	}
	if in.DtmID <= 0 {
		return errBad("dtmId 必须是正整数")
	}
	if in.ProjectID != nil && *in.ProjectID <= 0 {
		return errBad("projectId 必须是正整数")
	}
	code := strings.TrimSpace(in.Code)
	if code != "" && !resultCodePattern.MatchString(code) {
		return errBad("结果编号只允许字母、数字、下划线、连字符与点，长度 1~64")
	}
	mode := strings.TrimSpace(in.TargetMode)
	if mode == "" {
		mode = BalanceTargetBalance // 设计默认：不指定就是求平衡
	}
	in.TargetMode = mode
	switch mode {
	case BalanceTargetBalance:
		if in.TargetElevation != nil {
			return errBad("求平衡模式（targetMode=balance）不接受 targetElevation；要验算某个标高请用 targetMode=elevation")
		}
	case BalanceTargetElevation:
		// 用指针而不是 float64：标高 0 是合法值（海平面附近矿区），
		// 用零值判断"没填"会把一个真实标高判成缺参数。
		if in.TargetElevation == nil {
			return errBad("指定标高模式（targetMode=elevation）必须给 targetElevation")
		}
		// 矿山高程在 -500~9000 m 量级；超出这个范围基本是填错了单位（比如填了毫米）。
		if *in.TargetElevation < -500 || *in.TargetElevation > 9000 {
			return errBad("targetElevation 应在 -500~9000 米之间，当前 %.3f", *in.TargetElevation)
		}
	default:
		return errBad("targetMode 必须是 balance 或 elevation")
	}
	if len(in.BoundaryWKT) > 2<<20 {
		return errBad("计算范围 WKT 超过 2 MB，请简化边界线")
	}
	if strings.TrimSpace(in.BoundaryWKT) != "" {
		up := strings.ToUpper(strings.TrimSpace(in.BoundaryWKT))
		if !strings.HasPrefix(up, "POLYGON") && !strings.HasPrefix(up, "MULTIPOLYGON") {
			return errBad("计算范围必须是 POLYGON 或 MULTIPOLYGON（当前看起来不是 WKT 面）")
		}
	}
	// 容差是"体积相对误差"，0 表示用服务端默认值。
	if in.Tolerance < 0 {
		return errBad("tolerance 不能为负")
	}
	if in.Tolerance > 0 && in.Tolerance < 1e-6 {
		// 再小也收敛不了（浮点噪声量级），却会把 30 轮迭代白跑完。
		return errBad("tolerance 过小（下限 1e-6），双精度下无法分辨，请放宽")
	}
	if in.Tolerance > 0.2 {
		return errBad("tolerance 过大（上限 0.2），这样的结果不能宣称平衡")
	}
	return nil
}
