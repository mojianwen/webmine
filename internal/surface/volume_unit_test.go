// volume_unit_test.go B-08 收口：体积算量链路里的纯函数哨兵。
//
// translateLayerError 是"分层 DSL 解析失败"唯一的翻译入口：解析器回的是
// calc.LayerDSLError（带行列号），不翻译就会被上层归成 10999（未知错误），
// 前端只能看到"业务处理失败"，用户完全不知道是第几行第几列写错了。
// 这条在 B-08 之前覆盖率是 0%。
package surface

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// TestTranslateLayerErrorSyntax 语法错（Semantic=false）翻成 60003。
func TestTranslateLayerErrorSyntax(t *testing.T) {
	e := translateLayerError(&calc.LayerDSLError{Line: 2, Col: 7, Msg: "缺少分号"})
	if e == nil {
		t.Fatal("translateLayerError 不应返回 nil")
	}
	if e.Code != errs.CodeExprSyntax {
		t.Fatalf("语法错码应为 %d，实际 %d", errs.CodeExprSyntax, e.Code)
	}
	// 行列号必须原样透给用户，否则等于没翻译
	if !containsAll(e.Msg, "第 2 行", "第 7 列", "缺少分号") {
		t.Fatalf("错误消息应保留行列号与原因，实际 %q", e.Msg)
	}
}

// TestTranslateLayerErrorSemantic 语义错（Semantic=true）翻成 60008。
func TestTranslateLayerErrorSemantic(t *testing.T) {
	e := translateLayerError(&calc.LayerDSLError{Line: 1, Col: 12, Msg: "未知字段 net_voume", Semantic: true})
	if e.Code != errs.CodeLayerSemantic {
		t.Fatalf("语义错码应为 %d，实际 %d", errs.CodeLayerSemantic, e.Code)
	}
	if !containsAll(e.Msg, "未知字段 net_voume") {
		t.Fatalf("错误消息应保留原始原因，实际 %q", e.Msg)
	}
}

// TestTranslateLayerErrorWrapped 错误被包装过一层也要能识别。
//
// 解析器可能把错误 fmt.Errorf("%w") 再抛，errors.As 认不出来就会退化成
// "解析失败：..." 的兜底文案，丢掉了行列号（用户定位不到自己写错哪一行）。
func TestTranslateLayerErrorWrapped(t *testing.T) {
	inner := &calc.LayerDSLError{Line: 3, Col: 5, Msg: "括号不匹配", Semantic: true}
	e := translateLayerError(fmt.Errorf("解析分层表达式时出错: %w", inner))
	if e.Code != errs.CodeLayerSemantic {
		t.Fatalf("包装后仍应按语义错处理（%d），实际 %d：%s", errs.CodeLayerSemantic, e.Code, e.Msg)
	}
	if !containsAll(e.Msg, "第 3 行", "括号不匹配") {
		t.Fatalf("包装后应保留行列号，实际 %q", e.Msg)
	}
}

// TestTranslateLayerErrorFallback 非 DSL 错误兜底成 60003 并带前缀，不能放任成 10999。
func TestTranslateLayerErrorFallback(t *testing.T) {
	e := translateLayerError(errors.New("数据库连接被重置"))
	if e.Code != errs.CodeExprSyntax {
		t.Fatalf("兜底码应为 %d，实际 %d", errs.CodeExprSyntax, e.Code)
	}
	if !containsAll(e.Msg, "分层表达式解析失败", "数据库连接被重置") {
		t.Fatalf("兜底消息应带前缀并保留原始原因，实际 %q", e.Msg)
	}
}

// TestAbsFloat 高程差取绝对值的边界（负数、负零、极值）。
//
// 这条函数在 build_params 里算"实际覆盖范围"时用：符号错了会让范围变成负数，
// 前端进度条直接倒着走。
func TestAbsFloat(t *testing.T) {
	cases := []struct {
		in, want float64
	}{
		{0, 0},
		{-0.0, 0},
		{12.5, 12.5},
		{-12.5, 12.5},
		{-1e-9, 1e-9},
	}
	for _, c := range cases {
		if got := absFloat(c.in); got != c.want {
			t.Fatalf("absFloat(%v) = %v，应为 %v", c.in, got, c.want)
		}
	}
}

// containsAll 判断 s 是否同时包含全部子串。
func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}
