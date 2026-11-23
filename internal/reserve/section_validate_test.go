package reserve

import (
	"errors"
	"strings"
	"testing"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// ===== 夹具 =====

// mustBizErr 断言返回的是业务错误并取出码。
func mustBizErr(t *testing.T, err error, wantCode int, wantMsg ...string) *errs.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("期望报错（码 %d），实际通过", wantCode)
	}
	var e *errs.Error
	if !errors.As(err, &e) {
		t.Fatalf("不是业务错误（%T）：%v", err, err)
	}
	if wantCode != 0 && e.Code != wantCode {
		t.Errorf("错误码 %d，期望 %d（%s）", e.Code, wantCode, e.Msg)
	}
	for _, w := range wantMsg {
		if !strings.Contains(e.Msg, w) {
			t.Errorf("错误信息缺少 %q：%s", w, e.Msg)
		}
	}
	return e
}

func validSeriesInput() SectionSeriesCreateInput {
	return SectionSeriesCreateInput{
		ProjectID: 7, Name: "0 号线系", DirectionMode: SectionDirectionAzimuth,
		Azimuth: 90, Spacing: 50, StartStation: 0, EndStation: 1500,
		DatasetVersionID: 42,
	}
}

func validPolygonsInput() SectionPolygonsInput {
	return SectionPolygonsInput{
		Version: 1,
		Polygons: []SectionPolygonInput{{
			PolygonNo: "P1", Kind: "ore",
			Coordinates: [][2]float64{{0, 1200}, {42.5, 1202.1}, {61, 1210.4}, {0, 1205.2}},
		}},
	}
}

// ===== 系列校验（API-110）=====

func TestValidateSectionSeries_OK(t *testing.T) {
	in := validSeriesInput()
	n, err := ValidateSectionSeries(&in)
	if err != nil {
		t.Fatalf("合法请求被拦：%v", err)
	}
	// 0~1500、间距 50 → 31 条（含 0 与 1500 两个端点）
	if n != 31 {
		t.Errorf("断面条数 = %d，期望 31", n)
	}
}

// TestSectionCountFloatPrecision 端点必须算进"最后一条"。
//
// 0~1500 间距 50 时 1500/50 在 double 里是 30.000000000000004 还是 29.999999999999996
// 取决于除法结果，不做容差会漏掉或多出一条。这里用 0~0.3 间距 0.1
// （0.3/0.1 = 2.9999999999999996）做硬断言：必须得到 4 条（0/0.1/0.2/0.3）。
func TestSectionCountFloatPrecision(t *testing.T) {
	cases := []struct {
		start, end, spacing float64
		want                int
	}{
		{0, 1500, 50, 31},
		{0, 0.3, 0.1, 4},
		{0, 1000, 100, 11},
		{0, 99, 50, 2},
		{-100, 100, 50, 5},
		{50, 100, 25, 3},
	}
	for _, c := range cases {
		if got := sectionCountOf(c.start, c.end, c.spacing); got != c.want {
			t.Errorf("sectionCountOf(%v,%v,%v) = %d，期望 %d",
				c.start, c.end, c.spacing, got, c.want)
		}
	}
}

// TestValidateSectionSeries_TooFew 断面数 < 2 → 50011。
func TestValidateSectionSeries_TooFew(t *testing.T) {
	in := validSeriesInput()
	in.EndStation = 10
	_, err := ValidateSectionSeries(&in)
	mustBizErr(t, err, errs.CodeSectionTooFew, "至少需要 2 条", "间距")
}

// TestValidateSectionSeries_TooMany 断面数超上限 → 参数错误，且提示单位可能填错。
func TestValidateSectionSeries_TooMany(t *testing.T) {
	in := validSeriesInput()
	in.EndStation = 30000
	_, err := ValidateSectionSeries(&in)
	mustBizErr(t, err, errs.CodeBadParam, "超过单次上限", "单位是不是米")
}

func TestValidateSectionSeries_InvalidFields(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*SectionSeriesCreateInput)
		msg  string
	}{
		{"项目为空", func(s *SectionSeriesCreateInput) { s.ProjectID = 0 }, "projectId"},
		{"名称为空", func(s *SectionSeriesCreateInput) { s.Name = "  " }, "名称"},
		{"定位方式非法", func(s *SectionSeriesCreateInput) { s.DirectionMode = "random" }, "explore_line"},
		{"方位角越界", func(s *SectionSeriesCreateInput) { s.Azimuth = 360 }, "方位角"},
		{"方位角为负", func(s *SectionSeriesCreateInput) { s.Azimuth = -1 }, "方位角"},
		{"间距为0", func(s *SectionSeriesCreateInput) { s.Spacing = 0 }, "间距"},
		{"端点倒挂", func(s *SectionSeriesCreateInput) { s.EndStation = -10 }, "终止桩号"},
		{"缺版本", func(s *SectionSeriesCreateInput) { s.DatasetVersionID = 0 }, "数据集版本"},
	}
	for _, c := range cases {
		in := validSeriesInput()
		c.mut(&in)
		_, err := ValidateSectionSeries(&in)
		if err == nil {
			t.Errorf("%s：应报错", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s：错误信息缺少 %q：%v", c.name, c.msg, err)
		}
	}
}

// TestValidateSectionSeries_CutThicknessDefault 切图厚度 0 → 落到默认 3 m。
//
// 设计与 DDL 冲突（设计说 ≥0 默认 0，ck_series_cut 要求 >0），
// 这里按 DDL 走并断言"静默取默认值"这件事真的发生了——
// 否则用户传 0 会在写库时撞 23514，报错还看不懂。
func TestValidateSectionSeries_CutThicknessDefault(t *testing.T) {
	in := validSeriesInput()
	in.CutThickness = 0
	if _, err := ValidateSectionSeries(&in); err != nil {
		t.Fatalf("切图厚度 0 应被接受并取默认值：%v", err)
	}
	if in.CutThickness != DefaultCutThickness {
		t.Errorf("切图厚度 = %v，期望 %v", in.CutThickness, DefaultCutThickness)
	}
}

// TestValidateSectionSeries_DefaultDirection 不填定位方式时按方位等间距。
func TestValidateSectionSeries_DefaultDirection(t *testing.T) {
	in := validSeriesInput()
	in.DirectionMode = ""
	if _, err := ValidateSectionSeries(&in); err != nil {
		t.Fatalf("默认定位方式不应报错：%v", err)
	}
	if in.DirectionMode != SectionDirectionAzimuth {
		t.Errorf("默认定位方式 = %q，期望 %q", in.DirectionMode, SectionDirectionAzimuth)
	}
}

// ===== 轮廓校验（API-112）=====

func TestValidateSectionPolygons_OK(t *testing.T) {
	in := validPolygonsInput()
	if err := ValidateSectionPolygons(&in); err != nil {
		t.Fatalf("合法轮廓被拦：%v", err)
	}
	if len(in.Polygons[0].Coordinates) != 4 {
		t.Errorf("顶点数 = %d，期望 4", len(in.Polygons[0].Coordinates))
	}
}

// TestValidateSectionPolygons_NotClosed 顶点不足 → 50004（未闭合）。
func TestValidateSectionPolygons_NotClosed(t *testing.T) {
	in := validPolygonsInput()
	// 只有两个不同点（往返重复点会被去重掉，仍是 2 个）
	in.Polygons[0].Coordinates = [][2]float64{{0, 0}, {10, 0}}
	err := ValidateSectionPolygons(&in)
	mustBizErr(t, err, errs.CodeSectionOpen, "至少需要 3 个点")

	// 来回折返的"零宽"轮廓：去重后只剩 2 个点，同样是未闭合
	in = validPolygonsInput()
	in.Polygons[0].Coordinates = [][2]float64{{0, 0}, {10, 0}, {0, 0}}
	mustBizErr(t, ValidateSectionPolygons(&in), errs.CodeSectionOpen, "至少需要 3 个点")
}

// TestValidateSectionPolygons_Collinear 三点共线 → 面积 0 → 50007。
func TestValidateSectionPolygons_Collinear(t *testing.T) {
	in := validPolygonsInput()
	in.Polygons[0].Coordinates = [][2]float64{{0, 0}, {5, 5}, {10, 10}}
	err := ValidateSectionPolygons(&in)
	mustBizErr(t, err, errs.CodeSectionSelfInt, "面积为 0")
}

// TestValidateSectionPolygons_WasteNotLessThanOre C3：夹石面积必须严格小于矿体。
func TestValidateSectionPolygons_WasteNotLessThanOre(t *testing.T) {
	in := validPolygonsInput()
	in.Polygons = []SectionPolygonInput{
		{PolygonNo: "P1", Kind: "ore", Coordinates: square(0, 0, 10)},
		{PolygonNo: "P2", Kind: "waste", Coordinates: square(0, 0, 10)},
	}
	err := ValidateSectionPolygons(&in)
	mustBizErr(t, err, errs.CodeSectionSelfInt, "夹石总面积", "不小于矿体面积")
}

// TestValidateSectionPolygons_HoleNormalizedToOutline 设计的 hole 归一成 DDL 的 outline。
//
// API-112 写 kind ∈ ore/waste/hole，ck_polygon_kind 只允许 ore/waste/outline。
// 不归一就会在写库时撞 23514，而报错只给约束名。
func TestValidateSectionPolygons_HoleNormalizedToOutline(t *testing.T) {
	in := validPolygonsInput()
	in.Polygons = []SectionPolygonInput{
		{PolygonNo: "P1", Kind: "ore", Coordinates: square(0, 0, 10)},
		{PolygonNo: "P2", Kind: "hole", Coordinates: square(2, 2, 3)},
	}
	if err := ValidateSectionPolygons(&in); err != nil {
		t.Fatalf("hole 应被接受：%v", err)
	}
	if in.Polygons[1].Kind != PolygonKindOutline {
		t.Errorf("hole 未归一为 outline，得到 %q", in.Polygons[1].Kind)
	}
}

func TestValidateSectionPolygons_InvalidFields(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*SectionPolygonsInput)
		msg  string
		code int
	}{
		{"缺版本", func(s *SectionPolygonsInput) { s.Version = 0 }, "version", errs.CodeBadParam},
		{"编号重复", func(s *SectionPolygonsInput) {
			s.Polygons = append(s.Polygons, s.Polygons[0])
		}, "重复", errs.CodeBadParam},
		{"编号为空", func(s *SectionPolygonsInput) { s.Polygons[0].PolygonNo = "" }, "编号", errs.CodeBadParam},
		{"类型非法", func(s *SectionPolygonsInput) { s.Polygons[0].Kind = "orebody" }, "非法", errs.CodeBadParam},
	}
	for _, c := range cases {
		in := validPolygonsInput()
		c.mut(&in)
		err := ValidateSectionPolygons(&in)
		mustBizErr(t, err, c.code, c.msg)
	}
}

// TestValidateSectionPolygons_TooMany 超过 20 条轮廓被拒。
func TestValidateSectionPolygons_TooMany(t *testing.T) {
	in := SectionPolygonsInput{Version: 1}
	for i := 0; i < 21; i++ {
		in.Polygons = append(in.Polygons, SectionPolygonInput{
			PolygonNo: "P" + string(rune('A'+i)), Kind: "ore", Coordinates: square(float64(i), 0, 1),
		})
	}
	err := ValidateSectionPolygons(&in)
	mustBizErr(t, err, errs.CodeBadParam, "20")
}

// TestPolygonWKT 生成的 WKT 必须定点六位、自动闭合、Z=0。
func TestPolygonWKT(t *testing.T) {
	got := PolygonWKT([][2]float64{{0, 0}, {10, 0}, {12, 6}, {0, 6}})
	want := "POLYGON((0 0 0, 10 0 0, 12 6 0, 0 6 0, 0 0 0))"
	if got != want {
		t.Errorf("WKT 不符：\n得到 %s\n期望 %s", got, want)
	}

	// 已经是闭合的输入不重复补首点
	got = PolygonWKT([][2]float64{{0, 0}, {10, 0}, {0, 0}})
	want = "POLYGON((0 0 0, 10 0 0, 0 0 0))"
	if got != want {
		t.Errorf("闭合输入被重复补点：%s", got)
	}

	// 大坐标不能变科学计数法（GEOS 能解析，但面积交叉校验会被抖动放大）
	got = PolygonWKT([][2]float64{{1234567.891234, 0.000001}, {1234568, 1}, {1234567, 1}})
	if strings.Contains(got, "e+") || strings.Contains(got, "E+") {
		t.Errorf("WKT 出现科学计数法：%s", got)
	}
	if !strings.Contains(got, "1234567.891234") {
		t.Errorf("大坐标精度丢失：%s", got)
	}
}

// ===== 尖灭校验（API-113）=====

func TestValidateSectionTaper(t *testing.T) {
	base := func() SectionTaperInput {
		return SectionTaperInput{PolygonID: 3, TaperType: TaperTypePoint,
			TaperPoint: &[2]float64{10, 1200}, BasisType: TaperBasisHoleBoundary}
	}
	in := base()
	if err := ValidateSectionTaper(&in); err != nil {
		t.Fatalf("合法尖灭被拦：%v", err)
	}

	// 到点缺坐标
	in = base()
	in.TaperPoint = nil
	mustBizErr(t, ValidateSectionTaper(&in), errs.CodeBadParam, "尖灭点坐标")

	// 到线缺界线对象（设计：禁止随手画线）
	in = base()
	in.TaperType = TaperTypeLine
	in.TaperPoint = nil
	in.TaperObjectID = nil
	mustBizErr(t, ValidateSectionTaper(&in), errs.CodeBadParam, "taperObjectId", "不允许随手画")

	// 缺轮廓
	in = base()
	in.PolygonID = 0
	mustBizErr(t, ValidateSectionTaper(&in), errs.CodeBadParam, "polygonId")

	// 非法尖灭方式
	in = base()
	in.TaperType = "to_polygon"
	mustBizErr(t, ValidateSectionTaper(&in), errs.CodeBadParam, "to_point")

	// 依据留空 → 默认 manual
	in = base()
	in.BasisType = ""
	if err := ValidateSectionTaper(&in); err != nil {
		t.Fatalf("依据留空应取默认：%v", err)
	}
	if in.BasisType != TaperBasisManual {
		t.Errorf("默认依据 = %q，期望 %q", in.BasisType, TaperBasisManual)
	}

	// 尖灭后面积为负
	in = base()
	neg := -1.0
	in.AreaAfter = &neg
	mustBizErr(t, ValidateSectionTaper(&in), errs.CodeBadParam, "不能为负")
}

// ===== 外推校验（API-114）=====

func TestValidateSectionExtrap(t *testing.T) {
	d := 20.0
	ok := SectionExtrapInput{ExtrapType: ExtrapTypeDistance, Distance: &d}
	if err := ValidateSectionExtrap(&ok, 100); err != nil {
		t.Fatalf("合法外推被拦：%v", err)
	}

	// 距离缺失
	mustBizErr(t, ValidateSectionExtrap(&SectionExtrapInput{ExtrapType: ExtrapTypeDistance}, 100),
		errs.CodeBadParam, "外推距离")

	// 超过上限 → 50005
	big := 150.0
	mustBizErr(t, ValidateSectionExtrap(&SectionExtrapInput{ExtrapType: ExtrapTypeDistance, Distance: &big}, 100),
		errs.CodeExtrapOver, "超过上限", "理由")

	// 上限为 0 表示不校验
	if err := ValidateSectionExtrap(&SectionExtrapInput{ExtrapType: ExtrapTypeDistance, Distance: &big}, 0); err != nil {
		t.Errorf("上限未知时不应拦截：%v", err)
	}

	// 面积缩放超 3 倍
	ratio := 3.5
	mustBizErr(t, ValidateSectionExtrap(&SectionExtrapInput{ExtrapType: ExtrapTypeScaleArea, ScaleRatio: &ratio}, 0),
		errs.CodeBadParam, "缩放比例", "3")

	// 方位倾角缺一
	az := 90.0
	mustBizErr(t, ValidateSectionExtrap(&SectionExtrapInput{ExtrapType: ExtrapTypeAzimuthDip, Azimuth: &az}, 0),
		errs.CodeBadParam, "azimuth", "dip")

	// 非法类型
	mustBizErr(t, ValidateSectionExtrap(&SectionExtrapInput{ExtrapType: "extend"}, 0),
		errs.CodeBadParam, "scale_area")
}

// ===== 断面法计算校验（API-115）=====

func validSectionCalcInput() SectionCalcInput {
	return SectionCalcInput{
		SeriesID: 12, FormulaPolicy: calc.PolicyAuto,
		DatasetVersionID: 42, CutoffSchemeID: 6, UnitFactorID: 17,
		GradePolicy: GradePolicyBlockAvg,
	}
}

func TestValidateSectionCalc_OK(t *testing.T) {
	in := validSectionCalcInput()
	if err := ValidateSectionCalc(&in); err != nil {
		t.Fatalf("合法请求被拦：%v", err)
	}
}

// TestValidateSectionCalc_OverrideNeedsReason 50026：人工覆盖公式必须写理由。
//
// 把锥形改成楔形会让总量瞬间大 33%，而报告上只显示"楔形 N 段"。
// 没有理由，审计时分不清是"有沿脉工程证实"还是"下拉框点错"。
func TestValidateSectionCalc_OverrideNeedsReason(t *testing.T) {
	in := validSectionCalcInput()
	in.FormulaPolicy = calc.FormulaWedge
	in.OverrideReason = "间距太短"
	mustBizErr(t, ValidateSectionCalc(&in), errs.CodeFormulaNoReason, "不少于 10 字", "公式")

	in.OverrideReason = "该尖灭端有沿脉坑道证实为面状尖灭"
	if err := ValidateSectionCalc(&in); err != nil {
		t.Errorf("理由足够长时应通过：%v", err)
	}

	// auto 不需要理由
	in = validSectionCalcInput()
	in.OverrideReason = ""
	if err := ValidateSectionCalc(&in); err != nil {
		t.Errorf("auto 不需要理由：%v", err)
	}
}

func TestValidateSectionCalc_InvalidFields(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*SectionCalcInput)
		msg  string
		code int
	}{
		{"缺系列", func(s *SectionCalcInput) { s.SeriesID = 0 }, "seriesId", errs.CodeBadParam},
		{"策略非法", func(s *SectionCalcInput) { s.FormulaPolicy = "average" }, "公式策略", errs.CodeBadParam},
		{"品位口径非法", func(s *SectionCalcInput) { s.GradePolicy = "guess" }, "品位口径", errs.CodeBadParam},
		{"缺版本", func(s *SectionCalcInput) { s.DatasetVersionID = 0 }, "数据集版本", errs.CodeBadParam},
		{"缺指标", func(s *SectionCalcInput) { s.CutoffSchemeID = 0 }, "工业指标", errs.CodeBadParam},
		{"手工体重缺失", func(s *SectionCalcInput) { s.DensityMode = "manual" }, "densityValue", errs.CodeGeomBad},
	}
	for _, c := range cases {
		in := validSectionCalcInput()
		c.mut(&in)
		mustBizErr(t, ValidateSectionCalc(&in), c.code, c.msg)
	}
}

// TestValidateSectionCalc_DefaultPolicies 缺省值必须落到 auto / block_avg。
func TestValidateSectionCalc_DefaultPolicies(t *testing.T) {
	in := validSectionCalcInput()
	in.FormulaPolicy = ""
	in.GradePolicy = ""
	if err := ValidateSectionCalc(&in); err != nil {
		t.Fatalf("缺省值不应报错：%v", err)
	}
	if in.FormulaPolicy != calc.PolicyAuto {
		t.Errorf("默认公式策略 = %q，期望 auto", in.FormulaPolicy)
	}
	if in.GradePolicy != GradePolicyBlockAvg {
		t.Errorf("默认品位口径 = %q，期望 %q", in.GradePolicy, GradePolicyBlockAvg)
	}
}

// TestValidateSectionCalc_SubSegments 分段数据的形状校验。
func TestValidateSectionCalc_SubSegments(t *testing.T) {
	in := validSectionCalcInput()
	in.SubSegments = []SectionSubSegmentInput{{FromSectionNo: "0线", ToSectionNo: "1线"}}
	mustBizErr(t, ValidateSectionCalc(&in), errs.CodeBadParam, "没有任何分段")

	in = validSectionCalcInput()
	in.SubSegments = []SectionSubSegmentInput{{
		FromSectionNo: "0线", ToSectionNo: "1线",
		Items: []SectionSubSegmentItem{{Area1: 100, Area2: 100, Distance: 0}},
	}}
	mustBizErr(t, ValidateSectionCalc(&in), errs.CodeBadParam, "距离必须大于 0")
}

// ===== 对比校验（API-117/118）=====

func TestValidateCompareCreate(t *testing.T) {
	ok := CompareCreateInput{ProjectID: 7, BlockChainID: 55, SectionCalcID: 12}
	if err := ValidateCompareCreate(&ok); err != nil {
		t.Fatalf("合法请求被拦：%v", err)
	}
	for _, c := range []struct {
		name string
		mut  func(*CompareCreateInput)
		msg  string
	}{
		{"缺项目", func(s *CompareCreateInput) { s.ProjectID = 0 }, "projectId"},
		{"缺块段链", func(s *CompareCreateInput) { s.BlockChainID = 0 }, "blockChainId"},
		{"缺断面结果", func(s *CompareCreateInput) { s.SectionCalcID = 0 }, "sectionCalcId"},
	} {
		in := ok
		c.mut(&in)
		mustBizErr(t, ValidateCompareCreate(&in), errs.CodeBadParam, c.msg)
	}
}

func TestValidateCompareNote(t *testing.T) {
	if err := ValidateCompareNote(&CompareNoteInput{Version: 1, DiffNote: "x"}); err != nil {
		t.Fatalf("合法说明被拦：%v", err)
	}
	mustBizErr(t, ValidateCompareNote(&CompareNoteInput{}), errs.CodeBadParam, "version")
}
