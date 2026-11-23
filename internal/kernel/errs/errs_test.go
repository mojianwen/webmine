package errs

import (
	"net/http"
	"testing"
)

// TestHTTPStatus30xxx 锁死 30xxx 段的 HTTP 状态映射（设计 7.1.10 错误码表 T624）。
//
// 为什么必须逐条钉：这一段默认落进"其余一律 404"的兜底分支，
// 但 30002（被引用不可改）、30004（单位方案缺系数）语义上是**状态冲突**，
// 前端要靠 409 才能区分"资源不存在"与"该新建版本/补系数行"，
// 一旦被兜底成 404，界面会给出完全错误的引导。
func TestHTTPStatus30xxx(t *testing.T) {
	cases := []struct {
		code int
		desc string
		want int
	}{
		{CodeNoCRS, "矿山未绑定坐标系", http.StatusConflict},        // 409
		{CodeCRSInUse, "坐标系被引用不可改", http.StatusConflict},    // 409
		{CodeNoUnit, "单位方案缺失", http.StatusConflict},         // 409
		{CodeKnownPtDup, "已知点重名", http.StatusConflict},      // 409
		{CodeCodeRuleBad, "编号规则异常", http.StatusConflict},    // 409
		{CodeKnownPtBad, "已知点校验不通过", http.StatusBadRequest}, // 400
		{CodeOnlyFourPar, "仅支持平面四参数", http.StatusBadRequest},
		{CodeShiftAbnorm, "坐标位移异常", http.StatusBadRequest},
		{CodeTrimOver, "已知点剔除超限", http.StatusBadRequest},
		{CodeLocalCoord, "疑似局部坐标", http.StatusBadRequest},
		{CodeOriginOut, "显示原点越界", http.StatusBadRequest},
		{CodeUnitElemBad, "单位与元素错配", http.StatusBadRequest},
	}
	for _, c := range cases {
		if got := HTTPStatus(c.code); got != c.want {
			t.Errorf("%d（%s）→ %d，期望 %d", c.code, c.desc, got, c.want)
		}
	}
}

// TestHTTPStatusSegments 抽查各段的代表性映射，防止改一处带崩另一处。
func TestHTTPStatusSegments(t *testing.T) {
	cases := []struct {
		code int
		want int
	}{
		{0, http.StatusOK},
		{CodeBadParam, http.StatusBadRequest},
		{CodeInternal, http.StatusInternalServerError},
		{CodeUnauthenticated, http.StatusUnauthorized},
		{CodeTokenExpired, http.StatusUnauthorized},
		{CodeAccountLocked, http.StatusLocked},
		{CodeForbidden, http.StatusForbidden},
		{CodeMineDenied, http.StatusForbidden},
		{CodeHoleDup, http.StatusNotFound},
		{CodeImportUnsup, http.StatusBadRequest}, // 文件不对 → 400，不是 404
		{CodeTaskNotFound, http.StatusNotFound},
		{CodeTaskNoCancel, http.StatusConflict},
		{CodeIdempotentHit, http.StatusOK}, // 幂等复用不算错误
		{CodeFileTooBig, http.StatusRequestEntityTooLarge},
		{CodeStorageUnavail, http.StatusServiceUnavailable},
	}
	for _, c := range cases {
		if got := HTTPStatus(c.code); got != c.want {
			t.Errorf("%d → %d，期望 %d", c.code, got, c.want)
		}
	}
}

// TestCodeAliases 40001 在设计里同时表达"钻孔号重复"与"业务编号重复"，两者必须同值。
func TestCodeAliases(t *testing.T) {
	if CodeCodeDup != CodeHoleDup {
		t.Fatalf("CodeCodeDup(%d) 与 CodeHoleDup(%d) 必须同值", CodeCodeDup, CodeHoleDup)
	}
}

// TestHTTPStatus50xxx 锁死断面法 / 棱柱法 / 两法对比段的映射（设计 7.1.10 T626）。
//
// 这一段最容易出的错是**落进 404 兜底**：50xxx 在 switch 里没有整段分支，
// 未列举的码会一路走到最后的 `return http.StatusNotFound`。前端拿到 404
// 会提示"记录不存在"，而实际处置是"重画轮廓 / 补断面 / 填说明"——
// 引导方向完全相反，且日志里看不出任何异常。
func TestHTTPStatus50xxx(t *testing.T) {
	cases := []struct {
		code int
		desc string
		want int
	}{
		// 400：改数据后重算
		{CodeSectionSelfInt, "断面轮廓自交", http.StatusBadRequest},
		{CodeSectionTooFew, "断面数 < 2", http.StatusBadRequest},
		{CodeDiffNoNote, "两法差异未说明", http.StatusBadRequest},
		{CodeFormulaNoReason, "覆盖公式未填理由", http.StatusBadRequest},
		{CodePrismNoOverlap, "上下底面不重叠", http.StatusBadRequest},
		{CodeVertexUnpaired, "顶点无法配对", http.StatusBadRequest},
		// 500：实现/数据不一致，用户改不动
		{CodeItemSumBad, "逐段累计≠总集成", http.StatusInternalServerError},
		{CodeVolumeCheckBad, "与 ST_Volume 校验超差", http.StatusInternalServerError},
		// 409：状态冲突，先统一口径
		{CodeCompareScopeBad, "两法口径不一致", http.StatusConflict},
		{CodeChainUnusable, "计算链不可用", http.StatusConflict},
		// 兜底对比项：确有不落 404 的语义
		{CodeSectionOpen, "断面未闭合", http.StatusConflict},
		{CodeSumMismatch, "分类别之和≠总量", http.StatusInternalServerError},
	}
	for _, c := range cases {
		if got := HTTPStatus(c.code); got != c.want {
			t.Errorf("%d（%s）→ %d，期望 %d", c.code, c.desc, got, c.want)
		}
	}
}

// TestSectionCodeNotAliased 50011 与 70005 必须不同码。
//
// 两者都叫"断面数不足"，但一个是储量断面法积分（补断面重算），
// 一个是井下测量构网（补断面重构）。同码会让前端只能给出一种引导。
func TestSectionCodeNotAliased(t *testing.T) {
	if CodeSectionTooFew == CodeSectionFew {
		t.Fatalf("CodeSectionTooFew(%d) 与 CodeSectionFew(%d) 不能同值：两个模块的处置动作不同",
			CodeSectionTooFew, CodeSectionFew)
	}
}

// TestHTTPStatus70xxx 锁死测量与巷道段的映射（ALG-20 / ALG-21 / ALG-22 / ALG-24）。
//
// 这一段原来整段落进 404 兜底：70001「断面未闭合」被前端读成"断面被删了"，
// 用户回去找对象而实际要改的是轮廓——处置方向完全错。全部归 400。
func TestHTTPStatus70xxx(t *testing.T) {
	cases := []struct {
		code int
		want int
	}{
		{CodeSectionOpen2, http.StatusBadRequest},
		{CodeStepNonMono, http.StatusBadRequest},
		{CodeSolidSelfInt, http.StatusBadRequest},
		{CodeFakeExit, http.StatusBadRequest},
		{CodeSectionFew, http.StatusBadRequest},
		{CodeSectionParam, http.StatusBadRequest},
	}
	for _, c := range cases {
		if got := HTTPStatus(c.code); got != c.want {
			t.Errorf("%d → %d，期望 %d", c.code, got, c.want)
		}
	}
}
