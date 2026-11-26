package survey

import (
	"strings"
	"testing"
)

// TestPeriodPattern 期次格式。sur_quantity 有 CHECK 约束（^[0-9]{4}-(0[1-9]|1[0-2])$），
// 提前判能给出比 23514 更好的提示，而不是让整批 500。
func TestPeriodPattern(t *testing.T) {
	good := []string{"2026-09", "2026-12", "2026-01"}
	for _, p := range good {
		if err := periodPattern(p); err != nil {
			t.Errorf("%q 应合法，实得 %v", p, err)
		}
	}
	bad := []string{"", "2026-9", "2026/09", "202609", "26-09"}
	for _, p := range bad {
		if err := periodPattern(p); err == nil {
			t.Errorf("%q 应被拒绝", p)
		}
	}
}

// TestTrimF 数值展示去掉无意义的尾随 0，但保留整数位。
func TestTrimF(t *testing.T) {
	cases := []struct {
		in   float64
		prec int
		want string
	}{
		{0.5, 3, "0.5"},
		{1.87, 3, "1.87"},
		{2, 3, "2"},
		{0, 3, "0"},
		{-0.0001, 3, "0"},
		{3.2, 2, "3.2"},
	}
	for _, c := range cases {
		if got := trimF(c.in, c.prec); got != c.want {
			t.Errorf("trimF(%v,%d)=%q，期望 %q", c.in, c.prec, got, c.want)
		}
	}
}

// TestReasonOfExit 从 check_meta 快照还原判定依据。
//
// 这条文案会直接显示在 PG-62 的出口清单里。只给"假出口"三个字，用户不知道
// 是距离偏了还是角度偏了，也就不知道该补中线还是重画断面。
func TestReasonOfExit(t *testing.T) {
	d, a := 1.87, 0.9
	v := ExitView{Distance: &d, AngleDeg: &a, IsFalseExit: true}
	got := reasonOfExit(v)
	for _, want := range []string{"1.87", "0.9", "没有相邻"} {
		if !strings.Contains(got, want) {
			t.Errorf("原因里应包含 %q，实得：%s", want, got)
		}
	}

	v2 := ExitView{Distance: &d, AngleDeg: &a, NeighborRef: "section:S-07"}
	got2 := reasonOfExit(v2)
	if !strings.Contains(got2, "断面 S-07") {
		t.Errorf("有邻居时应点明是哪条断面，实得：%s", got2)
	}
}

// TestNeighborKindName 邻居类型的中文名。
func TestNeighborKindName(t *testing.T) {
	if got := neighborKindName("section"); got != "断面" {
		t.Errorf("section 应为「断面」，实得 %q", got)
	}
	if got := neighborKindName("shaft"); got != "井筒" {
		t.Errorf("shaft 应为「井筒」，实得 %q", got)
	}
	if got := neighborKindName("unknown"); got != "对象" {
		t.Errorf("未知类型应回落到「对象」，实得 %q", got)
	}
}

// TestToStrings id 列表转字符串（幂等键与日志用）。
func TestToStrings(t *testing.T) {
	got := toStrings([]int64{3, 1, 2})
	if strings.Join(got, ",") != "3,1,2" {
		t.Errorf("顺序应保持，实得 %v", got)
	}
	if len(toStrings(nil)) != 0 {
		t.Error("空切片应返回空")
	}
}

// TestClipRejectsSelfOverlap 交叠实体列表包含自身时必须拒绝。
//
// 允许的话会走到 CG_3DDifference(x, x)，算出 0 体积，然后报 70011
// "交叠实体把目标整个吃掉"——用户看到的错误与他的真实操作（选错了 id）
// 完全对不上。
func TestClipRejectsSelfOverlap(t *testing.T) {
	// 这个校验在 ClipJunction 里，且在任何 DB 访问之前，所以可以脱离
	// 数据库直接测：svc.repo 为 nil 也能跑到那个 return。
	svc := &Service{}
	_, err := svc.ClipJunction(nil, 1, 1, ClipRequest{
		TargetSolidID: 5, OverlapSolidIDs: []int64{5},
	})
	if err == nil {
		t.Fatal("自交叠应被拒绝")
	}
	if !strings.Contains(err.Error(), "不能包含目标实体自身") {
		t.Errorf("提示应点明选了自身，实得：%v", err)
	}
}

// TestClipRejectsBadPeriod 期次格式非法时在提交阶段就拒绝。
func TestClipRejectsBadPeriod(t *testing.T) {
	svc := &Service{}
	_, err := svc.ClipJunction(nil, 1, 1, ClipRequest{
		TargetSolidID: 5, OverlapSolidIDs: []int64{6}, PeriodName: "2026-9",
	})
	if err == nil {
		t.Fatal("非法期次应被拒绝")
	}
	if !strings.Contains(err.Error(), "YYYY-MM") {
		t.Errorf("提示应给出正确格式，实得：%v", err)
	}
}

// TestClipRejectsTooManyOverlaps 一次裁剪的交叠实体数量上限。
func TestClipRejectsTooManyOverlaps(t *testing.T) {
	svc := &Service{}
	ids := make([]int64, 0, maxOverlapSolids+1)
	for i := 1; i <= maxOverlapSolids+1; i++ {
		ids = append(ids, int64(i+100))
	}
	_, err := svc.ClipJunction(nil, 1, 1, ClipRequest{
		TargetSolidID: 5, OverlapSolidIDs: ids,
	})
	if err == nil {
		t.Fatal("超过上限应被拒绝")
	}
	if !strings.Contains(err.Error(), "最多裁剪") {
		t.Errorf("提示应给出上限，实得：%v", err)
	}
}
