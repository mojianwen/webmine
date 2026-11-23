package reserve

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestNonNilJSON 锁定「空集合序列化成 []」这条协议契约。
//
// 这看起来是个琐碎的断言，但它对应一次真实事故：矿段列表为空时后端回
// {"items":null}，前端 `items.filter(...)` 直接抛 TypeError 整页崩。
// 空列表是新项目最常见的状态，必须当作正常结果处理。
func TestNonNilJSON(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want string
	}{
		{"nil切片", nonNil([]SegmentView(nil)), `[]`},
		{"空切片", nonNil([]SegmentView{}), `[]`},
		{"单元素", nonNil([]int{7}), `[7]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b, err := json.Marshal(c.in)
			if err != nil {
				t.Fatalf("序列化失败：%v", err)
			}
			if string(b) != c.want {
				t.Fatalf("期望 %s，实得 %s", c.want, string(b))
			}
		})
	}
}

// TestPageEmptyItemsIsArray 分页包络在零条数据时必须给 items:[]。
func TestPageEmptyItemsIsArray(t *testing.T) {
	p := &Page[SegmentView]{Items: nonNil([]SegmentView(nil)), Total: 0, Page: 1, Size: 50}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	if !strings.Contains(string(b), `"items":[]`) {
		t.Fatalf(`期望含 "items":[]，实得 %s`, string(b))
	}
}

// TestSegmentDetailEvidenceIsArray 详情页理由链为空时也必须是 []。
//
// 前端模板直接渲染 detail.evidence.length；给 null 会在打开详情时崩在渲染阶段，
// 比列表崩更难定位（问题出在弹窗里，不是页面本体）。
func TestSegmentDetailEvidenceIsArray(t *testing.T) {
	d := &SegmentDetail{Evidence: nonNil([]SegmentEvidenceRow(nil))}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	if !strings.Contains(string(b), `"evidence":[]`) {
		t.Fatalf(`期望含 "evidence":[]，实得 %s`, string(b))
	}
}

// TestPreviewResultSlicesAreArrays 预演结果的两个切片（perHole / warnings）必须是 []。
func TestPreviewResultSlicesAreArrays(t *testing.T) {
	r := &PreviewResult{PerHole: []PreviewHole{}, Warnings: []string{}}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	s := string(b)
	if !strings.Contains(s, `"perHole":[]`) || !strings.Contains(s, `"warnings":[]`) {
		t.Fatalf(`期望 perHole 与 warnings 都是 []，实得 %s`, s)
	}
}
