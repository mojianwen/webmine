package reserve

import (
	"math"
	"strings"
	"testing"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// f64 取指针（校验函数里大量可空字段）。
func f64(v float64) *float64 { return &v }

// boolp 取指针。
func boolp(v bool) *bool { return &v }

// baseScheme 一份能通过的方案（各用例只改一个字段）。
//
// 指标取 ALG-08 的设计算例：边界 1.0、工业 2.0、最小可采 1.0 m、最大夹石 1.0 m。
func baseScheme() CutoffSchemeCreate {
	return CutoffSchemeCreate{
		ProjectID:                 1,
		Code:                      "IND-2026",
		Name:                      "2026 年工业指标",
		ElementCode:               "Au",
		CutoffGrade:               1.0,
		IndustrialGrade:           f64(2.0),
		MinMinableThickness:       1.0,
		WastePartingThickness:     2.0,
		MaxInternalWasteThickness: 1.0,
		OreDip:                    30,
		ThicknessType:             "true",
		ProjectionType:            "horizontal",
		DensityMode:               "lith_avg",
	}
}

// errCode 取错误码（nil 返回 0）。
//
// 注意签名收的是 *errs.Error 而不是 error：ValidateXxx 返回的是「类型化 nil」，
// 塞进 error 接口后不等于 nil（Go 的老坑），直接判 err == nil 会漏判再吃一个空指针。
func errCode(err *errs.Error) int {
	if err == nil {
		return 0
	}
	return err.Code
}

// TestValidateCutoffSchemeCreate 指标组合（50020）与几何参数（50024）的判定。
//
// 每条用例都只改一个字段：一旦红了，看用例名就知道哪条规则退化了。
func TestValidateCutoffSchemeCreate(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*CutoffSchemeCreate)
		want int // 0 表示应当通过
	}{
		{name: "基准方案应通过", mut: func(*CutoffSchemeCreate) {}, want: 0},

		// ---- 50020 指标组合 ----
		{
			name: "边界品位高于工业品位",
			mut:  func(c *CutoffSchemeCreate) { c.CutoffGrade = 2.5 }, // 工业 2.0
			want: errs.CodeCutoffBad,
		},
		{
			name: "边界品位为负",
			mut:  func(c *CutoffSchemeCreate) { c.CutoffGrade = -0.1 },
			want: errs.CodeCutoffBad,
		},
		{
			name: "最小可采厚度为 0",
			mut:  func(c *CutoffSchemeCreate) { c.MinMinableThickness = 0 },
			want: errs.CodeCutoffBad,
		},
		{
			name: "夹石最大并入厚度为负",
			mut:  func(c *CutoffSchemeCreate) { c.MaxInternalWasteThickness = -0.5 },
			want: errs.CodeCutoffBad,
		},
		{
			name: "夹石剔除厚度小于最大并入厚度（二者颠倒）",
			mut: func(c *CutoffSchemeCreate) {
				c.WastePartingThickness = 0.8     // 「大于此值必须剔除」
				c.MaxInternalWasteThickness = 1.0 // 「小于此值可并入」
			},
			want: errs.CodeCutoffBad,
		},
		{
			name: "工业品位为空时跳过交叉校验（只判边界品位非负）",
			mut:  func(c *CutoffSchemeCreate) { c.IndustrialGrade = nil; c.CutoffGrade = 1.0 },
			want: 0,
		},

		// ---- 50024 几何参数 ----
		{
			name: "矿体倾角 0° 会让水平厚度无穷大",
			mut:  func(c *CutoffSchemeCreate) { c.OreDip = 0 },
			want: errs.CodeGeomBad,
		},
		{
			name: "矿体倾角 90° 会让垂直厚度无穷大",
			mut:  func(c *CutoffSchemeCreate) { c.OreDip = 90 },
			want: errs.CodeGeomBad,
		},
		{
			name: "矿体倾角为负",
			mut:  func(c *CutoffSchemeCreate) { c.OreDip = -15 },
			want: errs.CodeGeomBad,
		},
		{
			name: "体重超出合理范围（疑似 kg/m³）",
			mut:  func(c *CutoffSchemeCreate) { c.DensityValue = f64(2700) },
			want: errs.CodeGeomBad,
		},
		{
			name: "分区项里的倾角越界",
			mut: func(c *CutoffSchemeCreate) {
				c.Items = []CutoffItemInput{{ZoneDim: "lithology", ZoneCode: "MAG", OreDip: f64(90)}}
			},
			want: errs.CodeGeomBad,
		},

		// ---- 10001 参数类 ----
		{
			name: "方案编号为空",
			mut:  func(c *CutoffSchemeCreate) { c.Code = "  " },
			want: errs.CodeBadParam,
		},
		{
			name: "方案编号含非法字符",
			mut:  func(c *CutoffSchemeCreate) { c.Code = "IND/2026#1" },
			want: errs.CodeBadParam,
		},
		{
			name: "目标元素代号不合法",
			mut:  func(c *CutoffSchemeCreate) { c.ElementCode = "2AU" },
			want: errs.CodeBadParam,
		},
		{
			name: "未指定项目",
			mut:  func(c *CutoffSchemeCreate) { c.ProjectID = 0 },
			want: errs.CodeBadParam,
		},
		{
			name: "厚度口径不在枚举内",
			mut:  func(c *CutoffSchemeCreate) { c.ThicknessType = "apparent" },
			want: errs.CodeBadParam,
		},
		{
			name: "投影方式不在枚举内",
			mut:  func(c *CutoffSchemeCreate) { c.ProjectionType = "oblique" },
			want: errs.CodeBadParam,
		},
		{
			name: "体重方式为 manual 却没给值",
			mut:  func(c *CutoffSchemeCreate) { c.DensityMode = "manual"; c.DensityValue = nil },
			want: errs.CodeBadParam,
		},
		{
			name: "体重方式为 manual 且给了合法值",
			mut:  func(c *CutoffSchemeCreate) { c.DensityMode = "manual"; c.DensityValue = f64(2.7) },
			want: 0,
		},
		{
			name: "分区维度不在枚举内",
			mut: func(c *CutoffSchemeCreate) {
				c.Items = []CutoffItemInput{{ZoneDim: "color", ZoneCode: "RED"}}
			},
			want: errs.CodeBadParam,
		},
		{
			name: "分区取值为空",
			mut: func(c *CutoffSchemeCreate) {
				c.Items = []CutoffItemInput{{ZoneDim: "level", ZoneCode: " "}}
			},
			want: errs.CodeBadParam,
		},
		{
			name: "同维度同分区重复",
			mut: func(c *CutoffSchemeCreate) {
				c.Items = []CutoffItemInput{
					{ZoneDim: "lithology", ZoneCode: "MAG"},
					{ZoneDim: "lithology", ZoneCode: "MAG", CutoffGrade: f64(0.8)},
				}
			},
			want: errs.CodeBadParam,
		},
		{
			name: "不同维度同名分区不重复",
			mut: func(c *CutoffSchemeCreate) {
				c.Items = []CutoffItemInput{
					{ZoneDim: "lithology", ZoneCode: "MAG"},
					{ZoneDim: "hole_type", ZoneCode: "MAG"},
				}
			},
			want: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := baseScheme()
			tc.mut(&in)
			got := errCode(ValidateCutoffSchemeCreate(in))
			if got != tc.want {
				t.Fatalf("错误码 %d，期望 %d（msg=%v）", got, tc.want, ValidateCutoffSchemeCreate(in))
			}
		})
	}
}

// TestThicknessFactor 沿孔长 → 真厚度的折算系数。
//
// 口径：Tm = L·|sin(θ_hole − α)|，θ_hole 取孔倾角绝对值（仰孔换算成与水平面的锐角）。
func TestThicknessFactor(t *testing.T) {
	const eps = 1e-9
	cases := []struct {
		name       string
		oreDip     float64
		holeDip    float64
		want       float64
		wantIsZero bool
	}{
		// 垂直孔（dip=-90）穿水平矿体：孔轴垂直矿体面，系数 1，Tm=L
		{name: "垂直孔穿水平矿体", oreDip: 0, holeDip: -90, want: 1},
		// 垂直孔穿直立矿体：孔轴平行矿体面，切不出真厚度
		{name: "垂直孔穿直立矿体", oreDip: 90, holeDip: -90, want: 0, wantIsZero: true},
		// 垂直孔穿 30° 倾斜矿体：sin(90-30)=sin60
		{name: "垂直孔穿30度矿体", oreDip: 30, holeDip: -90, want: math.Sqrt(3) / 2},
		// 45° 斜孔穿 45° 矿体：sin(0)=0
		{name: "斜孔平行矿体面", oreDip: 45, holeDip: -45, want: 0, wantIsZero: true},
		// 60° 斜孔穿 30° 矿体：sin30=0.5
		{name: "斜孔穿矿体", oreDip: 30, holeDip: -60, want: 0.5},
		// 仰孔 dip=+60 → 换算成 120°，再取 180-120=60，与 -60 同解
		{name: "仰孔与俯孔同解", oreDip: 30, holeDip: 60, want: 0.5},
		// 垂直孔穿 60° 矿体：sin30=0.5
		{name: "垂直孔穿60度矿体", oreDip: 60, holeDip: -90, want: 0.5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ThicknessFactor(tc.oreDip, tc.holeDip)
			if tc.wantIsZero {
				if got != 0 {
					t.Fatalf("应返回 0（孔轴近乎平行矿体面），实得 %.6f", got)
				}
				return
			}
			if math.Abs(got-tc.want) > eps {
				t.Fatalf("系数 %.6f，期望 %.6f", got, tc.want)
			}
		})
	}
}

// TestThicknessFactorBoundary 两个极限必须落在「0 或 1」上，不能是 Inf/NaN。
//
// ALG-10 的 C4：α→0 时 Th 爆炸、α→90 时 Tv 爆炸。
// 折算系数本身有界（|sin|∈[0,1]），但调用方会拿它做除数，所以边界行为要有断言。
func TestThicknessFactorBoundary(t *testing.T) {
	for _, dip := range []float64{0.0001, 1, 45, 89, 89.9999} {
		for _, hole := range []float64{-90, -45, 0, 45, 90} {
			got := ThicknessFactor(dip, hole)
			if math.IsNaN(got) || math.IsInf(got, 0) {
				t.Fatalf("oreDip=%v holeDip=%v 得到非有限值 %v", dip, hole, got)
			}
			if got < 0 || got > 1+1e-12 {
				t.Fatalf("系数应落在 [0,1]，实得 %.6f（oreDip=%v holeDip=%v）", got, dip, hole)
			}
		}
	}
}

// TestUniqueSegmentNo 同位置重复圈定时的编号避让。
//
// 历史段不删但占着编号（uq_res_segment_no 不看 status），
// 所以第二次圈定同一位置必须顺延到 -2、-3。
func TestUniqueSegmentNo(t *testing.T) {
	taken := map[string]bool{"S-1-ZK-001-0.00": true}

	got := uniqueSegmentNo("S-1-ZK-001-0.00", taken)
	if got != "S-1-ZK-001-0.00-2" {
		t.Fatalf("首次冲突应顺延为 -2，实得 %q", got)
	}
	got2 := uniqueSegmentNo("S-1-ZK-001-0.00", taken)
	if got2 != "S-1-ZK-001-0.00-3" {
		t.Fatalf("再次冲突应顺延为 -3，实得 %q", got2)
	}
	// 不冲突时原样返回，且长度不超过 varchar(64)
	if got3 := uniqueSegmentNo("S-2-ZK-002-1.50", taken); got3 != "S-2-ZK-002-1.50" {
		t.Fatalf("不冲突应原样返回，实得 %q", got3)
	}
	long := strings.Repeat("长", 40) // 120 字节
	if got4 := uniqueSegmentNo(long, map[string]bool{}); len(got4) > 64 {
		t.Fatalf("超长编号应截断到 64，实得 %d 字节", len(got4))
	}
	// 截断后仍冲突时，加后缀也不能超长
	taken2 := map[string]bool{}
	_ = uniqueSegmentNo(long, taken2)
	if got5 := uniqueSegmentNo(long, taken2); len(got5) > 64 {
		t.Fatalf("加后缀后仍须 ≤ 64 字节，实得 %d：%q", len(got5), got5)
	}
}

// TestSegmentNoUniqueness 矿段编号可读性与长度约束。
//
// 唯一性靠「同方案同孔不重叠」这条业务约束，不靠全局流水号。
func TestSegmentNoUniqueness(t *testing.T) {
	no := segmentNo(7, "ZK-001", 12.5)
	if no != "S-7-ZK-001-12.50" {
		t.Fatalf("编号格式不符：%q", no)
	}
	if len(segmentNo(999, "ZK-0001-特别长的孔号用来撑爆字段长度限制", 12345.678)) > 64 {
		t.Fatal("矿段编号长度必须 ≤ 64（DDL varchar(64)）")
	}
}

// TestRound3 落库精度：深度统一 3 位小数（numeric(10,3)）。
func TestRound3(t *testing.T) {
	cases := []struct{ in, want float64 }{
		{1.23456, 1.235},
		{1.23444, 1.234},
		{-0.0004, 0},
		{0, 0},
	}
	for _, c := range cases {
		if got := round3(c.in); math.Abs(got-c.want) > 1e-12 {
			t.Errorf("round3(%v) = %v，期望 %v", c.in, got, c.want)
		}
	}
}

// TestDecodeGrades 品位列的 jsonb 往返（空值与坏值都不能 panic）。
func TestDecodeGrades(t *testing.T) {
	if got := decodeGrades(nil); len(got) != 0 {
		t.Fatalf("空值应返回空 map，实得 %+v", got)
	}
	if got := decodeGrades([]byte(`{"Au":2.5,"Ag":18.2}`)); math.Abs(got["Au"]-2.5) > 1e-9 || math.Abs(got["Ag"]-18.2) > 1e-9 {
		t.Fatalf("解析结果不符：%+v", got)
	}
	if got := decodeGrades([]byte(`not json`)); len(got) != 0 {
		t.Fatalf("坏值应返回空 map 而不是 panic，实得 %+v", got)
	}
}

// TestSortSegsByDepth 合并前必须按起始深度排序（否则首尾相接校验会误判）。
func TestSortSegsByDepth(t *testing.T) {
	segs := []*Segment{
		{SegmentNo: "c", DepthFrom: 5},
		{SegmentNo: "a", DepthFrom: 1},
		{SegmentNo: "b", DepthFrom: 3},
	}
	sortSegsByDepth(segs)
	for i := 1; i < len(segs); i++ {
		if segs[i].DepthFrom < segs[i-1].DepthFrom {
			t.Fatalf("排序失败：%v", []any{segs[0].SegmentNo, segs[1].SegmentNo, segs[2].SegmentNo})
		}
	}
	if segs[0].SegmentNo != "a" || segs[2].SegmentNo != "c" {
		t.Fatalf("排序结果不符：%s/%s/%s", segs[0].SegmentNo, segs[1].SegmentNo, segs[2].SegmentNo)
	}
}

// TestFmtNum 提示文案里的数字不能出现 "1.000" 这种尾巴。
func TestFmtNum(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{1, "1"},
		{1.0, "1"},
		{1.5, "1.5"},
		{0.0004, "0"},
		{2.2955, "2.296"},
	}
	for _, c := range cases {
		if got := fmtNum(c.in); got != c.want {
			t.Errorf("fmtNum(%v) = %q，期望 %q", c.in, got, c.want)
		}
	}
}

// TestSafeDiv 除零不能返回 Inf（矿段长度为 0 的边缘情况）。
func TestSafeDiv(t *testing.T) {
	if got := safeDiv(1, 0); got != 0 {
		t.Fatalf("除零应返回 0，实得 %v", got)
	}
	if got := safeDiv(3, 2); math.Abs(got-1.5) > 1e-12 {
		t.Fatalf("3/2 应为 1.5，实得 %v", got)
	}
}
