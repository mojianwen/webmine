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
	Code    int    `json:"code"`              // 5 位业务错误码
	Msg     string `json:"message"`           // 面向用户的中文说明
	Details any    `json:"detail,omitempty"`  // 结构化细节
	TraceID string `json:"traceId,omitempty"` // 与 meta.requestId 同值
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
	CodeBadParam    = 10001 // 参数校验失败
	CodeBodyTooBig  = 10002 // 请求体过大
	CodeRateLimit   = 10003 // 频率超限
	CodeAPINotFound = 10004 // 接口不存在（前后端版本不一致，或路径写错）
	// CodeStateConflict 非法状态迁移 / 状态已被他人改变（HTTP 409）。
	// 设计 6.8.3 要求所有状态机统一走这一个码，不再各处分设；
	// 它与 40005（数据集版本锁定）不同：那是"输入被冻结"，这是"状态变了"。
	CodeStateConflict = 10005
	// CodeUserDup 用户名已被占用（同租户内唯一）。HTTP 409。
	//
	// 不复用 40001（CodeCodeDup）：那是"钻孔号/块段号重复"，前端会引导用户去改
	// 业务编号；用户名重复要引导去登录页核对工号，两条完全不同的补救路径。
	CodeUserDup = 10006
	// CodeLastAdmin 该操作会让系统失去管理入口（停用自己 / 摘掉最后一条管理权限）。
	// HTTP 409：不是参数错，是"当前数据状态下不允许"。
	CodeLastAdmin = 10007
	CodeInternal  = 10999 // 内部错误（panic 兜底）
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

// 30xxx 项目与坐标系（设计 7.1.10 错误码表 T624 逐条对齐 HTTP 状态）
const (
	CodeNoCRS       = 30001 // 409 矿山未绑定坐标系
	CodeCRSInUse    = 30002 // 409 坐标系被引用不可改
	CodeKnownPtBad  = 30003 // 400 已知点校验不通过
	CodeNoUnit      = 30004 // 409 单位方案缺失
	CodeOnlyFourPar = 30600 // 400 仅支持平面四参数（towgs84 含 dz/rx/ry）
	CodeShiftAbnorm = 30601 // 400 坐标位移异常（> 5 km，疑似带号未剥离）
	CodeTrimOver    = 30602 // 400 已知点剔除超限（> ⌊n/5⌋）
	CodeKnownPtDup  = 30603 // 409 已知点重名
	CodeLocalCoord  = 30604 // 400 疑似局部坐标（漏加显示原点）
	CodeOriginOut   = 30605 // 400 显示原点越界（不在 DTM 外包框 50 km 内）
	CodeUnitElemBad = 30606 // 400 单位与元素错配（如 Cu 用 oz/t）
	CodeCodeRuleBad = 30607 // 409 编号规则异常
)

// 40xxx 地质数据
const (
	CodeHoleDup        = 40001 // 钻孔号重复
	CodeSampleOverlap  = 40002 // 样品区间重叠
	CodeSampleOverHole = 40003 // 样品超孔深
	CodeGradeOutRange  = 40004 // 品位越界
	CodeVersionLocked  = 40005 // 数据集版本已锁定
	CodeImportUnsup    = 40006 // 导入格式不支持

	// M2 主线1 补充（设计 7.1.10 / 附录 A 异常清单 EX-14~EX-25）：
	CodeMapNoCol      = 40007 // 映射缺必填列
	CodeTrajOverHole  = 40010 // 测斜点深度超孔深
	CodeLithBad       = 40011 // 岩性代号非法
	CodeAssayDup      = 40012 // 化验编号重复（警告级）
	CodeNoDensity     = 40013 // 体重缺失（允许入库，吨位留空）
	CodeDepthReverse  = 40015 // 深度倒挂（depth_from >= depth_to）
	CodeLayerUnmapped = 40016 // CAD 图层未映射（默认丢弃但报告数量）
	CodeCheckBlock    = 40030 // 存在错误级体检问题，阻断算量/出图/入库
	CodeRollbackBad   = 40031 // 回滚目标非法（不存在或跨数据集）
	CodeTopgradeRatio = 40032 // 特高品位处理占比异常
	CodeCompositeTail = 40033 // 组合样残段不足
	CodeTrajNoSample  = 40034 // 轨迹计算缺样品
	CodeCompositeFail = 40035 // 组合样计算失败
	CodeTopgradeNone  = 40036 // 特高品位无超限样品
	CodeDensityRange  = 40037 // 体重值越界（1.0~5.0 之外）
)

// CodeCodeDup 业务编号重复（项目号/块段号/断面号……）。
//
// 设计在 API-037 的错误码说明里用 40001 表达"code 重复"，与"钻孔号重复"同码；
// 语义统一为「编号重复」。别名只是让项目模块读起来不必把 40001 说成钻孔，
// 值必须与 CodeHoleDup 完全一致（errs_test 有断言）。
const CodeCodeDup = CodeHoleDup

// 50xxx 储量
const (
	CodeSegOpen        = 50001 // 矿段未闭合
	CodeAreaThickBad   = 50002 // 面积与厚度不配套
	CodeBlockGap       = 50003 // 块段未全覆盖
	CodeSectionOpen    = 50004 // 断面未闭合禁止计算
	CodeExtrapOver     = 50005 // 外推距离超限
	CodeNotApproved    = 50006 // 储量成果未审批禁止导出
	CodeInputChanged   = 50009 // 计算输入已变更（数据集版本/方案与提交时不一致）
	CodeCutoffBad      = 50020 // 指标组合非法（边界品位高于工业品位、最小可采厚度≤0 等）
	CodeDelineateNone  = 50021 // 圈定结果为 0 段（任务成功但无矿段，前端提示调指标）
	CodeVolumePairBad  = 50022 // 三对配对体积不一致（ALG-10 C1：α 用错或面积取错面）
	CodeSegmentOverlap = 50023 // 与已有矿段区间重叠（DB EXCLUDE 23P01 兜底）
	CodeGeomBad        = 50024 // 几何参数非法（倾角越界 / 厚度或面积非正）
	CodeChainUnusable  = 50031 // 计算链不可用（单位方案/换算系数缺失，算出来不能作为报告依据）
	CodeSumMismatch    = 50032 // 分类别之和 ≠ 总量（ALG-15 步骤 4 的汇总自检）
	CodeCategoryEmpty  = 50033 // 储量类别为空（BR-24：没有类别就不能出储量表）

	// M3 主线3 补充（设计 7.1.10 T626 / 第 8 章 ALG-11~ALG-14）：
	//
	// 50011 不叫 CodeSectionFew：70005（CodeSectionFew，断面数不足 3 无法构网）
	// 是地下测量模块的码，两者语义接近但处置完全不同（一个补断面重积分、
	// 一个补断面重新构网），同名会让调用方分不清该引导去哪。
	CodeSectionSelfInt  = 50007 // 断面轮廓自交 / A_net ≤ 0 / 绕向混乱（ALG-11 EX-34）
	CodeSectionTooFew   = 50011 // 断面数 < 2 无法积分，或某段两断面距离 = 0（ALG-12 EX-36）
	CodeDiffNoNote      = 50012 // 两法差异超阈但说明为空或不足 20 字（ALG-14 EX-37）
	CodeItemSumBad      = 50025 // 逐段累计 ≠ 总集成（实现错误，ALG-12 C1）
	CodeFormulaNoReason = 50026 // 人工覆盖公式但未填理由（ALG-12）
	CodePrismNoOverlap  = 50027 // 棱柱上下底面完全不重叠，棱柱体不存在（ALG-13 分支⑤）
	CodeVertexUnpaired  = 50028 // 上下底顶点数不同且无法自动配对（ALG-13）
	CodeVolumeCheckBad  = 50029 // 与 SFCGAL ST_Volume 交叉校验差 > 0.1%（ALG-13）
	CodeCompareScopeBad = 50030 // 两法口径不一致（四同校验失败），不可比（ALG-14）

	// M3 主线4 补充（SF-18 / EX-41 / 6.9.1）：
	CodeNoApprovePerm = 50010 // 无储量成果审批权限（需 R-CHIEF），EX-41
)

// 60xxx 表面模型与算量
const (
	CodeDtmTooMany   = 60001 // DTM 点数超限
	CodeDtmHole      = 60002 // 构网产生空洞
	CodeExprSyntax   = 60003 // 分段表达式语法错误
	CodeDtmNoOverlap = 60004 // 两 DTM 无重叠区
	// 60005：点集文件解析失败（编码不是 UTF-8、表头缺列、某行坐标不是数字）。
	// 单独给码而不是复用 10001：前端的处置动作不一样——10001 是"改请求参数"，
	// 这个是"改文件第 N 行再重传"，弹同一句话会让人对着表单找半天。
	CodeImportParse = 60005
	// 60008 / 60009 分层报量（ALG-16）。语义错（步距≤0、sum 重复）是"表达式写错了"，
	// 摊层总和对不上是"实现有洞"，两者要分开——前者用户改表达式，后者只能报障。
	CodeLayerSemantic = 60008 // 分层语义错误
	CodeLayerSum      = 60009 // 分层摊量总和不等于总方量
	// 60011：范围内有超过 5% 的格两期都采不到高程（TIN 有洞/边界不齐）。
	// 静默跳过会让体积凭空少一截，而结果看上去仍然"正常"。
	CodeVolumeSampleGap = 60011
	// 60012：格网法与棱柱法在同一份数据上差 > 0.5%（ALG-18 C3 的同拓扑自检）。
	// 本期只登记不抛：C3 要求同一任务内对同一网格双算，耗时翻倍；B-04 改成
	// "跨任务互校"（GET 结果时按同一对 DTM 找另一方法的结果，阈值 3% = F-D08
	// 交付口径），差异只体现在 crossCheck.withinTol 上，不失败——两期数据本来
	// 不可能同拓扑，拿 0.5% 去卡真实业务会天天误报。
	CodeVolumeCross = 60012
)

// 70xxx 测量与巷道
const (
	CodeSectionOpen2 = 70001 // 断面未闭合
	// 70002：步距/里程序列非单调。ALG-25 里腰线的"里程非递增"复用同一个码：
	// 两者的业务含义完全一样（沿巷道的定位序列坏了），分成两个码只会让前端
	// 维护两套一模一样的文案。
	CodeStepNonMono  = 70002
	CodeSolidSelfInt = 70003 // 实体自交
	CodeFakeExit     = 70004 // 假出口未处理
	CodeSectionFew   = 70005 // 断面数不足 3 无法构网
	// 70006：腰线非单调（出现驼峰，ALG-25 / EX-52）。
	// 处置是「高亮定位（里程 + 两个高程）」而不是直接丢弃——所以要带上反向段的
	// 里程区间与前后两个坡度，用户才知道去核哪一个点。
	CodeGradeNonMono = 70006
	// 70007：腰线段坡度超出常规（ALG-25 / EX-52）。**仅警告不阻断**：
	// 现场确有 16% 的斜坡道，一刀切拦下来会逼着用户改数据造假。
	CodeGradeSlope = 70007
	// 70008：存在交叠但未裁剪就计量（ALG-24 / EX-56）。
	// M5-4 时注释里写"70006~70008 设计未定义"是看漏了 8.6 的算法汇总表——
	// 70008 在 ALG-24 那一行明确给出，含义是"拒绝出量并列出交叠巷道"。
	CodeClipNotClipped = 70008
	// 70009：断面参数非法（ALG-20 步骤 1「失败报 70009 并指出字段」）。
	// 取值来自设计 8.6，70006~70008 设计未定义，不占位以免以后撞号。
	CodeSectionParam = 70009 // 断面参数非法（B / h₁ / f / B₂ / arc_segments 越界）
	// 70010：SFCGAL 布尔失败 / 合并前后体积交叉校验超 0.1% / 合并后自交（ALG-22）。
	// CGAL 在退化输入下会静默给错，所以这个码的含义是「布尔算出来的东西不可信」——
	// 用户改参数修不好，必须保留原实体并回传 SFCGAL 的错误信息。
	CodeSolidBooleanFail = 70010
	// 70011：裁剪后体积 ≤ 0 / SFCGAL 差集失败（ALG-24）。
	// 「交叠实体把目标整个吃掉」在数值上就是 0，而那几乎不可能是真实巷道，
	// 多半是两条实体被错误地指着同一段断面。保留原实体，不落裁剪结果。
	CodeClipEmpty = 70011
	// 70014：只有一个出口（疑似盲巷道）。**告警不阻断**——盲巷道是合法存在。
	// 设计把它单列一个码，是为了让前端能区分"要处理的错"和"看一眼就行的提示"。
	CodeSingleExit = 70014
	// 70015：三列不闭合 |before − clip − after| > 0.01（ALG-24 C1）。
	// 这条是**实现错误**而不是数据错误：同一份几何算三遍体积不可能对不上，
	// 对不上说明差集和求交用了不同的实体（比如串了 target/overlap）。
	CodeClipMismatch = 70015
	// 70012：腰线点不在同一条坡度线上（残差超限，ALG-25 / 8.9.2 新增）。
	// 拒绝保存：这条几乎只有一个原因——抄点抄错一位。放它过去，整条巷道的
	// 工程量、排水方向、运输能力全部跟着错，而图形看起来完全正常。
	CodeGradeResidual = 70012
)

// 80xxx 报表出图
const (
	CodeTplMissingCol = 80001 // 模板缺必需列 / 图框缺图签字段映射
	CodeColAsText     = 80002 // 数值列被识别为文本
	CodeExportNotPass = 80003 // 出图前体检未通过
	// 80004：图幅 + 比例装不下这批要素（设计 7.3.32）。
	// 定 400 而非 409：409 的语义是"改状态后可重试"，而"图幅装不下"只能改参数
	// （换大图幅或改小比例），是输入不对。
	CodeFrameUnsupported = 80004
	// 80005：DXF 生成超时（> 30 s，设计 7.3.33 定 504，全表唯一一处）。
	// 严格说 504 指网关超时、本系统没有反向代理；但这里是"上游耗时太长"的语义，
	// 前端据此提示"任务可重试"而不是"服务挂了"，比 500 更有指向性。
	CodeDrawTimeout = 80005
)

// 90xxx 任务与文件
const (
	CodeTaskNotFound   = 90001 // 任务不存在
	CodeTaskNoCancel   = 90002 // 任务不可取消
	CodeIdempotentHit  = 90003 // 幂等冲突
	CodeFileTooBig     = 90004 // 文件超限
	CodeStorageUnavail = 90005 // 存储不可用
	CodeFileChecksum   = 90006 // 文件校验失败（附录 A.9 / EX-10：上传中断或 sha256 不符）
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
		// 10004：路由没注册。必须给 404——前端据此提示「后端二进制是旧的」，
		// 走 400 会被误读成「参数填错了」，排查方向直接跑偏。
		if code == CodeAPINotFound {
			return http.StatusNotFound
		}
		// 10005：非法状态迁移 / 状态已被他人改变（设计 6.8.3 统一码）。
		// 给 409 而不是 400——前端据此提示「刷新后重试」，
		// 400 会被读成"你参数填错了"，而实际是别人先动了这一行。
		if code == CodeStateConflict {
			return http.StatusConflict
		}
		// 10006/10007：都是"当前数据状态下不允许这么改"——用户名被人占了、
		// 这么改会让系统没人能管理。给 409 让前端提示"换个名字 / 先给别人授权"，
		// 400 会被读成"你表单填错了"，而表单一点问题都没有。
		if code == CodeUserDup || code == CodeLastAdmin {
			return http.StatusConflict
		}
		return http.StatusBadRequest
	case code == CodeUnauthenticated, code == CodeTokenExpired, code == CodeTokenRevoked:
		return http.StatusUnauthorized
	case code == CodeAccountLocked:
		return http.StatusLocked // 423
	case code >= 20000 && code < 30000:
		return http.StatusForbidden
	// 30xxx 项目与坐标系：按设计 T624 逐条映射。
	// 不能走「默认 404」——坐标系被引用、单位方案缺行都是「状态冲突」，
	// 前端要据此弹「新建版本 / 补系数行」，404 会让它当成资源不存在。
	case code == CodeNoCRS, code == CodeCRSInUse, code == CodeNoUnit,
		code == CodeKnownPtDup, code == CodeCodeRuleBad:
		return http.StatusConflict // 409
	// 40005：版本已锁定是"状态冲突"而不是"资源不存在"——前端据此提示"提交新版本"（EX-21）。
	case code == CodeVersionLocked:
		return http.StatusConflict // 409
	case code >= 30000 && code < 31000:
		return http.StatusBadRequest // 30003/30600~30602/30604~30606
	// 40006：导入/上传格式不支持，是「文件本身不对」而不是「找不到东西」，
	// 40xxx 段默认落到 404 会让前端把「另存为 xlsx」的提示当成资源不存在（附录 A.9 正文按 400）。
	// 40007/40010~40016/40030~40037 同理：都是「数据本身不对」的校验类错误，
	// 前端要据此弹「改哪一行 / 补什么」，走 404 会让它当成资源不存在。
	case code == CodeImportUnsup, code == CodeMapNoCol,
		code == CodeTrajOverHole, code == CodeLithBad, code == CodeAssayDup,
		code == CodeNoDensity, code == CodeDepthReverse, code == CodeLayerUnmapped,
		code == CodeCheckBlock, code == CodeRollbackBad, code == CodeTopgradeRatio,
		code == CodeCompositeTail, code == CodeTrajNoSample, code == CodeCompositeFail,
		code == CodeTopgradeNone, code == CodeDensityRange:
		return http.StatusBadRequest
	// 50xxx 储量（M3）：全部是「状态冲突 / 输入不对」，不是「资源不存在」。
	// 走进默认的 404 会让前端把「指标组合非法」当成方案被删了。
	//
	// 50002（面积与厚度不配套）/ 50003（块段未全覆盖）/ 50022（三对体积不一致）
	// 三个按设计 T626 归 400：它们的处置动作都是「改参数重算」，不是「换个对象」。
	// 50031（计算链不可用）留在 409：缺单位方案属于「当前状态不具备条件」，
	// 前端要据此弹「去项目设置补系数」，与「参数填错」是两条不同的引导。
	case code == CodeCutoffBad, code == CodeSegmentOverlap,
		code == CodeInputChanged, code == CodeExtrapOver,
		code == CodeNotApproved, code == CodeSegOpen, code == CodeSectionOpen,
		code == CodeChainUnusable:
		return http.StatusConflict // 409
	case code == CodeGeomBad, code == CodeAreaThickBad,
		code == CodeBlockGap, code == CodeVolumePairBad, code == CodeCategoryEmpty:
		return http.StatusBadRequest // 400：改参数重算即可
	case code == CodeSumMismatch:
		// 分类别之和与总量对不上，只可能是本模块汇总逻辑出错，不是用户输入问题。
		// 给 500 而不是 400，是为了让前端与日志都别把锅甩给用户。
		return http.StatusInternalServerError
	// 断面法 / 棱柱法 / 两法对比（M3 主线3）。
	//
	// 400 组：处置动作都是「改数据后重算」——重画轮廓、补断面、填说明、改公式理由、
	// 检查块段边界。给 404 会让前端把「断面自交」当成断面被删了。
	case code == CodeSectionSelfInt, code == CodeSectionTooFew,
		code == CodeDiffNoNote, code == CodeFormulaNoReason,
		code == CodePrismNoOverlap, code == CodeVertexUnpaired:
		return http.StatusBadRequest // 400
	// 500 组：逐段累计对不上总集成、与 SFCGAL 交叉校验超差——都是实现或数据
	// 层面的不一致，用户改参数也修不好，必须由实施排查。
	case code == CodeItemSumBad, code == CodeVolumeCheckBad:
		return http.StatusInternalServerError // 500
	// 50030：四同校验失败是「当前状态不具备可比条件」，
	// 前端要据此引导「先统一口径再算」，与「参数填错」是两条不同的路。
	case code == CodeCompareScopeBad:
		return http.StatusConflict // 409
	// 50010：无审批权限（EX-41）。设计 7.1.10 明确按 403 处理——
	// 不是"参数错"也不是"状态冲突"，是这个人不该点这个按钮。
	case code == CodeNoApprovePerm:
		return http.StatusForbidden // 403
	// 60xxx 表面模型：全部是"输入不满足构网条件，改数据/改参数重算"，
	// 走默认 404 会让前端把"点数超限"当成 DTM 不存在。
	case code == CodeDtmTooMany, code == CodeDtmHole,
		code == CodeExprSyntax, code == CodeDtmNoOverlap,
		code == CodeImportParse, code == CodeLayerSemantic,
		code == CodeLayerSum, code == CodeVolumeSampleGap,
		code == CodeVolumeCross:
		return http.StatusBadRequest
	// 70xxx 测量与巷道：整段都是"改数据 / 改参数重做"，不是"资源不存在"。
	//
	// 断面未闭合、步距非单调、实体自交、断面数不足、参数越界——处置动作全是
	// 让用户回去改输入。落进默认的 404 会让前端把"轮廓没闭合"读成"断面被删了"，
	// 60xxx 已经踩过同一个坑（见上面那段注释），这里整段显式给 400。
	case code >= 70000 && code < 71000:
		return http.StatusBadRequest
	// 80xxx 报表出图（M6）：80001/80002/80004 是"输入/模板不对"→400；
	// 80003 是"先把体检问题处理掉"→409（改的是数据状态，不是参数）；
	// 80005 是唯一一处 504（任务耗时超上限，可重试）。
	case code == CodeTplMissingCol, code == CodeColAsText, code == CodeFrameUnsupported:
		return http.StatusBadRequest // 400
	case code == CodeExportNotPass:
		return http.StatusConflict // 409
	case code == CodeDrawTimeout:
		return http.StatusGatewayTimeout // 504
	// 90xxx 任务与文件：按设计附录 A.9 逐条映射，不能一律 503
	case code == CodeTaskNotFound:
		return http.StatusNotFound // 404
	case code == CodeTaskNoCancel:
		return http.StatusConflict // 409
	case code == CodeIdempotentHit:
		return http.StatusOK // 200（幂等复用不算错误）
	case code == CodeFileTooBig:
		return http.StatusRequestEntityTooLarge // 413
	case code == CodeStorageUnavail:
		return http.StatusServiceUnavailable // 503
	case code == CodeFileChecksum:
		return http.StatusBadRequest // 400（重传即可，不是服务端故障）
	case code >= 90000:
		return http.StatusServiceUnavailable
	}
	// 30xxx~80xxx：默认按 404 处理，避免探测存在性；状态冲突用 409（调用方按需覆盖）
	return http.StatusNotFound
}
