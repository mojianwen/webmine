package geo

import "testing"

// 岩性代号补全的口径测试。
//
// 这里每条断言都对应一个"错了也看不出来"的现场坑：
//   - 描述带空格/全角空格对不上字典 → 整库补不上，报表却只显示 0 变更；
//   - 跨段样品按第一段硬取 → 半个样品的岩性张冠李戴；
//   - 边界相接（to==from）算成重叠 → 界面上的样品被前一段抢走；
//   - 把 UNKNOWN 当兜底 → 体检从"缺岩性"变成"岩性无均值"，根因被藏起来。
func TestResolveLithCode(t *testing.T) {
	cases := []struct {
		desc     string
		override map[string]string
		wantCode string
		wantOK   bool
	}{
		{"矿体", nil, "ORE", true},
		{"岩石", nil, "WASTE", true},
		{" 岩石 ", nil, "WASTE", true},     // 首尾空格
		{"岩\u3000石", nil, "WASTE", true}, // 全角空格（cleanCell 归一）
		{"围岩", nil, "WASTE", true},
		{"矽卡岩", nil, "SKARN", true},
		{"黏土", nil, "", false},      // 不在内置表，交给用户补映射
		{"", nil, "", false},        // 空描述
		{"岩石（强风化）", nil, "", false}, // 不做模糊匹配，避免误归一
		{"岩石", map[string]string{"岩石": "SOIL"}, "SOIL", true},
		{"黏土", map[string]string{"黏土": "WASTE"}, "WASTE", true},
		{"岩石", map[string]string{"岩石": ""}, "", false}, // 显式置空 = 暂不映射
	}
	for _, c := range cases {
		code, ok := ResolveLithCode(c.desc, c.override)
		if code != c.wantCode || ok != c.wantOK {
			t.Errorf("ResolveLithCode(%q) = (%q,%v)，期望 (%q,%v)", c.desc, code, ok, c.wantCode, c.wantOK)
		}
	}
}

func TestPickLithSegment(t *testing.T) {
	// 一段 0~100 全是矿体
	single := []LithSegment{{ID: 1, From: 0, To: 100, Code: "ORE"}}
	// 0~20 围岩、20~100 矿体
	split := []LithSegment{
		{ID: 1, From: 0, To: 20, Code: "WASTE"},
		{ID: 2, From: 20, To: 100, Code: "ORE"},
	}
	// 0~50 与 50~100 各占一半、代号不同
	tieEven := []LithSegment{
		{ID: 1, From: 0, To: 50, Code: "WASTE"},
		{ID: 2, From: 50, To: 100, Code: "ORE"},
	}
	// 各占一半但代号相同
	tieSame := []LithSegment{
		{ID: 1, From: 0, To: 50, Code: "ORE"},
		{ID: 2, From: 50, To: 100, Code: "ORE"},
	}
	// 无代号的段 + 有代号的段
	withBlank := []LithSegment{
		{ID: 1, From: 0, To: 60, Code: ""},
		{ID: 2, From: 60, To: 100, Code: "WASTE"},
	}

	cases := []struct {
		name     string
		from, to float64
		segs     []LithSegment
		wantCode string
		wantOK   bool
		straddle bool
		tie      bool
	}{
		{"单段完全覆盖", 10, 30, single, "ORE", true, false, false},
		{"跨段取重叠更长的一段", 10, 40, split, "ORE", true, true, false},
		{"跨段但大部分在前一段", 0, 25, split, "WASTE", true, true, false},
		{"并列且代号不同：取浅段并标冲突", 25, 75, tieEven, "WASTE", true, true, true},
		{"并列但代号相同：不算冲突", 25, 75, tieSame, "ORE", true, true, false},
		{"边界相接不算重叠", 20, 20, split, "", false, false, false},
		{"完全落在无代号段", 10, 30, withBlank, "", false, false, false},
		// 跨段计数含无代号段：样品确实跨过了界面，应进复核清单
		{"部分落在无代号段：代号取有代号的那段，但仍算跨段", 50, 70, withBlank, "WASTE", true, true, false},
		{"没有任何段", 10, 30, nil, "", false, false, false},
		{"零长样品不取值", 30, 30, single, "", false, false, false},
	}
	for _, c := range cases {
		got := PickLithSegment(c.from, c.to, c.segs)
		if got.Code != c.wantCode || got.OK != c.wantOK || got.Straddle != c.straddle || got.Tie != c.tie {
			t.Errorf("%s：PickLithSegment(%v,%v) = %+v，期望 code=%q ok=%v straddle=%v tie=%v",
				c.name, c.from, c.to, got, c.wantCode, c.wantOK, c.straddle, c.tie)
		}
	}
}

// 并列判定不能依赖入参顺序：倒着传也要取到浅段。
func TestPickLithSegmentOrderIndependent(t *testing.T) {
	segs := []LithSegment{
		{ID: 2, From: 50, To: 100, Code: "ORE"},
		{ID: 1, From: 0, To: 50, Code: "WASTE"},
	}
	got := PickLithSegment(25, 75, segs)
	if got.Code != "WASTE" || !got.Tie {
		t.Errorf("逆序入参时应仍取浅段 WASTE 并标冲突，实得 %+v", got)
	}
}
