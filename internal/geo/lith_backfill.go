// lith_backfill.go 岩性代号补全的两条纯规则（不碰 DB，便于单测钉死口径）。
//
// 背景：3DMine 导出的岩性页签只有「工程号 + 从 + 至 + 描述」，没有代号；
// 化验页签更没有岩性列。于是导入后 geo_lithology_interval.lith_code 全空、
// geo_sample.lith_code 全空，体检里「体重缺失」刷屏——而真正的第一因是没岩性
// （岩性均值按 lith_code 关联，NULL 永远不会等于 NULL）。
//
// 这里只做两件事：
//
//	① 把现场描述（矿体/岩石/围岩…）归一到 sys_dict_item(dict_type='lithology') 的代号；
//	② 样品落在多个岩性段时，按「重叠长度最长」取一个，并如实标记跨段与并列冲突。
package geo

import "math"

// lithOverlapEps 重叠长度容差（m）。小于它的重叠视为"只是接触"，
// 与排他约束 numrange '[)' 的半开口径一致。
const lithOverlapEps = 1e-6

// defaultLithDescToCode 现场常见描述 → 岩性字典代号（与 sys_dict_item 的
// dict_type='lithology' 种子一致：GRANITE/DIORITE/LIMESTONE/SANDSTONE/SCHIST/
// SKARN/ORE/WASTE/SOIL/UNKNOWN）。
//
// 键按「去空格后精确匹配」比较；用户可在请求里覆盖或补充，值写空串表示
// 「这个描述暂时不映射」，避免把有争议的叫法硬塞进某个代号。
var defaultLithDescToCode = map[string]string{
	"矿体":  "ORE",
	"矿石":  "ORE",
	"岩石":  "WASTE",
	"围岩":  "WASTE",
	"夹石":  "WASTE",
	"表土":  "SOIL",
	"第四系": "SOIL",
	"花岗岩": "GRANITE",
	"闪长岩": "DIORITE",
	"灰岩":  "LIMESTONE",
	"石灰岩": "LIMESTONE",
	"砂岩":  "SANDSTONE",
	"片岩":  "SCHIST",
	"矽卡岩": "SKARN",
}

// ResolveLithCode 把岩性描述转成代号。
//
// 匹配键用 HeaderKey（去掉全部空白 + 小写）：现场描述里「岩 石」「岩　石」
// （半角/全角空格）很常见，按原串比较会整库补不上而报表只显示 0 变更。
// 但只做空白归一，不做模糊匹配——「岩石（强风化）」必须由人工给映射，
// 自动猜成 WASTE 会把岩性柱悄悄改错。
//
// override 优先于内置表（含"显式置空"语义）；desc 为空返回 false。
func ResolveLithCode(desc string, override map[string]string) (string, bool) {
	key := HeaderKey(desc)
	if key == "" {
		return "", false
	}
	for k, v := range override {
		if HeaderKey(k) != key {
			continue
		}
		v = cleanCell(v)
		return v, v != ""
	}
	v, ok := defaultLithDescToCode[key]
	return v, ok
}

// LithSegment 回填用的最小岩性段投影（只要区间与代号）。
type LithSegment struct {
	ID   int64
	From float64
	To   float64
	Code string
}

// LithPick 一个样品区间的岩性选取结果。
type LithPick struct {
	Code     string  // 选中的代号；空表示没选到
	Overlap  float64 // 与选中段的重叠长度（m）
	Straddle bool    // 命中了多个段（样品跨岩性界面）
	Tie      bool    // 多个段并列最长且代号不同（已取浅段，需人工复核）
	OK       bool    // 是否选到可用代号
}

// PickLithSegment 按「重叠长度最长」为样品区间挑一个岩性代号。
//
// 规则与理由：
//   - 只统计重叠 > eps 的段（相邻段的 to==from 不算重叠，避免边界样品被两边抢）；
//   - 跳过没有代号的段（推导不出代号，不能拿"空"去盖"空"）；
//   - 并列最长且代号相同 → 不算冲突；代号不同 → 取起始深度小的（浅段），
//     置 Tie 让调用方列进复核清单——静默二选一才是真正危险的做法；
//     并列判定不依赖入参顺序（显式比 From），调用方排不排序结果都一样；
//   - 一段都没命中 → OK=false，由调用方计入"无岩性段覆盖"，绝不填 UNKNOWN
//     糊过去（UNKNOWN 会让体检从"缺岩性"变成"岩性无均值"，问题被藏起来）。
func PickLithSegment(from, to float64, segs []LithSegment) LithPick {
	var pick LithPick
	var pickedFrom float64
	hits := 0
	for _, seg := range segs {
		ov := math.Min(to, seg.To) - math.Max(from, seg.From)
		if ov <= lithOverlapEps {
			continue
		}
		// 跨段计数包含"没代号"的段：样品确实跨过了岩性界面，
		// 哪怕其中一段还没代号，也该进复核清单。
		hits++
		if seg.Code == "" {
			continue
		}
		switch {
		case ov > pick.Overlap+lithOverlapEps:
			pick = LithPick{Code: seg.Code, Overlap: ov, OK: true}
			pickedFrom = seg.From
		case math.Abs(ov-pick.Overlap) <= lithOverlapEps && pick.OK && seg.From < pickedFrom:
			// 并列且本段更浅：换成它，并记下冲突（代号不同才算真冲突）。
			if seg.Code != pick.Code {
				pick.Tie = true
			}
			pick.Code = seg.Code
			pickedFrom = seg.From
		case math.Abs(ov-pick.Overlap) <= lithOverlapEps && seg.Code != pick.Code:
			pick.Tie = true
		}
	}
	pick.Straddle = hits > 1
	return pick
}
