package surface

import (
	"strconv"
	"strings"
	"testing"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

func TestValidateImport(t *testing.T) {
	pid := int64(0)
	lo, hi := 900.0, 800.0
	cases := []struct {
		name string
		in   ImportRequest
		want string // 期望错误码（空表示通过）
	}{
		{"正常-cass", ImportRequest{Code: "PS-01", Name: "地表点", SourceType: "cass", FileID: 3}, ""},
		{"正常-孔口", ImportRequest{Code: "PS-02", SourceType: "hole_collar"}, ""},
		{"缺编码", ImportRequest{SourceType: "cass", FileID: 3}, "10001"},
		{"编码非法字符", ImportRequest{Code: "PS 01", SourceType: "cass", FileID: 3}, "10001"},
		{"编码过长", ImportRequest{Code: strings.Repeat("A", 33), SourceType: "cass", FileID: 3}, "10001"},
		{"DXF 暂不支持", ImportRequest{Code: "PS-03", SourceType: "dxf", FileID: 3}, "40006"},
		{"未知来源", ImportRequest{Code: "PS-04", SourceType: "excel", FileID: 3}, "40006"},
		{"缺文件", ImportRequest{Code: "PS-05", SourceType: "csv"}, "10001"},
		{"去重规则非法", ImportRequest{Code: "PS-06", SourceType: "cass", FileID: 3, DedupeRule: "nearest"}, "10001"},
		{"去重距离过小", ImportRequest{Code: "PS-07", SourceType: "cass", FileID: 3, DedupeDist: 0.0001}, "10001"},
		{"去重距离过大", ImportRequest{Code: "PS-08", SourceType: "cass", FileID: 3, DedupeDist: 20}, "10001"},
		{"项目ID非法", ImportRequest{Code: "PS-09", SourceType: "cass", FileID: 3, ProjectID: &pid}, "10001"},
		{"高程围栏倒置", ImportRequest{Code: "PS-10", SourceType: "cass", FileID: 3, ZMin: &lo, ZMax: &hi}, "10001"},
	}
	for _, c := range cases {
		in := c.in
		got := ValidateImport(&in)
		if c.want == "" {
			if got != nil {
				t.Errorf("%s：不应报错，实得 %v", c.name, got)
			}
			continue
		}
		if got == nil {
			t.Errorf("%s：应报 %s，实际通过", c.name, c.want)
			continue
		}
		if code := strconv.Itoa(got.Code); code != c.want {
			t.Errorf("%s：期望 %s，实得 %d（%s）", c.name, c.want, got.Code, got.Msg)
		}
	}
}

func TestValidateBuild(t *testing.T) {
	pid := int64(-1)
	cases := []struct {
		name string
		in   BuildRequest
		want string
	}{
		{"正常-散点", BuildRequest{Code: "DTM-01", Name: "现状地表", PointSetID: 5}, ""},
		{"正常-线内", BuildRequest{Code: "DTM-02", PointSetID: 5, Mode: "inside",
			BoundaryWKT: "POLYGON((0 0,1 0,1 1,0 1,0 0))"}, ""},
		{"缺点集", BuildRequest{Code: "DTM-03"}, "10001"},
		{"模式非法", BuildRequest{Code: "DTM-04", PointSetID: 5, Mode: "grid"}, "10001"},
		{"线内缺边界", BuildRequest{Code: "DTM-05", PointSetID: 5, Mode: "inside"}, "10001"},
		{"最大边长为负", BuildRequest{Code: "DTM-06", PointSetID: 5, MaxEdge: -1}, "10001"},
		{"最大边长过大", BuildRequest{Code: "DTM-07", PointSetID: 5, MaxEdge: 6000}, "10001"},
		{"最小角 90", BuildRequest{Code: "DTM-08", PointSetID: 5, MinAngle: 90}, "10001"},
		{"项目ID非法", BuildRequest{Code: "DTM-09", PointSetID: 5, ProjectID: &pid}, "10001"},
	}
	for _, c := range cases {
		in := c.in
		got := ValidateBuild(&in)
		if c.want == "" {
			if got != nil {
				t.Errorf("%s：不应报错，实得 %v", c.name, got)
			}
			continue
		}
		if got == nil {
			t.Errorf("%s：应报 %s，实际通过", c.name, c.want)
			continue
		}
		if code := strconv.Itoa(got.Code); code != c.want {
			t.Errorf("%s：期望 %s，实得 %d（%s）", c.name, c.want, got.Code, got.Msg)
		}
	}
}

func TestImportNameDefault(t *testing.T) {
	in := ImportRequest{Code: "PS-01"}
	if got := importName(&in); got != "PS-01" {
		t.Fatalf("名称缺省应取编码，实得 %q", got)
	}
	in.Name = "地表点"
	if got := importName(&in); got != "地表点" {
		t.Fatalf("显式名称被覆盖：%q", got)
	}
}

// TestValidateBalance 土方平衡请求的受理校验（B-05）。
//
// 重点抓三类"收下了但含义不清"的请求：
//   - 求平衡却还带着 targetElevation（调用方自己没想清要哪种结果）；
//   - 指定标高却没给值（结果里的标高会变成 0，图上是一条贴地平面）；
//   - 容差小到双精度分辨不了（白跑 30 轮，最后还是"未收敛"）。
func TestValidateBalance(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	negID := int64(-1)
	cases := []struct {
		name string
		in   BalanceRequest
		want int // 0 = 应通过
	}{
		{"最小合法请求（默认求平衡）", BalanceRequest{DtmID: 1}, 0},
		{"求平衡且显式给容差", BalanceRequest{DtmID: 1, TargetMode: "balance", Tolerance: 0.001}, 0},
		{"缺 dtmId", BalanceRequest{}, errs.CodeBadParam},
		{"projectId 非正", BalanceRequest{DtmID: 1, ProjectID: &negID}, errs.CodeBadParam},
		{"编号含空格", BalanceRequest{DtmID: 1, Code: "BAL 001"}, errs.CodeBadParam},
		{"未知模式", BalanceRequest{DtmID: 1, TargetMode: "balanced"}, errs.CodeBadParam},
		{"求平衡却带标高", BalanceRequest{DtmID: 1, TargetMode: "balance", TargetElevation: f(1100)}, errs.CodeBadParam},
		{"指定标高但没给值", BalanceRequest{DtmID: 1, TargetMode: "elevation"}, errs.CodeBadParam},
		{"指定标高 0（合法值，不能被当成没填）", BalanceRequest{DtmID: 1, TargetMode: "elevation", TargetElevation: f(0)}, 0},
		{"标高超出矿山量级（多半填了毫米）", BalanceRequest{DtmID: 1, TargetMode: "elevation", TargetElevation: f(1100000)}, errs.CodeBadParam},
		{"范围不是 WKT 面", BalanceRequest{DtmID: 1, BoundaryWKT: "LINESTRING(0 0, 1 1)"}, errs.CodeBadParam},
		{"容差为负", BalanceRequest{DtmID: 1, Tolerance: -0.01}, errs.CodeBadParam},
		{"容差过小（双精度分辨不了）", BalanceRequest{DtmID: 1, Tolerance: 1e-12}, errs.CodeBadParam},
		{"容差过大（不能宣称平衡）", BalanceRequest{DtmID: 1, Tolerance: 0.5}, errs.CodeBadParam},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := c.in
			e := ValidateBalance(&in)
			if c.want == 0 {
				if e != nil {
					t.Fatalf("应通过，实际报错 %d/%s", e.Code, e.Msg)
				}
				return
			}
			if e == nil {
				t.Fatal("应报错，实际通过了")
			}
			if int(e.Code) != c.want {
				t.Fatalf("错误码应为 %d，实际 %d（%s）", c.want, e.Code, e.Msg)
			}
		})
	}
}
