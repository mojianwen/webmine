// import_template.go 导入模板：常见源列名 → 标准字段的内置别名表。
//
// 为什么需要：现场 Excel 的列名五花八门（工程号/钻孔号/孔号、从/自/起始深度），
// 要求用户为每个页签手写一套映射 JSON 才算「能导入」，等于把建库成本转嫁给现场。
// 这里把 3DMine 示例库与常见化验单的列名固化下来，配合元素列识别，
// 做到「上传即可导」；用户仍可通过显式映射覆盖任何一条。
package geo

import (
	"regexp"
	"strings"
)

var gradeHeader = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9]*)\s*(?:\(([^()]+)\)|\[([^\[\]]+)\]|（([^（）]+)）|@([^@]+)|(%))$`)

func gradeHeaderParts(header string) (string, string) {
	parts := gradeHeader.FindStringSubmatch(strings.TrimSpace(header))
	if parts == nil || !looksLikeElement(parts[1]) {
		return "", ""
	}
	unit := strings.ToLower(strings.TrimSpace(strings.Join(parts[2:], "")))
	return parts[1], strings.ReplaceAll(unit, "³", "3")
}

// columnAliases 目标表类型 → 源列名别名 → 标准字段。
//
// 别名按 HeaderKey 匹配（忽略空格与大小写），所以「开孔坐标 E」和「开孔坐标E」等价。
var columnAliases = map[string]map[string]string{
	"collar": {
		"工程号": "hole_no", "钻孔号": "hole_no", "孔号": "hole_no", "钻孔编号": "hole_no",
		"开孔坐标e": "collar_e", "东坐标": "collar_e", "x坐标": "collar_e", "e": "collar_e", "坐标x": "collar_e",
		"开孔坐标n": "collar_n", "北坐标": "collar_n", "y坐标": "collar_n", "n": "collar_n", "坐标y": "collar_n",
		"开孔坐标r": "collar_z", "开孔坐标z": "collar_z", "高程": "collar_z", "孔口标高": "collar_z",
		"z坐标": "collar_z", "z": "collar_z", "标高": "collar_z",
		"最大孔深": "depth_max", "孔深": "depth_max", "终孔深度": "depth_max",
		"方位角": "azimuth", "开孔方位角": "azimuth", "设计方位角": "azimuth",
		"倾角": "dip", "开孔倾角": "dip", "设计倾角": "dip",
		"轨迹类型": "trajectory_method", "轨迹计算方法": "trajectory_method", "轨迹算法": "trajectory_method",
		"开孔日期": "drilled_at", "施工日期": "drilled_at", "开孔时间": "drilled_at",
	},
	"survey": {
		"工程号": "hole_no", "钻孔号": "hole_no", "孔号": "hole_no", "钻孔编号": "hole_no",
		"深度": "depth", "测点深度": "depth", "测深": "depth",
		"方位角": "azimuth", "倾角": "dip",
	},
	"sample": {
		"工程号": "hole_no", "钻孔号": "hole_no", "孔号": "hole_no", "钻孔编号": "hole_no",
		"从": "depth_from", "自": "depth_from", "起始深度": "depth_from", "自深度": "depth_from", "起": "depth_from",
		"至": "depth_to", "终止深度": "depth_to", "至深度": "depth_to", "止": "depth_to",
		"样品号": "sample_no", "样号": "sample_no", "样品编号": "sample_no",
		"化验编号": "assay_no", "分析编号": "assay_no", "送样单号": "assay_no",
		"岩性代号": "lith_code", "岩性代码": "lith_code",
		"采样方法": "sample_method", "采样日期": "sampled_at",
	},
	"lithology": {
		"工程号": "hole_no", "钻孔号": "hole_no", "孔号": "hole_no", "钻孔编号": "hole_no",
		"从": "depth_from", "自": "depth_from", "起始深度": "depth_from", "自深度": "depth_from",
		"至": "depth_to", "终止深度": "depth_to", "至深度": "depth_to",
		"岩性描述": "lith_desc", "岩性名称": "lith_desc", "岩性": "lith_desc", "描述": "lith_desc",
		"岩性代号": "lith_code", "岩性代码": "lith_code",
	},
	"density": {
		"工程号": "hole_no", "钻孔号": "hole_no", "孔号": "hole_no",
		"样品号": "sample_no", "样号": "sample_no", "样品编号": "sample_no",
		"岩性代号": "lith_code", "岩性代码": "lith_code", "矿石类型": "lith_code", "岩性": "lith_code",
		"小体重": "density_value", "体重": "density_value", "密度": "density_value",
		"湿度": "moisture", "含水率": "moisture",
		"测定方法": "method", "方法": "method",
		"取值方式": "value_mode",
	},
	"check": {
		"样品号": "sample_no", "样号": "sample_no", "样品编号": "sample_no",
		"分析编号": "assay_no", "检查类型": "check_type", "类型": "check_type",
		"内检外检": "check_type", "检验类型": "check_type",
		"原分析结果": "orig_grade", "原品位": "orig_grade", "原结果": "orig_grade",
		"外检结果": "check_grade", "检查结果": "check_grade", "复检结果": "check_grade", "内检结果": "check_grade",
		"绝对误差": "abs_error", "相对误差": "rel_error",
		"检查单位": "check_lab", "检验单位": "check_lab", "检查日期": "checked_at",
	},
}

// AutoMapping 按内置别名表 + 元素列识别，把表头自动映射到标准字段。
//
// 返回「表头 -> 标准字段」，品位列写成 grade:元素。未识别的列不出现在结果里
// （宁可少映射后报「缺必填字段」，也不要把「样长」硬塞进某个字段）。
func AutoMapping(tableType string, headers []string) map[string]string {
	aliases := columnAliases[tableType]
	out := make(map[string]string, len(headers))
	for _, h := range headers {
		if std, ok := aliases[HeaderKey(h)]; ok {
			out[h] = std
			continue
		}
		// 化验表里长得像元素代号的列（TFe / Au / Cu / TFe111）一律按品位列处理
		if tableType == "sample" {
			if element, unit := gradeHeaderParts(h); element != "" {
				out[h] = gradeFieldPrefix + element + "@" + unit
			} else if looksLikeElement(h) {
				out[h] = gradeFieldPrefix + strings.TrimSpace(h)
			}
		}
	}
	return out
}

// AutoMappingCoverage 返回自动映射覆盖到的标准字段集合（便于前端提示「还缺哪些」）。
func AutoMappingCoverage(mapping map[string]string) map[string]bool {
	out := make(map[string]bool, len(mapping))
	for _, std := range mapping {
		if strings.HasPrefix(strings.ToLower(std), gradeFieldPrefix) {
			continue
		}
		out[std] = true
	}
	return out
}
