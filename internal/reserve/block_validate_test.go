package reserve

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// ===== 划分校验 =====

// square 造一个以 (e,n) 为左下角、边长 s 的正方形顶点数组。
func square(e, n, s float64) [][2]float64 {
	return [][2]float64{{e, n}, {e + s, n}, {e + s, n + s}, {e, n + s}}
}

// validDivideInput 一个"必定合法"的划分请求，测试里按需改字段。
func validDivideInput() BlockDivideInput {
	return BlockDivideInput{
		ProjectID:       7,
		SourceMode:      BlockSourceManual,
		ReserveCategory: CategoryMeasured,
		OreDip:          30,
		Blocks: []BlockShapeInput{
			{BlockNo: "B-1", Coordinates: square(0, 0, 10), SegmentID: 3, HoleCount: 2},
		},
	}
}

func TestValidateBlockDivide_OK(t *testing.T) {
	in := validDivideInput()
	if e := ValidateBlockDivide(in); e != nil {
		t.Fatalf("合法请求被拦：%v", e.Msg)
	}
}

// TestValidateBlockDivide_RejectsUnsupportedModes 锁住"不假装支持"的边界。
//
// tin（三角网）要曲面/图形模块，auto_line（按勘探线）要剖分算法，
// 两者本期都没做。这里断言它们被明确拒绝、且错误信息里给了替代做法
// ——不能是"参数非法"这种让人猜的提示。
func TestValidateBlockDivide_RejectsUnsupportedModes(t *testing.T) {
	for _, mode := range []string{BlockSourceTIN, BlockSourceAutoLine} {
		in := validDivideInput()
		in.SourceMode = mode
		e := ValidateBlockDivide(in)
		if e == nil {
			t.Fatalf("sourceMode=%s 应该被拒绝", mode)
		}
		if e.Code != errs.CodeGeomBad {
			t.Errorf("sourceMode=%s 的错误码是 %d，期望 %d", mode, e.Code, errs.CodeGeomBad)
		}
		if !strings.Contains(e.Msg, "手工") {
			t.Errorf("sourceMode=%s 的提示没给替代做法：%s", mode, e.Msg)
		}
	}
}

func TestValidateBlockDivide_BadModes(t *testing.T) {
	cases := []struct {
		name  string
		mode  string
		code  int
		match string
	}{
		{"空", "", errs.CodeBadParam, "划分方式"},
		{"未知值", "by-hand", errs.CodeBadParam, "非法"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := validDivideInput()
			in.SourceMode = c.mode
			e := ValidateBlockDivide(in)
			if e == nil || e.Code != c.code {
				t.Fatalf("期望码 %d，实际 %v", c.code, e)
			}
			if !strings.Contains(e.Msg, c.match) {
				t.Errorf("提示 %q 不含 %q", e.Msg, c.match)
			}
		})
	}
}

func TestValidateBlockDivide_BatchLimits(t *testing.T) {
	// 0 个块段
	in := validDivideInput()
	in.Blocks = nil
	if e := ValidateBlockDivide(in); e == nil || e.Code != errs.CodeBadParam {
		t.Fatalf("0 个块段应报参数错，实际 %v", e)
	}

	// 2001 个块段
	in = validDivideInput()
	in.Blocks = make([]BlockShapeInput, 2001)
	for i := range in.Blocks {
		in.Blocks[i] = BlockShapeInput{
			BlockNo:     "B-" + strings.Repeat("1", 1) + string(rune('A'+i%26)),
			Coordinates: square(float64(i), 0, 1),
		}
	}
	// 块段号会重复，但数量检查在去重之前——这正是要验证的（先拦大请求，不做 2000 次形状校验）
	if e := ValidateBlockDivide(in); e == nil || !strings.Contains(e.Msg, "2000") {
		t.Fatalf("2001 个块段应先报数量超限，实际 %v", e)
	}
}

// TestValidateBlockDivide_ShapeErrors 覆盖单块形状的每一类拦截。
func TestValidateBlockDivide_ShapeErrors(t *testing.T) {
	cases := []struct {
		name  string
		mut   func(*BlockShapeInput)
		code  int
		match string
	}{
		{"无块段号", func(b *BlockShapeInput) { b.BlockNo = "  " }, errs.CodeBadParam, "缺少块段号"},
		{"号过长", func(b *BlockShapeInput) { b.BlockNo = strings.Repeat("块", 65) }, errs.CodeBadParam, "64"},
		{"只有2点", func(b *BlockShapeInput) {
			b.Coordinates = [][2]float64{{0, 0}, {1, 1}}
		}, errs.CodeSegOpen, "至少需要 3 个"},
		{"3点但首尾重合", func(b *BlockShapeInput) {
			b.Coordinates = [][2]float64{{0, 0}, {1, 1}, {0, 0}}
		}, errs.CodeSegOpen, "构成不了面"},
		{"坐标含 NaN", func(b *BlockShapeInput) {
			b.Coordinates = [][2]float64{{0, 0}, {math.NaN(), 1}, {1, 1}}
		}, errs.CodeGeomBad, "有限数值"},
		{"坐标含 Inf", func(b *BlockShapeInput) {
			b.Coordinates = [][2]float64{{0, 0}, {math.Inf(1), 1}, {1, 1}}
		}, errs.CodeGeomBad, "有限数值"},
		{"类别为空", func(b *BlockShapeInput) { b.ReserveCategory = "" }, errs.CodeCategoryEmpty, "储量类别"},
		{"类别非法", func(b *BlockShapeInput) { b.ReserveCategory = "proven" }, errs.CodeCategoryEmpty, "非法"},
		{"工程数为负", func(b *BlockShapeInput) { b.HoleCount = -1 }, errs.CodeBadParam, "不能为负"},
		{"倾角 90", func(b *BlockShapeInput) { b.OreDip = 90 }, errs.CodeGeomBad, "倾角"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := validDivideInput()
			// 批次默认值清掉，确保"类别为空"这一例真的走到单块判定
			if c.name == "类别为空" {
				in.ReserveCategory = ""
			}
			c.mut(&in.Blocks[0])
			e := ValidateBlockDivide(in)
			if e == nil {
				t.Fatalf("应该被拦下")
			}
			if e.Code != c.code {
				t.Errorf("错误码 %d，期望 %d（%s）", e.Code, c.code, e.Msg)
			}
			if !strings.Contains(e.Msg, c.match) {
				t.Errorf("提示 %q 不含 %q", e.Msg, c.match)
			}
		})
	}
}

// TestValidateBlockDivide_CategoryInheritsBatch 单块没填类别时继承批次默认值。
func TestValidateBlockDivide_CategoryInheritsBatch(t *testing.T) {
	in := validDivideInput()
	in.ReserveCategory = CategoryInferred
	in.Blocks[0].ReserveCategory = ""
	if e := ValidateBlockDivide(in); e != nil {
		t.Fatalf("应继承批次类别，实际被拦：%s", e.Msg)
	}
}

// TestValidateBlockDivide_DuplicateNoInBatch 批内撞号必须拦——否则唯一索引报的是
// 数据库层的 23505，前端只能看到"内部错误"。
func TestValidateBlockDivide_DuplicateNoInBatch(t *testing.T) {
	in := validDivideInput()
	in.Blocks = append(in.Blocks, BlockShapeInput{
		BlockNo: " B-1 ", Coordinates: square(20, 0, 10), ReserveCategory: CategoryMeasured,
	})
	e := ValidateBlockDivide(in)
	if e == nil || e.Code != errs.CodeCodeDup {
		t.Fatalf("批内撞号应报 %d，实际 %v", errs.CodeCodeDup, e)
	}
	if !strings.Contains(e.Msg, "B-1") {
		t.Errorf("提示应点名冲突的块段号：%s", e.Msg)
	}
}

func TestValidateBlockDivide_BadDipAndArea(t *testing.T) {
	in := validDivideInput()
	in.OreDip = 90
	if e := ValidateBlockDivide(in); e == nil || e.Code != errs.CodeGeomBad {
		t.Fatalf("批次倾角 90 应报几何错，实际 %v", e)
	}
	in = validDivideInput()
	in.TargetArea = -1
	if e := ValidateBlockDivide(in); e == nil || e.Code != errs.CodeBadParam {
		t.Fatalf("负目标面积应报参数错，实际 %v", e)
	}
}

// ===== 计算校验 =====

func validCalcInput() BlockCalcInput {
	return BlockCalcInput{
		ProjectID:        7,
		BlockIDs:         []int64{1, 2},
		DatasetVersionID: 11,
		CutoffSchemeID:   13,
		ThicknessType:    "vertical",
		ProjectionType:   "horizontal",
		DensityMode:      "sample",
		OreDip:           30,
	}
}

func TestValidateBlockCalc_OKFillsDefaults(t *testing.T) {
	in := validCalcInput()
	pair, e := ValidateBlockCalc(&in)
	if e != nil {
		t.Fatalf("合法请求被拦：%s", e.Msg)
	}
	if in.ThicknessSource != ThicknessSourceMeasuredAvg {
		t.Errorf("默认厚度来源应回写为 %s，实际 %q", ThicknessSourceMeasuredAvg, in.ThicknessSource)
	}
	if pair.AreaType != "horizontal" || pair.ThicknessType != "vertical" {
		t.Errorf("配对口径不对：%+v", pair)
	}
}

// TestValidateBlockCalc_DefaultLostByValue 锁住"必须传指针"的原因。
//
// 传值调用时，函数内回写的 ThicknessSource 会留在副本里，
// 调用方拿到的是空串——块段计算里空串等于"没记录口径"，报告追溯就断了。
func TestValidateBlockCalc_DefaultLostByValue(t *testing.T) {
	in := validCalcInput()
	// 故意构造一次传值调用，验证默认值确实丢了（这是上一个 bug 的回归钉子）
	func(v BlockCalcInput) { _, _ = ValidateBlockCalc(&v) }(in)
	if in.ThicknessSource == ThicknessSourceMeasuredAvg {
		t.Fatal("传值竟然把默认值带回来了？那这个测试的假设需要更新")
	}

	// 传指针 → 默认值回写
	if _, e := ValidateBlockCalc(&in); e != nil {
		t.Fatal(e.Msg)
	}
	if in.ThicknessSource != ThicknessSourceMeasuredAvg {
		t.Fatal("传指针必须把默认厚度来源回写给调用方")
	}
}

// TestValidateBlockCalc_PairingCheckedBeforeData 口径错优先于数据错。
//
// 配错面积与厚度时体积会错 30%~200% 却看不出来，所以它必须先被拦；
// 若先报"缺少项目"之类的数据错，用户改完数据再撞口径，白跑一趟。
func TestValidateBlockCalc_PairingCheckedBeforeData(t *testing.T) {
	in := validCalcInput()
	in.ProjectID = 0                 // 数据也错
	in.ProjectionType = "horizontal" //
	in.ThicknessType = "vertical"    // 这个配对了，先看数据错
	if _, e := ValidateBlockCalc(&in); e == nil || e.Code != errs.CodeBadParam {
		t.Fatalf("数据错应报参数错，实际 %v", e)
	}

	in = validCalcInput()
	in.ProjectionType = "vertical_long"
	in.ThicknessType = "vertical" // 同向配同向：体积会错
	_, e := ValidateBlockCalc(&in)
	if e == nil || e.Code != errs.CodeAreaThickBad {
		t.Fatalf("口径错应报 %d，实际 %v", errs.CodeAreaThickBad, e)
	}
}

func TestValidateBlockCalc_RequiredFields(t *testing.T) {
	cases := []struct {
		name  string
		mut   func(*BlockCalcInput)
		match string
	}{
		{"缺项目", func(in *BlockCalcInput) { in.ProjectID = 0 }, "项目"},
		{"缺块段", func(in *BlockCalcInput) { in.BlockIDs = nil }, "块段"},
		{"缺数据集版本", func(in *BlockCalcInput) { in.DatasetVersionID = 0 }, "数据集版本"},
		{"缺方案", func(in *BlockCalcInput) { in.CutoffSchemeID = 0 }, "圈矿方案"},
		{"缺口径", func(in *BlockCalcInput) { in.ThicknessType = "" }, "厚度口径"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := validCalcInput()
			c.mut(&in)
			if _, e := ValidateBlockCalc(&in); e == nil || !strings.Contains(e.Msg, c.match) {
				t.Fatalf("期望提示含 %q，实际 %v", c.match, e)
			}
		})
	}
}

func TestValidateBlockCalc_DipBoundary(t *testing.T) {
	// 0° → 水平厚度无穷大；90° → 垂直厚度无穷大；都必须硬拦
	for _, dip := range []float64{0, -5, 90, 91} {
		in := validCalcInput()
		in.OreDip = dip
		if _, e := ValidateBlockCalc(&in); e == nil || e.Code != errs.CodeGeomBad {
			t.Errorf("倾角 %v 应报几何错，实际 %v", dip, e)
		}
	}
}

func TestValidateBlockCalc_ThicknessSource(t *testing.T) {
	in := validCalcInput()
	in.ThicknessSource = "guessed"
	if _, e := ValidateBlockCalc(&in); e == nil || e.Code != errs.CodeBadParam {
		t.Fatalf("非法厚度来源应报参数错，实际 %v", e)
	}

	in = validCalcInput()
	in.ThicknessSource = ThicknessSourceManual // 没给 manualThickness
	if _, e := ValidateBlockCalc(&in); e == nil || !strings.Contains(e.Msg, "manualThickness") {
		t.Fatalf("手工来源缺厚度应被拦，实际 %v", e)
	}

	in = validCalcInput()
	in.ThicknessSource = ThicknessSourceManual
	in.ManualThickness = 3.5
	if _, e := ValidateBlockCalc(&in); e != nil {
		t.Fatalf("手工厚度 3.5 应通过，实际 %s", e.Msg)
	}

	in = validCalcInput()
	in.ManualThickness = -1 // 非手工来源下也不许负
	if _, e := ValidateBlockCalc(&in); e == nil {
		t.Fatal("负厚度应被拦")
	}
}

func TestValidateBlockCalc_Density(t *testing.T) {
	in := validCalcInput()
	in.DensityMode = "guess"
	if _, e := ValidateBlockCalc(&in); e == nil || e.Code != errs.CodeBadParam {
		t.Fatalf("非法体重方式应报参数错，实际 %v", e)
	}

	// 2700 是 kg/m³，填进 t/m³ 的字段会算出 2700 倍储量——这类必须拦
	for _, v := range []float64{0, 1, 2700, 5} {
		in = validCalcInput()
		in.DensityMode = "manual"
		in.DensityValue = v
		if _, e := ValidateBlockCalc(&in); e == nil || !strings.Contains(e.Msg, "1.0~5.0") {
			t.Errorf("手工体重 %v 应被拦，实际 %v", v, e)
		}
	}
	in = validCalcInput()
	in.DensityMode = "manual"
	in.DensityValue = 2.7
	if _, e := ValidateBlockCalc(&in); e != nil {
		t.Fatalf("2.7 t/m³ 应通过，实际 %s", e.Msg)
	}
}

// ===== WKT 组装 =====

func TestWKTFromCoords(t *testing.T) {
	// 不闭合的 4 点 → 自动补闭合点
	got, err := WKTFromCoords(square(0, 0, 10))
	if err != nil {
		t.Fatal(err)
	}
	want := "POLYGON((0.000000 0.000000, 10.000000 0.000000, 10.000000 10.000000, 0.000000 10.000000, 0.000000 0.000000))"
	if got != want {
		t.Errorf("WKT 不对：\n got=%s\nwant=%s", got, want)
	}

	// 已闭合的 5 点 → 不应出现两次重复首点
	closed := append(square(0, 0, 10), [2]float64{0, 0})
	got2, err := WKTFromCoords(closed)
	if err != nil {
		t.Fatal(err)
	}
	if got2 != want {
		t.Errorf("闭合点应被去掉后重补：%s", got2)
	}

	// 点数不足
	if _, err := WKTFromCoords([][2]float64{{0, 0}, {1, 1}}); err == nil {
		t.Error("2 个点应报错")
	}
	// 3 点但去重后不足（首尾重合 + 只有 3 项）
	if _, err := WKTFromCoords([][2]float64{{0, 0}, {1, 1}, {0, 0}}); err == nil {
		t.Error("去重后不足 3 点应报错")
	}
}

// TestWKTFromCoords_SixDecimals 坐标保留 6 位小数（设计 5.5）。
//
// 保留更多位会把 float64 尾数噪声写进库；更少位在 1:500 图上偏差可见。
func TestWKTFromCoords_SixDecimals(t *testing.T) {
	got, err := WKTFromCoords([][2]float64{{1.2345678, 2.3456789}, {10, 20}, {30.0000004, 40}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "1.234568 2.345679") {
		t.Errorf("六位小数舍入不对：%s", got)
	}
	if !strings.Contains(got, "30.000000 40.000000") {
		t.Errorf("整数应补足 6 位：%s", got)
	}
}

// ===== 块段号避让 =====

func TestUniqueBlockNo(t *testing.T) {
	taken := map[string]bool{"B-1": true, "B-1-2": true}
	if got := UniqueBlockNo("B-1", taken); got != "B-1-3" {
		t.Errorf("应跳到 B-1-3，实际 %s", got)
	}
	if got := UniqueBlockNo("B-9", taken); got != "B-9" {
		t.Errorf("未占用应原样返回，实际 %s", got)
	}
	// 空号 → 用前缀兜底
	if got := UniqueBlockNo("   ", map[string]bool{}); got != blockNoPrefix {
		t.Errorf("空号应回 %s，实际 %s", blockNoPrefix, got)
	}
	// 避让后必须写回集合，否则同一批次里连撞两次会给出同一个号
	taken2 := map[string]bool{}
	a := UniqueBlockNo("X", taken2)
	b := UniqueBlockNo("X", taken2)
	if a == b {
		t.Errorf("两次避让给了同一个号 %s", a)
	}
}

func TestBlockNoTaken(t *testing.T) {
	got := BlockNoTaken([]BlockView{{Block: Block{BlockNo: "A"}}, {Block: Block{BlockNo: "B"}}})
	if !got["A"] || !got["B"] || got["C"] {
		t.Errorf("集合不对：%v", got)
	}
	if len(BlockNoTaken(nil)) != 0 {
		t.Error("空输入应回空集合")
	}
}

// ===== 坐标文本解析（PG-43 粘贴框）=====

func TestParseCoordText(t *testing.T) {
	cases := []struct {
		name string
		in   string
		n    int
	}{
		{"逗号", "0,0\n10,0\n10,10", 3},
		{"空格", "0 0\n10 0\n10 10", 3},
		{"全角逗号", "0，0\n10，0\n10，10", 3},
		{"制表符", "0\t0\n10\t0\n10\t10", 3},
		{"带高程列", "0 0 100\n10 0 101\n10 10 102", 3},
		{"空行混排", "0,0\n\n10,0\n  \n10,10\n", 3},
		{"分号", "0;0\n10;0\n10;10", 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pts, err := ParseCoordText(c.in)
			if err != nil {
				t.Fatalf("解析失败：%v", err)
			}
			if len(pts) != c.n {
				t.Fatalf("点数 %d，期望 %d", len(pts), c.n)
			}
			// 首点必须是 (0,0)：顺序不能乱，否则画出来的多边形是歪的
			if pts[0][0] != 0 || pts[0][1] != 0 {
				t.Errorf("首点错了：%v", pts[0])
			}
		})
	}
}

func TestParseCoordText_Errors(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		match string
	}{
		{"点数不足", "0,0\n10,10", "不足 3 个"},
		{"只有一列", "0\n10\n20", "至少需要"},
		{"东坐标不是数", "a,0\n10,0\n10,10", "不是数字"},
		{"北坐标不是数", "0,b\n10,0\n10,10", "不是数字"},
		{"全空", "\n\n  \n", "不足 3 个"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ParseCoordText(c.in); err == nil || !strings.Contains(err.Error(), c.match) {
				t.Fatalf("期望错误含 %q，实际 %v", c.match, err)
			}
		})
	}
}

// ===== 错误码 → HTTP 状态 =====

// TestBlockErrCodesHTTPStatus 块段新增的 4 个错误码状态映射。
//
// 50031（计算链不可用）是 409：它表示"当前口径/数据版本已失效，请重算"，
// 不是参数错也不是服务器崩了，前端要按冲突处理（提示重新计算而不是报错弹窗）。
func TestBlockErrCodesHTTPStatus(t *testing.T) {
	cases := []struct {
		code   int
		status int
	}{
		{errs.CodeVolumePairBad, 400},
		{errs.CodeChainUnusable, 409},
		{errs.CodeSumMismatch, 500},
		{errs.CodeCategoryEmpty, 400},
	}
	for _, c := range cases {
		if got := errs.HTTPStatus(c.code); got != c.status {
			t.Errorf("码 %d 的 HTTP 状态是 %d，期望 %d", c.code, got, c.status)
		}
	}
}

// TestBlockErrCodesAreMapped 兜住"新增码忘了进 switch 就全变 500"。
func TestBlockErrCodesAreMapped(t *testing.T) {
	for _, code := range []int{errs.CodeVolumePairBad, errs.CodeChainUnusable, errs.CodeSumMismatch, errs.CodeCategoryEmpty} {
		if got := errs.HTTPStatus(code); got == 500 && code != errs.CodeSumMismatch {
			t.Errorf("码 %d 落到了默认 500，说明 HTTPStatus 里没登记", code)
		}
	}
}

// TestErrHelpers 顺手确认 errBadParam 的码是 400 段（别变成 500）。
func TestErrHelpers(t *testing.T) {
	e := errBadParam("x")
	if e == nil || e.Code != errs.CodeBadParam {
		t.Fatalf("errBadParam 应回 %d，实际 %v", errs.CodeBadParam, e)
	}
	var target *errs.Error
	if !errors.As(error(e), &target) {
		t.Fatal("errs.Error 应能被 errors.As 取出")
	}
}
