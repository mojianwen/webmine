// validate.go 地下测量模块的纯校验函数（"该报哪个码"）。
//
// 这里只做判断，不查库、不改状态——所以每个函数都能拿表驱动单测直接打。
// 需要查库的约束（唯一性、跨记录引用）放在 repo 的 SQL 里，或者由 service 先取后判。
package survey

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// 导线类型白名单（对齐 ck_traverse_type）。
var traverseTypes = map[string]string{
	"main":       "主巷",
	"branch":     "分支",
	"raise":      "天井",
	"connection": "联络道",
}

// 支距推进方式白名单（对齐 ck_offset_mode）。
var advanceModes = map[string]string{
	"centerline": "沿中线",
	"direction":  "沿指定方向",
}

// 断面类型白名单（对齐 ck_tsection_type）。
var sectionTypes = map[string]string{
	"three_center_arch": "三心拱",
	"four_center_arch":  "四心拱",
	"five_center_arch":  "五心拱",
	"arc_arch":          "圆弧拱",
	"circle":            "圆形",
	"trapezoid":         "梯形",
	"rect":              "矩形",
}

// generateableTypes 支距法能**自动生成**的断面类型。
//
// 只有两种：矩形包络（左右距不一致也能画）与半圆拱（宽高能反推直墙高）。
// 三心拱/四心拱/五心拱要靠显式的拱弧半径关系，梯形要靠顶宽/坡角——
// 支距只给了 4 个数（左右上下），信息量不足以唯一确定这些形状。
// 硬猜的代价见 ALG-20：三心拱按半圆拱算，面积差 23%、工程量虚增 30%，
// 而界面上完全看不出异常。所以这里明确拒绝，让用户改走 PG-61 的参数化/点列入口。
var generateableTypes = map[string]string{
	"rect":     "矩形包络",
	"arc_arch": "半圆拱",
}

// 断面尺寸的合理区间（SF-23 分支③：面积 < 1 m² 或 > 40 m² 警告）。
const (
	sectionAreaWarnMin = 1.0
	sectionAreaWarnMax = 40.0
	// 左右距相对偏差超过该比例时，拱形断面拒绝参数化生成。
	// 5% 是经验值：现场两侧量距各差一两厘米很正常，差到 10 cm 以上通常是真的不对称
	// （偏帮、留台阶），此时拱顶必然不在中线正上方，半圆拱模型已经不成立。
	archSymmetryTolPct = 5.0
	// maxTunnelSpan 单条导线允许的最大边长（m）。测站之间超过这个距离，
	// 多半是把两个中段或两个采区的点录进了同一条导线（跨中段串联是常见误操作）。
	maxStationStep = 2000.0
)

// NormalizeTraverseType 规范化导线类型：空值取 main，非法值报 10001。
func NormalizeTraverseType(v string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(v))
	if t == "" {
		return "main", nil
	}
	if _, ok := traverseTypes[t]; !ok {
		return "", errs.New(errs.CodeBadParam, fmt.Sprintf(
			"traverseType 只能是 main/branch/raise/connection（当前 %q）", v))
	}
	return t, nil
}

// NormalizeAdvanceMode 规范化推进方式：空值取 centerline。
func NormalizeAdvanceMode(v string) (string, error) {
	m := strings.ToLower(strings.TrimSpace(v))
	if m == "" {
		return "centerline", nil
	}
	if _, ok := advanceModes[m]; !ok {
		return "", errs.New(errs.CodeBadParam, fmt.Sprintf(
			"advanceMode 只能是 centerline/direction（当前 %q）", v))
	}
	return m, nil
}

// NormalizeSectionType 校验并规范化断面类型。
//
// 兼容设计文档的别名（arch_regular / arch_three_center 等，见表 T449）：
// 设计表用的是 `arch_*` 前缀，DDL 的 ck_tsection_type 用的是 `*_arch` 后缀，
// 两种写法都认，落库统一用 DDL 的写法。
func NormalizeSectionType(v string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(v))
	if t == "" {
		return "rect", nil
	}
	// 设计别名 → DDL 取值
	alias := map[string]string{
		"arch_regular":      "arc_arch",
		"arch_three_center": "three_center_arch",
		"arch_four_center":  "four_center_arch",
		"arch_five_center":  "five_center_arch",
		"rectangle":         "rect",
		"arched":            "arc_arch",
	}
	if a, ok := alias[t]; ok {
		t = a
	}
	if _, ok := sectionTypes[t]; !ok {
		return "", errs.New(errs.CodeSectionParam, fmt.Sprintf(
			"sectionType %q 不在允许范围（three_center_arch/four_center_arch/five_center_arch/"+
				"arc_arch/circle/trapezoid/rect）", v))
	}
	return t, nil
}

// CheckOffsetDims 校验一组支距的四个尺寸（ALG-20 步骤 1 的输入前提）。
//
// left/right/up/down 都必须 > 0（ck_offset_dims 同款约束）：
// 左距写成负数在 90% 的情况是"左右填反了"，不是"负向距离"，
// 直接拦下来比让它生成一个镜像断面友好得多。
func CheckOffsetDims(in OffsetRequest) error {
	if !isFinite(in.StepDist) || in.StepDist < 0 {
		return errs.New(errs.CodeSectionParam, fmt.Sprintf("步距必须 ≥ 0（当前 %v）", in.StepDist))
	}
	if !isFinite(in.LeftDist) || in.LeftDist <= 0 {
		return errs.New(errs.CodeSectionParam, fmt.Sprintf("左距必须 > 0（当前 %v）：负值通常是左右写反", in.LeftDist))
	}
	if !isFinite(in.RightDist) || in.RightDist <= 0 {
		return errs.New(errs.CodeSectionParam, fmt.Sprintf("右距必须 > 0（当前 %v）：负值通常是左右写反", in.RightDist))
	}
	if !isFinite(in.UpHeight) || in.UpHeight <= 0 {
		return errs.New(errs.CodeSectionParam, fmt.Sprintf("上高必须 > 0（当前 %v）", in.UpHeight))
	}
	if !isFinite(in.DownHeight) || in.DownHeight <= 0 {
		return errs.New(errs.CodeSectionParam, fmt.Sprintf("下高必须 > 0（当前 %v）", in.DownHeight))
	}
	width := in.LeftDist + in.RightDist
	if err := calc.CheckSectionWidth(width); err != nil {
		return errs.New(errs.CodeSectionParam, fmt.Sprintf(
			"左右距之和（净宽）%v m 超出允许范围 [%g, %g]",
			round3(width), calc.SectionWidthMin, calc.SectionWidthMax)).Wrap(err)
	}
	return nil
}

// CheckStepOrder 校验"插入这一行后，同导线的步距是否仍然单调"。
//
// 依据 EX-52：报 70002 并指出是第几组、哪个值小于哪个值。
// station_seq 与 step_dist 必须**同向单调**——只比步距不比站序的话，
// 用户把站序填反（3、2、1）但步距递增时会被放过，蒙皮时断面顺序颠倒，实体自交。
func CheckStepOrder(existing []OffsetRecord, add OffsetRequest) error {
	for _, r := range existing {
		if r.StationSeq == add.StationSeq {
			return errs.New(errs.CodeBadParam, fmt.Sprintf(
				"站序 %d 已存在（步距 %v m）：同一导线内站序不能重复，请改用新的站序或先删除原记录",
				add.StationSeq, round3(r.StepDist)))
		}
	}
	// 找前后邻居：seq 比它小的最大值、比它大的最小值。
	var prev, next *OffsetRecord
	for i := range existing {
		r := &existing[i]
		if r.StationSeq < add.StationSeq {
			if prev == nil || r.StationSeq > prev.StationSeq {
				prev = r
			}
		} else if r.StationSeq > add.StationSeq {
			if next == nil || r.StationSeq < next.StationSeq {
				next = r
			}
		}
	}
	if prev != nil && add.StepDist <= prev.StepDist {
		return errs.New(errs.CodeStepNonMono, fmt.Sprintf(
			"第 %d 组步距 %v m 不大于前一组（第 %d 组 %v m）：步距必须沿导线严格递增",
			add.StationSeq, round3(add.StepDist), prev.StationSeq, round3(prev.StepDist)))
	}
	if next != nil && add.StepDist >= next.StepDist {
		return errs.New(errs.CodeStepNonMono, fmt.Sprintf(
			"第 %d 组步距 %v m 不小于后一组（第 %d 组 %v m）：步距必须沿导线严格递增",
			add.StationSeq, round3(add.StepDist), next.StationSeq, round3(next.StepDist)))
	}
	return nil
}

// CheckStations 校验导线测站序列：至少 2 个（否则连不成折线）、站号不重复、相邻不过远。
//
// 返回规范化后的站号列表（去空白）。重复站号会撞 uq_sur_station 的唯一索引，
// 但那条报错长这样："duplicate key value violates unique constraint uq_sur_station"，
// 用户看不懂是哪两个站重复了。这里提前给"第 2 个与第 1 个站号相同"。
func CheckStations(sts []StationInput) error {
	if len(sts) < 2 {
		return errs.New(errs.CodeBadParam, fmt.Sprintf(
			"导线至少需要 2 个测站才能连成折线（当前 %d 个）", len(sts)))
	}
	seen := make(map[string]int, len(sts))
	for i, s := range sts {
		no := strings.TrimSpace(s.StationNo)
		if no == "" {
			return errs.New(errs.CodeBadParam, fmt.Sprintf("第 %d 个测站的测点号为空", i+1))
		}
		if len([]rune(no)) > 32 {
			return errs.New(errs.CodeBadParam, fmt.Sprintf("第 %d 个测站的测点号超过 32 字符", i+1))
		}
		if prev, dup := seen[no]; dup {
			return errs.New(errs.CodeBadParam, fmt.Sprintf(
				"测点号 %q 重复（第 %d 个与第 %d 个）：同一导线内测点号必须唯一", no, i+1, prev))
		}
		seen[no] = i + 1
		if !isFinite(s.E) || !isFinite(s.N) || !isFinite(s.Z) {
			return errs.New(errs.CodeBadParam, fmt.Sprintf("第 %d 个测站的坐标不是有效数字", i+1))
		}
		if s.RoofElev != nil && s.FloorElev != nil && *s.RoofElev <= *s.FloorElev {
			return errs.New(errs.CodeBadParam, fmt.Sprintf(
				"第 %d 个测站（%s）的顶板高程 %v 不大于底板高程 %v",
				i+1, no, *s.RoofElev, *s.FloorElev))
		}
		// 相邻站过远：跨中段串联的典型征兆（一个采区几百米，跨中段几千米）。
		if i > 0 {
			d := math.Sqrt(
				(s.E-sts[i-1].E)*(s.E-sts[i-1].E) +
					(s.N-sts[i-1].N)*(s.N-sts[i-1].N) +
					(s.Z-sts[i-1].Z)*(s.Z-sts[i-1].Z))
			if d > maxStationStep {
				return errs.New(errs.CodeBadParam, fmt.Sprintf(
					"第 %d 与第 %d 个测站相距 %v m（> %g m）：同一导线的相邻测站不可能这么远，"+
						"通常是不同中段/采区的点录进了同一条导线，请拆成两条",
					i, i+1, round3(d), maxStationStep))
			}
		}
	}
	return nil
}

// CheckGenerateable 校验断面类型能否由支距自动生成；不能则给出替代路径。
func CheckGenerateable(sectionType string) error {
	if _, ok := generateableTypes[sectionType]; ok {
		return nil
	}
	name := sectionTypes[sectionType]
	if name == "" {
		name = sectionType
	}
	return errs.New(errs.CodeSectionParam, fmt.Sprintf(
		"断面类型「%s」无法只凭左右距/上高/下高自动生成：这类轮廓还需要拱弧半径关系或顶宽，"+
			"支距给不出这些信息。请改用矩形包络录入，或到 PG-61 断面列表用参数化/实测点列生成",
		name))
}

// SectionGeometry 由一组支距反推断面几何参数（不含落库）。
//
// 返回：净宽 B、全高 H、中心偏移、直墙高 h₁（仅半圆拱有值）。
//
// 中心偏移的推导（BR-35 最容易搞反的一条）：
//
//	down_height 是"中线到底板的距离"，而 BR-35 规定 center_offset = −(中线到底板的距离)，
//	因为它是"移动坐标原点"：center_offset = −1 表示中线在底板以上 1 m。
//	所以 center_offset = −down_height，不是 +down_height。
//	写反的效果：整条巷道标高系统性偏 2·down（约 3 m），2000 条一起偏，验收才发现。
func SectionGeometry(in OffsetRequest) (width, height, centerOffset, wallHeight float64) {
	width = in.LeftDist + in.RightDist
	height = in.UpHeight + in.DownHeight
	centerOffset = -in.DownHeight
	return width, height, centerOffset, 0
}

// CheckArchSymmetry 拱形断面的左右距对称性校验。
//
// 半圆拱的拱顶必须在中线正上方，而中线位置由左右距之比决定。
// 左右距差太多时"拱顶"会偏到一边，参数化模型画不出来（画出来也是错的）。
func CheckArchSymmetry(in OffsetRequest) error {
	width := in.LeftDist + in.RightDist
	diff := math.Abs(in.LeftDist - in.RightDist)
	limit := math.Max(0.01, width*archSymmetryTolPct/100)
	if diff > limit {
		return errs.New(errs.CodeSectionParam, fmt.Sprintf(
			"拱形断面的左右距相差 %v m（> 允许 %v m，即净宽的 %g%%）：拱顶会明显偏离中线，"+
				"半圆拱模型不成立。请改选矩形包络录入，或在 PG-61 用实测点列生成",
			round3(diff), round3(limit), archSymmetryTolPct))
	}
	return nil
}

// SectionAreaWarning 面积超出合理区间时的告警文案（非阻塞；SF-23 分支③）。
//
// 返回空串表示无告警。这里刻意不报错：实测确实存在小断面（通风天井）与
// 大断面（硐室），把正常数据拦住比漏一个告警更糟。
func SectionAreaWarning(area float64) string {
	if area <= 0 {
		return ""
	}
	if area < sectionAreaWarnMin {
		return fmt.Sprintf("断面面积 %v m² 小于 %g m²，请核对左右距/上下高是否录错", round3(area), sectionAreaWarnMin)
	}
	if area > sectionAreaWarnMax {
		return fmt.Sprintf("断面面积 %v m² 大于 %g m²，请确认这不是硐室或两条巷道混录", round3(area), sectionAreaWarnMax)
	}
	return ""
}

// 工具函数

// isFinite 判断浮点数既非 NaN 也非 Inf。
func isFinite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// round3 保留 3 位小数用于文案（与 numeric(10,3) 的精度一致）。
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

// sortOffsetsBySeq 按站序升序排（不改入参）。
func sortOffsetsBySeq(rs []OffsetRecord) []OffsetRecord {
	out := append([]OffsetRecord(nil), rs...)
	sort.Slice(out, func(i, j int) bool { return out[i].StationSeq < out[j].StationSeq })
	return out
}
