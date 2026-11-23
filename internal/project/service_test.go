package project

import (
	"strings"
	"testing"
)

// TestMergeCRSInput 覆盖升版时的"铺底 + 覆盖"语义。
//
// 这条用例来自一次真实的集成测试失败：只传一个新名字去升版，
// false_easting 变成 0 被判非法。根因是"空 body = 没给"被误当成"给了零值"。
func TestMergeCRSInput(t *testing.T) {
	base := CRSInput{
		Code: "CGCS2000-3-34", Name: "旧名字", EPSG: 4543,
		ProjString: "+proj=tmerc +lon_0=102 +x_0=500000", FalseEasting: 500000,
		ScaleFactor: 1, ZoneNo: intp(34), ZoneWidth: intp(3),
	}

	t.Run("空 patch → 原样保留", func(t *testing.T) {
		got := mergeCRSInput(base, CRSInput{})
		if got.Name != "旧名字" || got.FalseEasting != 500000 || got.ScaleFactor != 1 {
			t.Fatalf("铺底失败：%+v", got)
		}
		if got.ZoneNo == nil || *got.ZoneNo != 34 {
			t.Fatalf("zoneNo 丢了：%v", got.ZoneNo)
		}
	})

	t.Run("只给名字 → 其它字段不变", func(t *testing.T) {
		got := mergeCRSInput(base, CRSInput{Name: "新名字"})
		if got.Name != "新名字" {
			t.Fatalf("name = %q", got.Name)
		}
		if got.FalseEasting != 500000 {
			t.Fatalf("falseEasting 被零值覆盖成 %v", got.FalseEasting)
		}
	})

	t.Run("只给 towgs84 → 写进 proj 串", func(t *testing.T) {
		got := mergeCRSInput(base, CRSInput{Towgs84: "452000.021,2999999.988,0,0,0,30,2"})
		if !strings.Contains(got.ProjString, "+towgs84=452000.021,2999999.988,0,0,0,30,2") {
			t.Fatalf("proj 串未替换：%s", got.ProjString)
		}
	})

	t.Run("显式给 proj 串 → 以请求为准", func(t *testing.T) {
		got := mergeCRSInput(base, CRSInput{
			ProjString: "+proj=tmerc +lon_0=105", Towgs84: "1,2,0,0,0,0,0",
		})
		if got.ProjString != "+proj=tmerc +lon_0=105" {
			t.Fatalf("proj 串 = %q", got.ProjString)
		}
	})
}

func TestReplaceTowgs84(t *testing.T) {
	t.Run("替换已有", func(t *testing.T) {
		got := replaceTowgs84("+proj=tmerc +towgs84=1,2,3 +x_0=500000", "9,9,0,0,0,0,0")
		want := "+proj=tmerc +towgs84=9,9,0,0,0,0,0 +x_0=500000"
		if got != want {
			t.Fatalf("得到 %q，期望 %q", got, want)
		}
	})
	t.Run("无则追加", func(t *testing.T) {
		got := replaceTowgs84("+proj=tmerc +x_0=500000", "1,1,0,0,0,0,0")
		if !strings.HasSuffix(got, "+towgs84=1,1,0,0,0,0,0") {
			t.Fatalf("得到 %q", got)
		}
	})
}
