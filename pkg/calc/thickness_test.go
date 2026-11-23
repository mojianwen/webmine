// thickness_test.go BR-20 真厚度 ↔ 视厚度换算的边界（ALG-10 的前置步骤）。
//
// 这一组测试看起来"只是三角函数"，但它们守的是全系统最贵的一条边界：
// α→0（水平矿体）时 Th = Tm/sinα 趋于无穷，α→90（直立矿体）时 Tv = Tm/cosα 趋于无穷。
// 不拦住就会算出一个 1e12 量级的"厚度"，乘上面积与体重以后，报表上是一份
// 谁也不敢质疑、但毫无意义的储量数字。所以这里逐条钉住 0/90/负值/NaN/Inf/临界值。
package calc

import (
	"math"
	"testing"
)

// TestThicknessAt45Degree α=45° 时 Tv = Th = √2·Tm（三个厚度只自由一个）。
func TestThicknessAt45Degree(t *testing.T) {
	th, err := ThicknessFromTrue(10, 45)
	if err != nil {
		t.Fatalf("45° 应合法：%v", err)
	}
	want := 10 * math.Sqrt2
	if math.Abs(th.Vertical-want) > 1e-9 || math.Abs(th.Horizontal-want) > 1e-9 {
		t.Fatalf("45° 期望 Tv=Th=%f，实得 %f / %f", want, th.Vertical, th.Horizontal)
	}
}

// TestThicknessBoundary 倾角逼近 0 与 90 必须报错，不能返回 Inf。
func TestThicknessBoundary(t *testing.T) {
	cases := []struct {
		dip  float64
		desc string
	}{
		{0, "水平矿体"},
		{90, "直立矿体"},
		{-1, "负倾角"},
		{120, "超过 90"},
		{1e-12, "接近 0"},
		{90 - 1e-12, "接近 90"},
		{math.NaN(), "NaN"},
		{math.Inf(1), "Inf"},
	}
	for _, c := range cases {
		t.Run(c.desc, func(t *testing.T) {
			if _, err := ThicknessFromTrue(8, c.dip); err == nil {
				t.Fatalf("倾角 %v（%s）应报错", c.dip, c.desc)
			}
		})
	}
}

// TestThicknessNonPositive 真厚度必须 > 0。
func TestThicknessNonPositive(t *testing.T) {
	for _, tm := range []float64{0, -1, math.NaN()} {
		if _, err := ThicknessFromTrue(tm, 30); err == nil {
			t.Fatalf("真厚度 %v 应报错", tm)
		}
	}
}
