package survey

import (
	"encoding/json"
	"testing"
)

// params 里的点列必须能原样读回来。
//
// 这条护栏针对的是一个特别隐蔽的失败：json.Marshal 把 [][2]float64 写成
// [[1,2],[3,4]]，而 json.Unmarshal 到 map[string]any 时每层都是 []any，
// 类型断言写成 [][2]float64 会静默失败 → 返回 nil → 界面显示"无点列"。
// 不报错、不 panic，只是图不画了，很难查。
func TestLocalPointsRoundTrip(t *testing.T) {
	src := [][2]float64{{-2, 0}, {2, 0}, {2, 1.5}, {0, 2.8333}, {-2, 1.5}, {-2, 0}}
	enc := encodeLocalPoints(src)
	m := map[string]any{"localPoints": enc, "width": 4.0}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	got := pointsOfParams(decodeParams(raw))
	if len(got) != len(src) {
		t.Fatalf("点列长度 = %d，期望 %d（类型断言失败会静默返回 nil）", len(got), len(src))
	}
	for i := range src {
		if got[i] != src[i] {
			t.Errorf("第 %d 点 = %v，期望 %v", i, got[i], src[i])
		}
	}
}

// 老数据（没有 localPoints 键）必须返回 nil，而不是空切片。
// nil 才能让 PointsAvailable=false 生效；空切片会被当成"有 0 个点"。
func TestPointsOfParamsMissing(t *testing.T) {
	for _, m := range []map[string]any{
		{},
		{"width": 4.0, "height": 3.0},
		{"localPoints": "不是数组"},
		{"localPoints": []any{[]any{1.0}}}, // 缺 V
		{"localPoints": []any{[]any{1.0, 2.0}, []any{3.0, 4.0}}}, // 不足 3 点
	} {
		if got := pointsOfParams(m); got != nil {
			t.Errorf("params=%v 应返回 nil，实际 %v", m, got)
		}
	}
}

// 中心偏移的平移必须是"整体沿 V 平移"，U 一个都不能动。
// 写成误把 V 当 U 修的话，断面会左右横移而不是上下移——面积仍对，位置全错。
func TestShiftPointsVOnlyMovesV(t *testing.T) {
	src := [][2]float64{{-2, 0}, {2, 0}, {0, 3}}
	got := shiftPointsV(src, -1)
	for i := range src {
		if got[i][0] != src[i][0] {
			t.Errorf("第 %d 点 U 被改动：%v → %v", i, src[i][0], got[i][0])
		}
		if got[i][1] != src[i][1]-1 {
			t.Errorf("第 %d 点 V = %v，期望 %v", i, got[i][1], src[i][1]-1)
		}
	}
	// 入参不能被改动（同一份点列后面还要用于面积对比）。
	if src[2][1] != 3 {
		t.Errorf("shiftPointsV 改动了入参：%v", src)
	}
}

// 断面类型为空时保留原值，而不是改回默认值。
//
// 这条容易被写成"空串 → NormalizeSectionType 返回 rect"，后果是：用户只改
// 中心偏移、没传 sectionType，一次保存就把三心拱悄悄改成了矩形。
func TestNormalizeOrKeep(t *testing.T) {
	if got, err := normalizeOrKeep("", "three_center_arch"); err != nil || got != "three_center_arch" {
		t.Errorf("空串应保留原值，got=%q err=%v", got, err)
	}
	if got, err := normalizeOrKeep("arch_regular", "rect"); err != nil || got != "arc_arch" {
		t.Errorf("别名应归一成 arc_arch，got=%q err=%v", got, err)
	}
	if _, err := normalizeOrKeep("banana", "rect"); err == nil {
		t.Errorf("非法类型应报错")
	}
}
