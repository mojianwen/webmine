// version_model.go 储量成果版本（M3 主线4，表 57/80 res_reserve_version）。
//
// 依据《webMine 系统概要设计说明书》：
//   - 5.5 表 57 res_reserve_version
//   - 6.6.4 SF-18 储量成果审批与发布（单级）
//   - 6.8.1 状态字段表 / 6.8.2 状态图 / 6.8.3 迁移实现的三条纪律
//   - 7.2.5 API-119~API-124（页面 PG-45）
//
// 这一层只放"数据长什么样"和"哪些状态之间可以走"，不含任何 SQL 与业务判断：
// 状态迁移的合法性在 versionCanTransition（纯函数，可单测），
// 真正的迁移在 version_repo.go 的 Transition（一条 UPDATE + 守卫 + 副作用 + 审计，同事务）。
package reserve

import "time"

// ===== 状态与枚举 =====

// 成果版本状态（DB ck_rv_status 限定的五个值）。
const (
	VersionStatusDraft     = "draft"     // 汇总完成，可反复重算
	VersionStatusSubmitted = "submitted" // 已提交，等审批
	VersionStatusApproved  = "approved"  // 审批通过，可发布
	VersionStatusPublished = "published" // 已发布，只读，可对外导出
	VersionStatusObsolete  = "obsolete"  // 被新版本取代或项目归档
)

// 计算路径（DB ck_rv_method 限定）。
const (
	CalcMethodBlock   = "block"
	CalcMethodSection = "section"
	CalcMethodBoth    = "both"
)

// 审计动作名（写 sys_audit_log.action）。
const (
	auditVersionCreate  = "reserve_version.create"
	auditVersionSubmit  = "reserve_version.submit"
	auditVersionApprove = "reserve_version.approve"
	auditVersionReject  = "reserve_version.reject"
	auditVersionPublish = "reserve_version.publish"
)

// VersionStatusText 状态中文名（前端 Badge 与错误文案共用一套措辞）。
func VersionStatusText(s string) string {
	switch s {
	case VersionStatusDraft:
		return "草稿"
	case VersionStatusSubmitted:
		return "待审批"
	case VersionStatusApproved:
		return "已审批"
	case VersionStatusPublished:
		return "已发布"
	case VersionStatusObsolete:
		return "已作废"
	default:
		return s
	}
}

// CalcMethodText 计算路径中文名。
func CalcMethodText(m string) string {
	switch m {
	case CalcMethodBlock:
		return "块段法"
	case CalcMethodSection:
		return "断面法"
	case CalcMethodBoth:
		return "两法"
	default:
		return m
	}
}

// versionTransitions 状态迁移白名单（与 6.8.2 状态图逐条对应）。
//
// 为什么用白名单而不是黑名单：状态机一旦允许"任何状态都能改"，第一次
// 出问题就是已发布的成果被改回草稿而没人发现。未声明的迁移一律禁止。
//
//	draft     → submitted            提交审批
//	submitted → approved | draft     通过 / 驳回（驳回记意见，回草稿可重算）
//	approved  → published | obsolete 发布 / 被新版本取代
//	published → obsolete             项目归档
//	obsolete  → （终态，只能新建版本）
var versionTransitions = map[string][]string{
	VersionStatusDraft:     {VersionStatusSubmitted},
	VersionStatusSubmitted: {VersionStatusApproved, VersionStatusDraft},
	VersionStatusApproved:  {VersionStatusPublished, VersionStatusObsolete},
	VersionStatusPublished: {VersionStatusObsolete},
	VersionStatusObsolete:  {},
}

// versionCanTransition 判定一条迁移是否在状态图的边上。
func versionCanTransition(from, to string) bool {
	for _, allow := range versionTransitions[from] {
		if allow == to {
			return true
		}
	}
	return false
}

// ===== 表映射 =====

// ReserveVersion 储量成果版本。
//
// 关于 total_volume / total_tonnage / avg_grades / metal_mass 存哪一套：
// 表里只有一套字段，而 calc_method='both' 时有块段法与断面法两套数值。
// 口径定为**块段法为主**（与两法对比的差异率分子一致：差异率 = (块段−断面)/断面，
// 块段法是提交口径、断面法是校核口径），断面法的完整数值不落这一层，
// 由 API-120 详情接口按 section_chain_id 实时取——避免同一份数据存两遍后对不上。
type ReserveVersion struct {
	ID              int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID          int64      `gorm:"column:mine_id" json:"mineId"`
	ProjectID       int64      `gorm:"column:project_id" json:"projectId"`
	Code            string     `gorm:"column:code" json:"code"`
	Name            string     `gorm:"column:name" json:"name"`
	VersionNo       int        `gorm:"column:version_no" json:"versionNo"`
	CalcMethod      string     `gorm:"column:calc_method" json:"calcMethod"`
	BlockChainID    *int64     `gorm:"column:block_chain_id" json:"blockChainId"`
	SectionChainID  *int64     `gorm:"column:section_chain_id" json:"sectionChainId"`
	TotalVolume     *float64   `gorm:"column:total_volume" json:"totalVolume"`
	TotalTonnage    *float64   `gorm:"column:total_tonnage" json:"totalTonnage"`
	AvgGrades       []byte     `gorm:"column:avg_grades" json:"-"`
	MetalMass       []byte     `gorm:"column:metal_mass" json:"-"`
	CategorySummary []byte     `gorm:"column:category_summary" json:"-"`
	Status          string     `gorm:"column:status" json:"status"`
	SubmittedBy     *int64     `gorm:"column:submitted_by" json:"submittedBy"`
	SubmittedAt     *time.Time `gorm:"column:submitted_at" json:"submittedAt"`
	ApprovedBy      *int64     `gorm:"column:approved_by" json:"approvedBy"`
	ApprovedAt      *time.Time `gorm:"column:approved_at" json:"approvedAt"`
	ApproveComment  *string    `gorm:"column:approve_comment" json:"approveComment"`
	PublishedAt     *time.Time `gorm:"column:published_at" json:"publishedAt"`
	IsReadonly      bool       `gorm:"column:is_readonly" json:"isReadonly"`
	CreatedAt       time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt       time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy       int64      `gorm:"column:created_by" json:"-"`
	UpdatedBy       int64      `gorm:"column:updated_by" json:"-"`
	DeletedAt       *time.Time `gorm:"column:deleted_at" json:"-"`
	Version         int        `gorm:"column:version;not null;default:1" json:"version"`
}

// TableName 固定表名。
func (ReserveVersion) TableName() string { return "res_reserve_version" }

// ===== 视图 =====

// VersionListRow 列表项（PG-45 顶部：成果编号 / 名称 / 计算路径 / 状态 / 吨位）。
type VersionListRow struct {
	ID           int64      `gorm:"column:id" json:"id"`
	Code         string     `gorm:"column:code" json:"code"`
	Name         string     `gorm:"column:name" json:"name"`
	VersionNo    int        `gorm:"column:version_no" json:"versionNo"`
	CalcMethod   string     `gorm:"column:calc_method" json:"calcMethod"`
	Status       string     `gorm:"column:status" json:"status"`
	TotalVolume  *float64   `gorm:"column:total_volume" json:"totalVolume"`
	TotalTonnage *float64   `gorm:"column:total_tonnage" json:"totalTonnage"`
	IsReadonly   bool       `gorm:"column:is_readonly" json:"isReadonly"`
	SubmittedAt  *time.Time `gorm:"column:submitted_at" json:"submittedAt"`
	ApprovedAt   *time.Time `gorm:"column:approved_at" json:"approvedAt"`
	PublishedAt  *time.Time `gorm:"column:published_at" json:"publishedAt"`
	CreatedAt    time.Time  `gorm:"column:created_at" json:"createdAt"`
	Version      int        `gorm:"column:version" json:"version"`
}

// MethodSummary 单条计算链的汇总（块段法或断面法）。
//
// 两法都按同一形状返回，页面才能并排显示而不写两套渲染分支。
// CategorySummary 用 []CategoryAmount 而不是 map：分类别表要同时显示
// 体积、吨位、金属量与段数，map 装不下四项，前端就得回头再查一次。
type MethodSummary struct {
	ChainID         int64              `json:"chainId"`
	Method          string             `json:"method"`
	SegmentCount    int                `json:"segmentCount"`
	TotalVolume     float64            `json:"totalVolume"`
	TotalTonnage    *float64           `json:"totalTonnage"`
	AvgGrades       map[string]float64 `json:"avgGrades"`
	MetalMass       map[string]float64 `json:"metalMass"`
	CategorySummary []CategoryAmount   `json:"categorySummary"`
	ExtrapVolume    *float64           `json:"extrapVolume,omitempty"`
	ExtrapRatio     *float64           `json:"extrapRatio,omitempty"`
	// GradeFallback 断面法的品位口径回落到"矿段长度加权"时为 true（res_section 无品位列）。
	GradeFallback bool `json:"gradeFallback,omitempty"`
}

// VersionApproval 审批留痕（PG-45 底部"审批信息"区）。
type VersionApproval struct {
	SubmittedBy     *int64     `json:"submittedBy"`
	SubmittedByName string     `json:"submittedByName"`
	SubmittedAt     *time.Time `json:"submittedAt"`
	ApprovedBy      *int64     `json:"approvedBy"`
	ApprovedByName  string     `json:"approvedByName"`
	ApprovedAt      *time.Time `json:"approvedAt"`
	ApproveComment  string     `json:"approveComment"`
	PublishedAt     *time.Time `json:"publishedAt"`
}

// VersionDetail API-120 响应：版本本体 + 两法汇总 + 审批信息 + 可导出判定。
type VersionDetail struct {
	ReserveVersion
	AvgGradesMap    map[string]float64 `json:"avgGrades"`
	MetalMassMap    map[string]float64 `json:"metalMass"`
	CategorySummary []CategoryAmount   `json:"categorySummary"`
	BlockSummary    *MethodSummary     `json:"blockSummary"`
	SectionSummary  *MethodSummary     `json:"sectionSummary"`
	Approval        VersionApproval    `json:"approval"`
	Export          ExportDecision     `json:"export"`
	// CanSubmit/CanApprove/CanPublish 由服务端算好，前端不要自己推状态机。
	CanSubmit  bool `json:"canSubmit"`
	CanApprove bool `json:"canApprove"`
	CanPublish bool `json:"canPublish"`
}

// ExportDecision API-124 可导出判定。
//
// BR-14 / EX-38：未审批导出**不报错**，只加水印并提示。
// 所以这里没有 error 字段，只有"能不能导出"与"要不水印"。
type ExportDecision struct {
	Exportable    bool   `json:"exportable"`
	WithWatermark bool   `json:"withWatermark"`
	WatermarkText string `json:"watermarkText"`
	Reason        string `json:"reason"`
}
