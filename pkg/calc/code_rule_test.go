package calc

import (
	"errors"
	"testing"
)

func TestRenderCode(t *testing.T) {
	vars := map[string]string{"level": "1150", "type": "KX"}

	t.Run("设计算例：模板 {level}-{type}{seq}、水位 41、宽度 3", func(t *testing.T) {
		got, warns, err := RenderCode("{level}-{type}{seq}", 42, 3, vars)
		if err != nil {
			t.Fatalf("渲染失败：%v", err)
		}
		if got != "1150-KX042" {
			t.Errorf("得到 %q，期望 1150-KX042", got)
		}
		if len(warns) != 0 {
			t.Errorf("不应有告警：%v", warns)
		}
	})

	t.Run("补零：1→001、10→010、100→100", func(t *testing.T) {
		cases := map[int64]string{1: "001", 10: "010", 100: "100"}
		for seq, want := range cases {
			got, _, err := RenderCode("{seq}", seq, 3, nil)
			if err != nil {
				t.Fatalf("seq=%d 渲染失败：%v", seq, err)
			}
			if got != want {
				t.Errorf("seq=%d 得到 %q，期望 %q", seq, got, want)
			}
		}
	})

	t.Run("溢出四位：999 之后是 1000，不截断不回绕且带告警", func(t *testing.T) {
		got, warns, err := RenderCode("{level}-{type}{seq}", 1000, 3, vars)
		if err != nil {
			t.Fatalf("渲染失败：%v", err)
		}
		if got != "1150-KX1000" {
			t.Errorf("得到 %q，期望 1150-KX1000", got)
		}
		if len(warns) != 1 {
			t.Fatalf("溢出必须告警，实际 %v", warns)
		}
	})

	t.Run("模板缺 {seq} → 30607", func(t *testing.T) {
		_, _, err := RenderCode("{level}-{type}", 5, 3, vars)
		if !errors.Is(err, ErrTemplateNoSeq) {
			t.Fatalf("应返回 ErrTemplateNoSeq，实际 %v", err)
		}
	})

	t.Run("未知变量 → 报错而不是留占位符", func(t *testing.T) {
		_, _, err := RenderCode("{level}-{typo}{seq}", 5, 3, vars)
		if !errors.Is(err, ErrUnknownVar) {
			t.Fatalf("应返回 ErrUnknownVar，实际 %v", err)
		}
	})

	t.Run("变量值里含 {seq} 不会被二次替换", func(t *testing.T) {
		got, _, err := RenderCode("{type}{seq}", 7, 3, map[string]string{"type": "A{seq}B"})
		if err != nil {
			t.Fatalf("渲染失败：%v", err)
		}
		if got != "A{seq}B007" {
			t.Errorf("得到 %q，期望 A{seq}B007", got)
		}
	})
}

func TestPeriodKeyAndReset(t *testing.T) {
	if PeriodKey("mine", "1150", 2026) != "" {
		t.Error("mine 粒度不应有周期标识")
	}
	if PeriodKey("year", "1150", 2026) != "2026" {
		t.Error("year 粒度周期标识应为年份")
	}
	if PeriodKey("level", "1150", 2026) != "1150" {
		t.Error("level 粒度周期标识应为中段代号")
	}

	if NeedsReset("mine", "2026", "2025") {
		t.Error("mine 粒度永不重置")
	}
	if !NeedsReset("year", "2026", "2025") {
		t.Error("跨年应重置")
	}
	if NeedsReset("year", "2025", "2025") {
		t.Error("同年不应重置")
	}
	if NeedsReset("year", "2026", "") {
		t.Error("没有历史周期信息时不应贸然重置（否则会把水位打回 1 造成重号）")
	}
}
