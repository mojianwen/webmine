// Package reserve 圈矿与储量模块（M3）：指标、矿段、块段、断面、两法、成果。
//
// 依据《webMine 系统概要设计说明书》：
//   - 5.5 表 43~58（res_* 十六张表的结构与约束）
//   - C.3 功能清单 F-C01~F-C17
//   - 8.3 ALG-08~ALG-15（圈矿、体重、三厚度、剖面面积、断面法四公式、两法对比）
//   - 7.2.5 M3 接口 28 条（API-097~API-124）
//
// 分层与 M1/M2 完全一致：
//
//	model（表映射）→ repo（数据访问）→ service（业务规则）→ http（接入）。
//
// 跨模块只暴露 Service 的方法，不暴露 repo 与 model 的原始行。
package reserve

import (
	"time"
)

// ===== 表 43/80 res_cutoff_scheme 圈矿方案 =====

// CutoffScheme 工业指标方案（F-C01）。
//
// 一个方案是一整套指标：边界品位、最低工业品位、最小可采厚度、夹石剔除厚度、
// 矿体倾角、厚度口径、投影方式、体重取值方式。方案 ID 必须写进计算链（BR-01），
// 否则"这个储量是按什么指标算的"就说不清。
type CutoffScheme struct {
	ID                        int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID                    int64      `gorm:"column:mine_id" json:"mineId"`
	ProjectID                 int64      `gorm:"column:project_id" json:"projectId"`
	Code                      string     `gorm:"column:code" json:"code"`
	Name                      string     `gorm:"column:name" json:"name"`
	ElementCode               string     `gorm:"column:element_code" json:"elementCode"`
	CutoffGrade               float64    `gorm:"column:cutoff_grade" json:"cutoffGrade"`
	IndustrialGrade           *float64   `gorm:"column:industrial_grade" json:"industrialGrade"`
	MinMinableThickness       float64    `gorm:"column:min_minable_thickness" json:"minMinableThickness"`
	WastePartingThickness     float64    `gorm:"column:waste_parting_thickness" json:"wastePartingThickness"`
	MaxInternalWasteThickness float64    `gorm:"column:max_internal_waste_thickness" json:"maxInternalWasteThickness"`
	MinableByMerge            bool       `gorm:"column:minable_by_merge" json:"minableByMerge"`
	OreDip                    float64    `gorm:"column:ore_dip" json:"oreDip"`
	ThicknessType             string     `gorm:"column:thickness_type" json:"thicknessType"`
	ProjectionType            string     `gorm:"column:projection_type" json:"projectionType"`
	DensityMode               string     `gorm:"column:density_mode" json:"densityMode"`
	DensityValue              *float64   `gorm:"column:density_value" json:"densityValue"`
	DensitySampleCount        *int       `gorm:"column:density_sample_count" json:"densitySampleCount"`
	IsCurrent                 bool       `gorm:"column:is_current" json:"isCurrent"`
	Preview                   []byte     `gorm:"column:preview" json:"-"`
	CreatedAt                 time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt                 time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy                 int64      `gorm:"column:created_by" json:"-"`
	UpdatedBy                 int64      `gorm:"column:updated_by" json:"-"`
	DeletedAt                 *time.Time `gorm:"column:deleted_at" json:"-"`
	// default:1 让 GORM 在零值时省略该列，交给 DB 默认值——否则新行写成 version=0，
	// 乐观锁从 0 起跳：第一次改看起来没变化、第二次撞不上（集成测试踩过）。
	Version int     `gorm:"column:version;not null;default:1" json:"version"`
	Remark  *string `gorm:"column:remark" json:"remark"`
}

// TableName 固定表名。
func (CutoffScheme) TableName() string { return "res_cutoff_scheme" }

// ===== 表 44/80 res_cutoff_item 指标分区分项 =====

// CutoffItem 指标分区分项（F-C01 规则④）：同一方案内按中段/岩性差异化取指标，
// 空值表示继承方案默认值。
type CutoffItem struct {
	ID                    int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID                int64     `gorm:"column:mine_id" json:"mineId"`
	CutoffSchemeID        int64     `gorm:"column:cutoff_scheme_id" json:"cutoffSchemeId"`
	ZoneDim               string    `gorm:"column:zone_dim" json:"zoneDim"`
	ZoneCode              string    `gorm:"column:zone_code" json:"zoneCode"`
	CutoffGrade           *float64  `gorm:"column:cutoff_grade" json:"cutoffGrade"`
	IndustrialGrade       *float64  `gorm:"column:industrial_grade" json:"industrialGrade"`
	MinMinableThickness   *float64  `gorm:"column:min_minable_thickness" json:"minMinableThickness"`
	WastePartingThickness *float64  `gorm:"column:waste_parting_thickness" json:"wastePartingThickness"`
	OreDip                *float64  `gorm:"column:ore_dip" json:"oreDip"`
	DensityValue          *float64  `gorm:"column:density_value" json:"densityValue"`
	CreatedAt             time.Time `gorm:"column:created_at" json:"createdAt"`
}

// TableName 固定表名。
func (CutoffItem) TableName() string { return "res_cutoff_item" }

// ===== 表 45/80 res_segment 矿段 =====

// Segment 矿段（F-C02~C05 的落点）。
//
// 注意 depth_range 与 seg_length 是**数据库生成列**：
//   - depth_range 是 numrange（GORM 无法映射），刻意不放进结构体；
//   - seg_length 只读（gorm:"->"），插入时由 PG 自己算，写进去会报错。
type Segment struct {
	ID               int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID           int64      `gorm:"column:mine_id" json:"mineId"`
	ProjectID        int64      `gorm:"column:project_id" json:"projectId"`
	DatasetVersionID int64      `gorm:"column:dataset_version_id" json:"datasetVersionId"`
	CutoffSchemeID   int64      `gorm:"column:cutoff_scheme_id" json:"cutoffSchemeId"`
	HoleID           int64      `gorm:"column:hole_id" json:"holeId"`
	SegmentNo        string     `gorm:"column:segment_no" json:"segmentNo"`
	DepthFrom        float64    `gorm:"column:depth_from" json:"depthFrom"`
	DepthTo          float64    `gorm:"column:depth_to" json:"depthTo"`
	SegLength        float64    `gorm:"column:seg_length;->" json:"segLength"`
	Grades           []byte     `gorm:"column:grades" json:"-"`
	WasteLength      float64    `gorm:"column:waste_length" json:"wasteLength"`
	LithCode         *string    `gorm:"column:lith_code" json:"lithCode"`
	ReserveCategory  string     `gorm:"column:reserve_category" json:"reserveCategory"`
	IsBelowCutoff    bool       `gorm:"column:is_below_cutoff" json:"isBelowCutoff"`
	DelineateMode    string     `gorm:"column:delineate_mode" json:"delineateMode"`
	IsManual         bool       `gorm:"column:is_manual" json:"isManual"`
	ManualReason     *string    `gorm:"column:manual_reason" json:"manualReason"`
	Status           string     `gorm:"column:status" json:"status"`
	CreatedAt        time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt        time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy        int64      `gorm:"column:created_by" json:"-"`
	UpdatedBy        int64      `gorm:"column:updated_by" json:"-"`
	DeletedAt        *time.Time `gorm:"column:deleted_at" json:"-"`
	// 见 CutoffScheme.Version 的说明：default:1 是新行拿到 version=1 的关键。
	Version int `gorm:"column:version;not null;default:1" json:"version"`
}

// TableName 固定表名。
func (Segment) TableName() string { return "res_segment" }

// ===== 表 46/80 res_segment_evidence 矿段理由链（append-only）=====

// SegmentEvidenceRow 矿段理由链：每条矿段必须能回溯到触发它的样品（BR-01）。
type SegmentEvidenceRow struct {
	ID         int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID     int64     `gorm:"column:mine_id" json:"mineId"`
	SegmentID  int64     `gorm:"column:segment_id" json:"segmentId"`
	Seq        int       `gorm:"column:seq" json:"seq"`
	Kind       string    `gorm:"column:kind" json:"kind"`
	SampleNo   *string   `gorm:"column:sample_no" json:"sampleNo"`
	DepthFrom  *float64  `gorm:"column:depth_from" json:"depthFrom"`
	DepthTo    *float64  `gorm:"column:depth_to" json:"depthTo"`
	GradeValue *float64  `gorm:"column:grade_value" json:"gradeValue"`
	RuleValue  *float64  `gorm:"column:rule_value" json:"ruleValue"`
	Reason     string    `gorm:"column:reason" json:"reason"`
	CreatedAt  time.Time `gorm:"column:created_at" json:"createdAt"`
}

// TableName 固定表名。
func (SegmentEvidenceRow) TableName() string { return "res_segment_evidence" }

// ===== 常量 =====

// 圈定方式（与 ck_segment_mode 一致）。
const (
	ModeGrade     = "grade"
	ModeLithology = "lithology"
	ModeCombined  = "combined"
	ModeManual    = "manual"
)

// 矿段状态（与 ck_segment_status 一致）。
const (
	SegmentValid      = "valid"
	SegmentSuperseded = "superseded"
	SegmentObsolete   = "obsolete"
)

// 储量类别（与 ck_segment_category 一致）。
const (
	CategoryMeasured  = "measured"
	CategoryIndicated = "indicated"
	CategoryInferred  = "inferred"
)

// 覆盖策略（API-100 overwritePolicy）。
const (
	OverwriteSupersede = "supersede"
	OverwriteReject    = "reject"
)
