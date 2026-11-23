package arch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		dir    string
		kind   Kind
		module string
	}{
		{"internal/kernel/errs", KindKernel, ""},
		{"internal/platform/httpx", KindPlatform, ""},
		{"internal/config", KindConfig, ""},
		{"internal/geo", KindModule, "geo"},
		{"internal/geo/importer", KindModule, "geo"},
		{"internal/arch", KindModule, "arch"},
		{"pkg/geom", KindPkg, ""},
		{"cmd/webmine-api", KindCmd, ""},
		{"web/src", "", ""},
		{"docs", "", ""},
		{`internal\geo`, KindModule, "geo"}, // 反斜杠路径也要认
	}

	for _, c := range cases {
		got := Classify(c.dir)
		if got.Kind != c.kind || got.Module != c.module {
			t.Errorf("Classify(%q) = {%q %q}，期望 {%q %q}", c.dir, got.Kind, got.Module, c.kind, c.module)
		}
	}
}

func TestCheck(t *testing.T) {
	cases := []struct {
		name    string
		from    string
		to      string
		wantErr bool
		reason  string // 期望错误里出现的关键词，便于定位是哪条规则拦下的
	}{
		{"模块依赖平台：允许", "internal/geo", "internal/platform/task", false, ""},
		{"模块依赖内核：允许", "internal/geo", "internal/kernel/errs", false, ""},
		{"模块依赖自身子包：允许", "internal/geo", "internal/geo/importer", false, ""},
		{"模块跨模块直连：禁止", "internal/geo", "internal/reserve", true, "跨模块"},

		{"平台依赖业务模块：禁止", "internal/platform/httpx", "internal/geo", true, "单向依赖"},
		{"平台依赖入口层：禁止", "internal/platform", "cmd/webmine-api", true, "单向依赖"},
		{"平台自依赖：允许", "internal/platform/file", "internal/platform/task", false, ""},

		{"内核反向依赖平台：禁止", "internal/kernel/errs", "internal/platform", true, "kernel"},
		{"内核依赖 pkg：允许", "internal/kernel/coords", "pkg/geom", false, ""},

		{"pkg 依赖 internal：禁止", "pkg/geom", "internal/kernel/errs", true, "最底层"},
		{"pkg 依赖 pkg：允许", "pkg/geom", "pkg/calc", false, ""},

		{"config 依赖平台：禁止", "internal/config", "internal/platform", true, "config"},

		{"入口层依赖任意内部包：允许", "cmd/webmine-api", "internal/geo", false, ""},
		{"入口层依赖平台：允许", "cmd/webmine-api", "internal/platform/httpx", false, ""},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := Check(c.from, c.to)
			if c.wantErr {
				if err == nil {
					t.Fatalf("%s → %s 应当被拦截，实际放行", c.from, c.to)
				}
				if !strings.Contains(err.Error(), c.reason) {
					t.Fatalf("错误原因里缺少关键词 %q：%v", c.reason, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("%s → %s 应当放行，实际被拦：%v", c.from, c.to, err)
			}
		})
	}
}

// TestScanRepo 是判据⑤的正面用例：当前仓库不存在越界 import。
func TestScanRepo(t *testing.T) {
	violations, err := Scan(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("扫描失败：%v", err)
	}
	if len(violations) > 0 {
		var b strings.Builder
		b.WriteString("发现越界依赖（依赖方向见 internal/arch/arch.go 顶部说明）：\n")
		for _, v := range violations {
			b.WriteString("  " + v.String() + "\n")
		}
		t.Fatal(b.String())
	}
}

// TestScanDetectsInjectedViolation 是判据⑤的反向用例。
// 没有它，"0 条越界"也可能只是解析器根本没读到文件——那种绿灯比红灯更危险。
func TestScanDetectsInjectedViolation(t *testing.T) {
	root := t.TempDir()

	write := func(rel, content string) {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("建目录失败：%v", err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("写文件失败：%v", err)
		}
	}

	write("go.mod", "module example.com/demo\n\ngo 1.22\n")
	// 故意造一条越界：平台层引用了业务模块
	write("internal/platform/bad.go", `package platform

import "example.com/demo/internal/geo"

var _ = geo.Name
`)
	// 正常引用必须不误报
	write("internal/platform/good.go", `package platform

import "example.com/demo/internal/kernel/errs"

var _ = errs.CodeInternal
`)

	violations, err := Scan(root)
	if err != nil {
		t.Fatalf("扫描失败：%v", err)
	}
	if len(violations) != 1 {
		t.Fatalf("期望恰好 1 条越界，实际 %d 条：%v", len(violations), violations)
	}
	if !strings.Contains(violations[0].To, "internal/geo") {
		t.Fatalf("越界目标不对：%v", violations[0])
	}
	if !strings.Contains(violations[0].Reason, "单向依赖") {
		t.Fatalf("越界原因不对：%v", violations[0])
	}
}
