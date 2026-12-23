// Package geo 地质数据模块（M2）：数据集版本、钻孔五表、导入、体检、治理、导出。
//
// 依据《webMine 系统概要设计说明书》：
//   - 5.4 表 25~42（geo_* 十八张表的结构与约束）
//   - C.2 功能清单 F-B01~F-B18
//   - 3.3.1 M2 对外服务接口签名
//
// 分层与 M1（internal/project）完全一致：
//
//	model（表映射）→ repo（数据访问）→ service（业务规则）→ http（接入）。
//
// 跨模块只暴露 Service 的方法，不暴露 repo 与 model 的原始行。
package geo

import (
	"database/sql/driver"
	"encoding/json"
	"strings"
	"time"

	"github.com/daoyuntech/webmine/pkg/geom"
)

// StringSlice 映射 PostgreSQL 的 varchar[]（如 element_codes）。
//
// GORM 无法直接序列化 Go 的 []string 到 PG 数组，这里用 PG 数组的文本格式
// {Au,Ag,Cu} 做 driver.Valuer / sql.Scanner，避免引入 lib/pq 的 pq.Array。
type StringSlice []string

// Value 序列化为 PG 数组文本格式 {a,b,c}。
func (s StringSlice) Value() (driver.Value, error) {
	if len(s) == 0 {
		return "{}", nil
	}
	// 元素可能含特殊字符时需转义；元素代号限定字母数字，直接逗号连接即可。
	return "{" + strings.Join(s, ",") + "}", nil
}

// Scan 从 PG 数组文本格式反序列化。
func (s *StringSlice) Scan(v any) error {
	switch x := v.(type) {
	case nil:
		*s = StringSlice{}
		return nil
	case []byte:
		return s.parse(string(x))
	case string:
		return s.parse(x)
	default:
		return nil
	}
}

func (s *StringSlice) parse(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		*s = StringSlice{}
		return nil
	}
	raw = strings.TrimPrefix(raw, "{")
	raw = strings.TrimSuffix(raw, "}")
	parts := strings.Split(raw, ",")
	out := make(StringSlice, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	*s = out
	return nil
}

// ===== 表 25/80 geo_dataset 数据集 =====

// Dataset 数据集：一矿一钻孔库的容器，含元素清单与当前版本指针。
type Dataset struct {
	ID               int64       `gorm:"column:id;primaryKey" json:"id"`
	MineID           int64       `gorm:"column:mine_id" json:"mineId"`
	ProjectID        *int64      `gorm:"column:project_id" json:"projectId"`
	Code             string      `gorm:"column:code" json:"code"`
	Name             string      `gorm:"column:name" json:"name"`
	DatasetType      string      `gorm:"column:dataset_type" json:"datasetType"`
	ElementCodes     StringSlice `gorm:"column:element_codes" json:"elementCodes"`
	PrimaryElement   *string     `gorm:"column:primary_element" json:"primaryElement"`
	CurrentVersionID *int64      `gorm:"column:current_version_id" json:"currentVersionId"`
	CollarCount      int         `gorm:"column:collar_count" json:"collarCount"`
	SampleCount      int         `gorm:"column:sample_count" json:"sampleCount"`
	TotalLength      float64     `gorm:"column:total_length" json:"totalLength"`
	CreatedAt        time.Time   `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt        time.Time   `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy        int64       `gorm:"column:created_by" json:"-"`
	UpdatedBy        int64       `gorm:"column:updated_by" json:"-"`
	DeletedAt        *time.Time  `gorm:"column:deleted_at" json:"-"`
	Version          int         `gorm:"column:version" json:"version"`
	Remark           *string     `gorm:"column:remark" json:"remark"`
}

// TableName 固定表名。
func (Dataset) TableName() string { return "geo_dataset" }

// ===== 表 26/80 geo_dataset_version 数据集版本 =====

// DatasetVersion 数据集版本：版本号单调递增、不跳号不复用（BR-02）。
type DatasetVersion struct {
	ID          int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID      int64      `gorm:"column:mine_id" json:"mineId"`
	DatasetID   int64      `gorm:"column:dataset_id" json:"datasetId"`
	VersionNo   int        `gorm:"column:version_no" json:"versionNo"`
	ChangeSeq   int64      `gorm:"column:change_seq" json:"changeSeq"`
	Summary     []byte     `gorm:"column:summary;type:jsonb" json:"summary"`
	Note        string     `gorm:"column:note" json:"note"`
	Status      string     `gorm:"column:status" json:"status"`
	CommittedBy int64      `gorm:"column:committed_by" json:"-"`
	CommittedAt time.Time  `gorm:"column:committed_at;default:now()" json:"committedAt"`
	LockedAt    *time.Time `gorm:"column:locked_at" json:"lockedAt"`
	IsUsed      bool       `gorm:"column:is_used" json:"isUsed"`
}

// TableName 固定表名。
func (DatasetVersion) TableName() string { return "geo_dataset_version" }

// ===== 表 28/80 geo_hole 钻孔孔口（五表之主表）=====

// Hole 钻孔孔口。collar 为 SRID=0 的 PointZ（矿山当前坐标系 E/N/Z）。
type Hole struct {
	ID               int64       `gorm:"column:id;primaryKey" json:"id"`
	MineID           int64       `gorm:"column:mine_id" json:"mineId"`
	DatasetID        int64       `gorm:"column:dataset_id" json:"datasetId"`
	HoleNo           string      `gorm:"column:hole_no" json:"holeNo"`
	HoleType         string      `gorm:"column:hole_type" json:"holeType"`
	Collar           geom.PointZ `gorm:"column:collar" json:"collar"`
	DepthMax         float64     `gorm:"column:depth_max" json:"depthMax"`
	Azimuth          float64     `gorm:"column:azimuth" json:"azimuth"`
	Dip              float64     `gorm:"column:dip" json:"dip"`
	TrajectoryMethod string      `gorm:"column:trajectory_method" json:"trajectoryMethod"`
	DrilledAt        *time.Time  `gorm:"column:drilled_at" json:"drilledAt"`
	FinalLithCode    *string     `gorm:"column:final_lith_code" json:"finalLithCode"`
	LevelID          *int64      `gorm:"column:level_id" json:"levelId"`
	IsOutOfRange     bool        `gorm:"column:is_out_of_range" json:"isOutOfRange"`
	OutOfRangeNote   *string     `gorm:"column:out_of_range_note" json:"outOfRangeNote"`
	DataVer          int         `gorm:"column:data_ver" json:"dataVer"`
	CreatedAt        time.Time   `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt        time.Time   `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy        int64       `gorm:"column:created_by" json:"-"`
	UpdatedBy        int64       `gorm:"column:updated_by" json:"-"`
	DeletedAt        *time.Time  `gorm:"column:deleted_at" json:"-"`
	Version          int         `gorm:"column:version" json:"version"`
}

// TableName 固定表名。
func (Hole) TableName() string { return "geo_hole" }

// ===== 表 29/80 geo_hole_survey 测斜 =====

// HoleSurvey 测斜点：测点深度 + 方位 + 倾角，深度严格递增且不超过孔深。
//
// Source 区分实测与推算（迁移 0019 加）：measured=实测 / estimated=按孔形推算 / design=设计轨迹。
// 推算点不得当成实测成果用于储量报告，质量报告与界面都按来源分开计。
type HoleSurvey struct {
	ID        int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID    int64     `gorm:"column:mine_id" json:"mineId"`
	HoleID    int64     `gorm:"column:hole_id" json:"holeId"`
	Depth     float64   `gorm:"column:depth" json:"depth"`
	Azimuth   float64   `gorm:"column:azimuth" json:"azimuth"`
	Dip       float64   `gorm:"column:dip" json:"dip"`
	Source    string    `gorm:"column:source" json:"source"`
	Note      *string   `gorm:"column:note" json:"note"`
	CreatedAt time.Time `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt time.Time `gorm:"column:updated_at" json:"updatedAt"`
}

// TableName 固定表名。
func (HoleSurvey) TableName() string { return "geo_hole_survey" }

// ===== 表 30/80 geo_sample 样品 =====

// Sample 样品：采样区间与化验来源，同孔区间不得重叠（数据库排他约束强制）。
type Sample struct {
	ID           int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID       int64      `gorm:"column:mine_id" json:"mineId"`
	DatasetID    int64      `gorm:"column:dataset_id" json:"datasetId"`
	HoleID       int64      `gorm:"column:hole_id" json:"holeId"`
	SampleNo     string     `gorm:"column:sample_no" json:"sampleNo"`
	DepthFrom    float64    `gorm:"column:depth_from" json:"depthFrom"`
	DepthTo      float64    `gorm:"column:depth_to" json:"depthTo"`
	LithCode     *string    `gorm:"column:lith_code" json:"lithCode"`
	AssayNo      *string    `gorm:"column:assay_no" json:"assayNo"`
	SampleMethod *string    `gorm:"column:sample_method" json:"sampleMethod"`
	SampledAt    *time.Time `gorm:"column:sampled_at" json:"sampledAt"`
	DataVer      int        `gorm:"column:data_ver" json:"dataVer"`
	CreatedAt    time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt    time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy    int64      `gorm:"column:created_by" json:"-"`
	UpdatedBy    int64      `gorm:"column:updated_by" json:"-"`
	DeletedAt    *time.Time `gorm:"column:deleted_at" json:"-"`
	Version      int        `gorm:"column:version" json:"version"`
}

// TableName 固定表名。
func (Sample) TableName() string { return "geo_sample" }

// ===== 表 31/80 geo_sample_grade 样品品位 =====

// SampleGrade 样品品位：一元素一行，grade_raw 永久保留原始值，grade_value 为处理后值。
type SampleGrade struct {
	ID           int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID       int64     `gorm:"column:mine_id" json:"mineId"`
	DatasetID    int64     `gorm:"column:dataset_id" json:"datasetId"`
	SampleID     int64     `gorm:"column:sample_id" json:"sampleId"`
	ElementCode  string    `gorm:"column:element_code" json:"elementCode"`
	GradeRaw     *float64  `gorm:"column:grade_raw" json:"gradeRaw"`
	GradeValue   *float64  `gorm:"column:grade_value" json:"gradeValue"`
	GradeUnit    string    `gorm:"column:grade_unit" json:"gradeUnit"`
	IsProcessed  bool      `gorm:"column:is_processed" json:"isProcessed"`
	ProcessNote  *string   `gorm:"column:process_note" json:"processNote"`
	TopgradeMode *string   `gorm:"column:topgrade_mode" json:"topgradeMode"`
	DataVer      int       `gorm:"column:data_ver" json:"dataVer"`
	CreatedAt    time.Time `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt    time.Time `gorm:"column:updated_at" json:"updatedAt"`
}

// TableName 固定表名。
func (SampleGrade) TableName() string { return "geo_sample_grade" }

// ===== 表 32/80 geo_sample_density 体重湿度 =====

// SampleDensity 体重湿度：体积→吨位的桥梁，取值方式必须记录。
type SampleDensity struct {
	ID           int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID       int64     `gorm:"column:mine_id" json:"mineId"`
	DatasetID    int64     `gorm:"column:dataset_id" json:"datasetId"`
	HoleID       *int64    `gorm:"column:hole_id" json:"holeId"`
	SampleID     *int64    `gorm:"column:sample_id" json:"sampleId"`
	LithCode     *string   `gorm:"column:lith_code" json:"lithCode"`
	DensityValue float64   `gorm:"column:density_value" json:"densityValue"`
	Moisture     *float64  `gorm:"column:moisture" json:"moisture"`
	ValueMode    string    `gorm:"column:value_mode" json:"valueMode"`
	SampleCount  *int      `gorm:"column:sample_count" json:"sampleCount"`
	Method       *string   `gorm:"column:method" json:"method"`
	DataVer      int       `gorm:"column:data_ver" json:"dataVer"`
	CreatedAt    time.Time `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt    time.Time `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy    int64     `gorm:"column:created_by" json:"-"`
}

// TableName 固定表名。
func (SampleDensity) TableName() string { return "geo_sample_density" }

// ===== 表 33/80 geo_sample_check 内检外检 =====

// SampleCheck 内检外检：原值/检查值/相对误差/合格判定。
type SampleCheck struct {
	ID          int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID      int64      `gorm:"column:mine_id" json:"mineId"`
	DatasetID   int64      `gorm:"column:dataset_id" json:"datasetId"`
	SampleID    int64      `gorm:"column:sample_id" json:"sampleId"`
	CheckType   string     `gorm:"column:check_type" json:"checkType"`
	OrigGrade   float64    `gorm:"column:orig_grade" json:"origGrade"`
	CheckGrade  float64    `gorm:"column:check_grade" json:"checkGrade"`
	RelError    *float64   `gorm:"column:rel_error" json:"relError"`
	AbsError    *float64   `gorm:"column:abs_error" json:"absError"`
	ErrFormula  string     `gorm:"column:err_formula" json:"errFormula"`
	IsQualified *bool      `gorm:"column:is_qualified" json:"isQualified"`
	CheckLab    *string    `gorm:"column:check_lab" json:"checkLab"`
	CheckedAt   *time.Time `gorm:"column:checked_at" json:"checkedAt"`
	DataVer     int        `gorm:"column:data_ver" json:"dataVer"`
	CreatedAt   time.Time  `gorm:"column:created_at" json:"createdAt"`
}

// TableName 固定表名。
func (SampleCheck) TableName() string { return "geo_sample_check" }

// ===== 表 43/80 geo_lithology_interval 岩性分层 =====

// LithologyInterval 岩性分层：孔内「从～至 + 岩性」的区间序列。
//
// 与 geo_sample.lith_code 的分工：sample 上的代号是「这个样品采在什么岩性里」，
// 本表是独立的岩性柱，样品表可以不完整、岩性柱必须连续可拼。
type LithologyInterval struct {
	ID        int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID    int64     `gorm:"column:mine_id" json:"mineId"`
	DatasetID int64     `gorm:"column:dataset_id" json:"datasetId"`
	HoleID    int64     `gorm:"column:hole_id" json:"holeId"`
	DepthFrom float64   `gorm:"column:depth_from" json:"depthFrom"`
	DepthTo   float64   `gorm:"column:depth_to" json:"depthTo"`
	LithCode  *string   `gorm:"column:lith_code" json:"lithCode"`
	LithDesc  *string   `gorm:"column:lith_desc" json:"lithDesc"`
	DataVer   int       `gorm:"column:data_ver" json:"dataVer"`
	CreatedAt time.Time `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt time.Time `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy int64     `gorm:"column:created_by" json:"-"`
}

// TableName 固定表名。
func (LithologyInterval) TableName() string { return "geo_lithology_interval" }

// ===== 表 37/80 geo_field_mapping 字段映射方案 =====

// FieldMapping 字段映射方案：源字段→标准字段，可复用到同类矿山的导入。
type FieldMapping struct {
	ID         int64           `gorm:"column:id;primaryKey" json:"id"`
	MineID     int64           `gorm:"column:mine_id" json:"mineId"`
	DatasetID  *int64          `gorm:"column:dataset_id" json:"datasetId"`
	Code       string          `gorm:"column:code" json:"code"`
	Name       string          `gorm:"column:name" json:"name"`
	TableType  string          `gorm:"column:table_type" json:"tableType"`
	Mapping    json.RawMessage `gorm:"column:mapping;type:jsonb" json:"mapping"`
	TypeMap    json.RawMessage `gorm:"column:type_map;type:jsonb" json:"typeMap"`
	UnitMap    json.RawMessage `gorm:"column:unit_map;type:jsonb" json:"unitMap"`
	IsReusable bool            `gorm:"column:is_reusable" json:"isReusable"`
	CreatedAt  time.Time       `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt  time.Time       `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy  int64           `gorm:"column:created_by" json:"-"`
	DeletedAt  *time.Time      `gorm:"column:deleted_at" json:"-"`
	Version    int             `gorm:"column:version;default:1" json:"version"`
}

// TableName 固定表名。
func (FieldMapping) TableName() string { return "geo_field_mapping" }

// ===== 表 38/80 geo_import_batch 导入批次 =====

// ImportBatch 导入批次：批次统计、逐行错误落点、跨系转换确认证据（F-B07 / BR-06）。
// 谁写：导入任务。谁读：导入结果页、审计。
type ImportBatch struct {
	ID                   int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID               int64      `gorm:"column:mine_id" json:"mineId"`
	DatasetID            int64      `gorm:"column:dataset_id" json:"datasetId"`
	FileID               *int64     `gorm:"column:file_id" json:"fileId"`
	MappingID            *int64     `gorm:"column:mapping_id" json:"mappingId"`
	TableType            string     `gorm:"column:table_type" json:"tableType"`
	AllowSkip            bool       `gorm:"column:allow_skip" json:"allowSkip"`
	TotalRows            int        `gorm:"column:total_rows" json:"totalRows"`
	OkRows               int        `gorm:"column:ok_rows" json:"okRows"`
	FailRows             int        `gorm:"column:fail_rows" json:"failRows"`
	SkipRows             int        `gorm:"column:skip_rows" json:"skipRows"`
	Status               string     `gorm:"column:status" json:"status"`
	ConfirmedTransform   bool       `gorm:"column:confirmed_transform" json:"confirmedTransform"`
	TransformSamples     []byte     `gorm:"column:transform_samples;type:jsonb" json:"transformSamples"`
	TransformConfirmedBy *int64     `gorm:"column:transform_confirmed_by" json:"-"`
	TransformConfirmedAt *time.Time `gorm:"column:transform_confirmed_at" json:"transformConfirmedAt"`
	ErrorSummary         []byte     `gorm:"column:error_summary;type:jsonb" json:"errorSummary"`
	ErrorFileID          *int64     `gorm:"column:error_file_id" json:"errorFileId"`
	VersionID            *int64     `gorm:"column:version_id" json:"versionId"`
	CreatedAt            time.Time  `gorm:"column:created_at" json:"createdAt"`
	FinishedAt           *time.Time `gorm:"column:finished_at" json:"finishedAt"`
	CreatedBy            int64      `gorm:"column:created_by" json:"-"`
}

// TableName 固定表名。
func (ImportBatch) TableName() string { return "geo_import_batch" }

// ===== 主线3：治理与统计（表 34~36、39~42）=====

// CompositeScheme 组合方案（表 34）：组合长度与最小有效长度是两个参数，不可混用。
type CompositeScheme struct {
	ID                int64       `gorm:"column:id;primaryKey" json:"id"`
	MineID            int64       `gorm:"column:mine_id" json:"mineId"`
	DatasetID         int64       `gorm:"column:dataset_id" json:"datasetId"`
	Code              string      `gorm:"column:code" json:"code"`
	Name              string      `gorm:"column:name" json:"name"`
	Mode              string      `gorm:"column:mode" json:"mode"`
	CompositeLength   float64     `gorm:"column:composite_length" json:"compositeLength"`
	MinValidLength    float64     `gorm:"column:min_valid_length" json:"minValidLength"`
	AllowCrossLith    bool        `gorm:"column:allow_cross_lith" json:"allowCrossLith"`
	AllowCrossSegment bool        `gorm:"column:allow_cross_segment" json:"allowCrossSegment"`
	TailMode          string      `gorm:"column:tail_mode" json:"tailMode"`
	CutoffSchemeID    *int64      `gorm:"column:cutoff_scheme_id" json:"cutoffSchemeId"`
	ElementCodes      StringSlice `gorm:"column:element_codes" json:"elementCodes"`
	ResultVersionID   *int64      `gorm:"column:result_version_id" json:"resultVersionId"`
	CreatedAt         time.Time   `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt         time.Time   `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy         int64       `gorm:"column:created_by" json:"-"`
	DeletedAt         *time.Time  `gorm:"column:deleted_at" json:"-"`
	Version           int         `gorm:"column:version" json:"version"`
}

// TableName 固定表名。
func (CompositeScheme) TableName() string { return "geo_composite_scheme" }

// CompositeSample 组合样（表 35）：comp_length / depth_range 是数据库生成列，只读。
type CompositeSample struct {
	ID          int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID      int64     `gorm:"column:mine_id" json:"mineId"`
	SchemeID    int64     `gorm:"column:scheme_id" json:"schemeId"`
	HoleID      int64     `gorm:"column:hole_id" json:"holeId"`
	CompositeNo string    `gorm:"column:composite_no" json:"compositeNo"`
	DepthFrom   float64   `gorm:"column:depth_from" json:"depthFrom"`
	DepthTo     float64   `gorm:"column:depth_to" json:"depthTo"`
	CompLength  float64   `gorm:"column:comp_length;->" json:"compLength"`
	Grades      []byte    `gorm:"column:grades;type:jsonb" json:"grades"`
	SampleCount int       `gorm:"column:sample_count" json:"sampleCount"`
	IsTail      bool      `gorm:"column:is_tail" json:"isTail"`
	LithCode    *string   `gorm:"column:lith_code" json:"lithCode"`
	CreatedAt   time.Time `gorm:"column:created_at" json:"createdAt"`
}

// TableName 固定表名。
func (CompositeSample) TableName() string { return "geo_composite_sample" }

// TopgradeScheme 特高品位方案（表 36）：affected_count 与 before/after_stats 是审计证据。
type TopgradeScheme struct {
	ID              int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID          int64      `gorm:"column:mine_id" json:"mineId"`
	DatasetID       int64      `gorm:"column:dataset_id" json:"datasetId"`
	Code            string     `gorm:"column:code" json:"code"`
	Name            string     `gorm:"column:name" json:"name"`
	ElementCode     string     `gorm:"column:element_code" json:"elementCode"`
	Method          string     `gorm:"column:method" json:"method"`
	Percentile      *float64   `gorm:"column:percentile" json:"percentile"`
	Multiple        *float64   `gorm:"column:multiple" json:"multiple"`
	ThresholdValue  float64    `gorm:"column:threshold_value" json:"thresholdValue"`
	ProcessMode     string     `gorm:"column:process_mode" json:"processMode"`
	AffectedCount   int        `gorm:"column:affected_count" json:"affectedCount"`
	BeforeStats     []byte     `gorm:"column:before_stats;type:jsonb" json:"beforeStats"`
	AfterStats      []byte     `gorm:"column:after_stats;type:jsonb" json:"afterStats"`
	ResultVersionID *int64     `gorm:"column:result_version_id" json:"resultVersionId"`
	CreatedAt       time.Time  `gorm:"column:created_at" json:"createdAt"`
	CreatedBy       int64      `gorm:"column:created_by" json:"-"`
	DeletedAt       *time.Time `gorm:"column:deleted_at" json:"-"`
	Version         int        `gorm:"column:version" json:"version"`
}

// TableName 固定表名。
func (TopgradeScheme) TableName() string { return "geo_topgrade_scheme" }

// CheckBatch 体检批次（表 39）：error_count>0 即阻断算量/出图（BR-17）。
type CheckBatch struct {
	ID               int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID           int64      `gorm:"column:mine_id" json:"mineId"`
	DatasetID        int64      `gorm:"column:dataset_id" json:"datasetId"`
	DatasetVersionID *int64     `gorm:"column:dataset_version_id" json:"datasetVersionId"`
	TriggerAction    string     `gorm:"column:trigger_action" json:"triggerAction"`
	Items            []byte     `gorm:"column:items;type:jsonb" json:"items"`
	ErrorCount       int        `gorm:"column:error_count" json:"errorCount"`
	WarnCount        int        `gorm:"column:warn_count" json:"warnCount"`
	InfoCount        int        `gorm:"column:info_count" json:"infoCount"`
	Status           string     `gorm:"column:status" json:"status"`
	CreatedAt        time.Time  `gorm:"column:created_at" json:"createdAt"`
	FinishedAt       *time.Time `gorm:"column:finished_at" json:"finishedAt"`
	CreatedBy        int64      `gorm:"column:created_by" json:"-"`
}

// TableName 固定表名。
func (CheckBatch) TableName() string { return "geo_check_batch" }

// CheckIssue 体检问题（表 40）：忽略必须填理由并留痕。
type CheckIssue struct {
	ID           int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID       int64      `gorm:"column:mine_id" json:"mineId"`
	CheckBatchID int64      `gorm:"column:check_batch_id" json:"checkBatchId"`
	IssueType    string     `gorm:"column:issue_type" json:"issueType"`
	Level        string     `gorm:"column:level" json:"level"`
	ObjectType   string     `gorm:"column:object_type" json:"objectType"`
	ObjectID     string     `gorm:"column:object_id" json:"objectId"`
	Location     *string    `gorm:"column:location" json:"location"`
	Detail       *string    `gorm:"column:detail" json:"detail"`
	Suggest      *string    `gorm:"column:suggest" json:"suggest"`
	IsIgnored    bool       `gorm:"column:is_ignored" json:"isIgnored"`
	IgnoreReason *string    `gorm:"column:ignore_reason" json:"ignoreReason"`
	IgnoredBy    *int64     `gorm:"column:ignored_by" json:"-"`
	IgnoredAt    *time.Time `gorm:"column:ignored_at" json:"ignoredAt"`
	CreatedAt    time.Time  `gorm:"column:created_at" json:"createdAt"`
}

// TableName 固定表名。
func (CheckIssue) TableName() string { return "geo_check_issue" }

// QualityReport 质量报告（表 41）：绑版本，版本变更后置 is_stale。
type QualityReport struct {
	ID               int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID           int64     `gorm:"column:mine_id" json:"mineId"`
	DatasetID        int64     `gorm:"column:dataset_id" json:"datasetId"`
	DatasetVersionID int64     `gorm:"column:dataset_version_id" json:"datasetVersionId"`
	CheckBatchID     *int64    `gorm:"column:check_batch_id" json:"checkBatchId"`
	Score            float64   `gorm:"column:score" json:"score"`
	Dims             []byte    `gorm:"column:dims;type:jsonb" json:"dims"`
	Deductions       []byte    `gorm:"column:deductions;type:jsonb" json:"deductions"`
	FileID           *int64    `gorm:"column:file_id" json:"fileId"`
	IsStale          bool      `gorm:"column:is_stale" json:"isStale"`
	CreatedAt        time.Time `gorm:"column:created_at" json:"createdAt"`
	CreatedBy        int64     `gorm:"column:created_by" json:"-"`
}

// TableName 固定表名。
func (QualityReport) TableName() string { return "geo_quality_report" }

// StatResult 统计结果（表 42）：绑版本，含空值计数与直方图。
type StatResult struct {
	ID               int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID           int64     `gorm:"column:mine_id" json:"mineId"`
	DatasetID        int64     `gorm:"column:dataset_id" json:"datasetId"`
	DatasetVersionID int64     `gorm:"column:dataset_version_id" json:"datasetVersionId"`
	StatType         string    `gorm:"column:stat_type" json:"statType"`
	ElementCode      string    `gorm:"column:element_code" json:"elementCode"`
	ZoneDim          *string   `gorm:"column:zone_dim" json:"zoneDim"`
	ZoneCode         *string   `gorm:"column:zone_code" json:"zoneCode"`
	SampleCount      int       `gorm:"column:sample_count" json:"sampleCount"`
	NullCount        int       `gorm:"column:null_count" json:"nullCount"`
	IsWeighted       bool      `gorm:"column:is_weighted" json:"isWeighted"`
	Stats            []byte    `gorm:"column:stats;type:jsonb" json:"stats"`
	Histogram        []byte    `gorm:"column:histogram;type:jsonb" json:"histogram"`
	CreatedAt        time.Time `gorm:"column:created_at" json:"createdAt"`
	CreatedBy        int64     `gorm:"column:created_by" json:"-"`
}

// TableName 固定表名。
func (StatResult) TableName() string { return "geo_stat_result" }

// DatasetChange 版本变更明细（表 27，append-only）。
//
// 行级 before/after 是 diff 与回滚的唯一依据；DB 权限只授 INSERT/SELECT，
// 因此**任何 UPDATE/DELETE 这张表的代码都是错的**（设计 3.4.4 不可篡改）。
type DatasetChange struct {
	ID               int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID           int64     `gorm:"column:mine_id" json:"mineId"`
	DatasetID        int64     `gorm:"column:dataset_id" json:"datasetId"`
	DatasetVersionID int64     `gorm:"column:dataset_version_id" json:"datasetVersionId"`
	Table            string    `gorm:"column:table_name" json:"tableName"`
	RowKey           string    `gorm:"column:row_key" json:"rowKey"`
	Op               string    `gorm:"column:op" json:"op"`
	BeforeValue      []byte    `gorm:"column:before_value;type:jsonb" json:"beforeValue,omitempty"`
	AfterValue       []byte    `gorm:"column:after_value;type:jsonb" json:"afterValue,omitempty"`
	ChangedBy        int64     `gorm:"column:changed_by" json:"changedBy"`
	ChangedAt        time.Time `gorm:"column:changed_at" json:"changedAt"`
	TraceID          *string   `gorm:"column:trace_id" json:"traceId,omitempty"`
}

// TableName 固定表名。
func (DatasetChange) TableName() string { return "geo_dataset_change" }
