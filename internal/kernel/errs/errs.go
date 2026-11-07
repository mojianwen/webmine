// Package errs 定义全系统统一错误模型。
//
// 依据《webMine 系统概要设计说明书》3.4.8 / 7.1.10：
//   - 错误码为 5 位数字，分九段（10xxx~90xxx），每码有唯一常量 + 中文默认文案。
//   - 业务代码禁止出现裸数字，必须使用本包常量。
//   - HTTP 状态码由码段决定，不由业务代码自由指定（见 HTTPStatus）。
package errs

import (
	"fmt"
	"net/http"
)

// Error 是贯穿全系统的业务错误类型。
// Handler 层用 errors.As 提取，统一序列化为响应包络的 error 段。
type Error struct {
	Code    int               `json:"code"`              // 5 位业务错误码
	Msg     string            `json:"message"`           // 面向用户的中文说明
	Details any               `json:"detail,omitempty"`  // 结构化细节
	TraceID string            `json:"traceId,omitempty"` // 与 meta.requestId 同值
}

func (e *Error) Error() string { return fmt.Sprintf("[%d] %s", e.Code, e.Msg) }

// New 构造业务错误。
func New(code int, msg string) *Error { return &Error{Code: code, Msg: msg} }

// Wrap 包装底层错误，保留业务码。
func (e *Error) Wrap(err error) *Error {
	if err != nil {
		e.Details = err.Error()
	}
	return e
}

// ===== 错误码分段基线（3.4.8）=====

// 10xxx 通用：参数、格式、限流、内部错误
const (
	CodeBadParam   = 10001 // 参数校验失败
	CodeBodyTooBig = 10002 // 请求体过大
	CodeRateLimit  = 10003 // 频率超限
	CodeInternal   = 10999 // 内部错误（panic 兜底）
)

// 20xxx 认证与权限
const (
	CodeUnauthenticated = 20001 // 未登录
	CodeTokenExpired    = 20002 // token 过期
	CodeTokenRevoked    = 20003 // token 已失效
	CodeForbidden       = 20010 // 无权限
	CodeMineDenied      = 20011 // 未授权该矿山
	CodeCrossTenant     = 20012 // 跨租户访问
	CodeAccountLocked   = 20013 // 账号锁定
)

// 30xxx 项目与坐标系
const (
	CodeNoCRS      = 30001 // 矿山未绑定坐标系
	CodeCRSInUse   = 30002 // 坐标系被引用不可改
	CodeKnownPtBad = 30003 // 已知点校验不通过
	CodeNoUnit     = 30004 // 单位方案缺失
)

// 40xxx 地质数据
const (
	CodeHoleDup       = 40001 // 钻孔号重复
	CodeSampleOverlap = 40002 // 样品区间重叠
	CodeSampleOverHole = 40003 // 样品超孔深
	CodeGradeOutRange = 40004 // 品位越界
	CodeVersionLocked = 40005 // 数据集版本已锁定
	CodeImportUnsup   = 40006 // 导入格式不支持
)

// 50xxx 储量
const (
	CodeSegOpen      = 50001 // 矿段未闭合
	CodeAreaThickBad = 50002 // 面积与厚度不配套
	CodeBlockGap     = 50003 // 块段未全覆盖
	CodeSectionOpen  = 50004 // 断面未闭合禁止计算
	CodeExtrapOver   = 50005 // 外推距离超限
	CodeNotApproved  = 50006 // 储量成果未审批禁止导出
)

// 60xxx 表面模型与算量
const (
	CodeDtmTooMany    = 60001 // DTM 点数超限
	CodeDtmHole       = 60002 // 构网产生空洞
	CodeExprSyntax    = 60003 // 分段表达式语法错误
	CodeDtmNoOverlap  = 60004 // 两 DTM 无重叠区
)

// 70xxx 测量与巷道
const (
	CodeSectionOpen2  = 70001 // 断面未闭合
	CodeStepNonMono   = 70002 // 步距非单调
	CodeSolidSelfInt  = 70003 // 实体自交
	CodeFakeExit      = 70004 // 假出口未处理
	CodeSectionFew    = 70005 // 断面数不足 3 无法构网
)

// 80xxx 报表出图
const (
	CodeTplMissingCol = 80001 // 模板缺必需列
	CodeColAsText     = 80002 // 数值列被识别为文本
	CodeExportNotPass = 80003 // 出图前体检未通过
)

// 90xxx 任务与文件
const (
	CodeTaskNotFound   = 90001 // 任务不存在
	CodeTaskNoCancel   = 90002 // 任务不可取消
	CodeIdempotentHit  = 90003 // 幂等冲突
	CodeFileTooBig     = 90004 // 文件超限
	CodeStorageUnavail = 90005 // 存储不可用
)

// HTTPStatus 按码段映射 HTTP 状态码（7.1.10 / 3.4.8 s4lhaoik）。
func HTTPStatus(code int) int {
	switch {
	case code == 0:
		return http.StatusOK
	case code >= 10000 && code < 20000:
		if code == CodeInternal {
			return http.StatusInternalServerError
		}
		return http.StatusBadRequest
	case code == CodeUnauthenticated, code == CodeTokenExpired, code == CodeTokenRevoked:
		return http.StatusUnauthorized
	case code == CodeAccountLocked:
		return http.StatusLocked // 423
	case code >= 20000 && code < 30000:
		return http.StatusForbidden
	case code == CodeStorageUnavail:
		return http.StatusServiceUnavailable // 503
	case code >= 90000:
		return http.StatusServiceUnavailable
	}
	// 30xxx~80xxx：默认按 404 处理，避免探测存在性；状态冲突用 409（调用方按需覆盖）
	return http.StatusNotFound
}
