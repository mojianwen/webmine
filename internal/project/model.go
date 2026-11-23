// Package project 项目与坐标系模块（M1）。
//
// 依据《webMine 系统概要设计说明书》：
//   - 5.3 表 16~24（prj_* 九张表的结构与约束）
//   - 7.3 API-036~060（25 个接口）
//   - 6.6.2 SF-03~SF-05（新建项目、坐标系版本升级、单位方案维护三条子流程）
//   - 11.2 M1 六条验收判据
//
// 分层：model（表映射）→ repo（数据访问）→ service（业务规则）→ http（接入）。
// 跨模块只暴露 Service 的方法，不暴露 repo 与 model 的原始行。
package project

import (
	"database/sql/driver"
	"fmt"
	"strings"
	"time"
)

// dateLayout 是 date 列在 JSON 与 SQL 里的唯一表示。
const dateLayout = "2006-01-02"

// Date 映射 PostgreSQL 的 date 列。
//
// 为什么不用 time.Time：它会序列化成 "2026-01-01T00:00:00Z"，而设计里
// startDate 的契约是 "2026-01-01"；前端日期控件拿到多一段时区的时间会错位一天。
type Date struct {
	time.Time
}

// MarshalJSON 输出 YYYY-MM-DD；零值输出 null。
func (d Date) MarshalJSON() ([]byte, error) {
	if d.Time.IsZero() {
		return []byte("null"), nil
	}
	return []byte(`"` + d.Time.Format(dateLayout) + `"`), nil
}

// UnmarshalJSON 接受 YYYY-MM-DD、空串与 null。
func (d *Date) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		d.Time = time.Time{}
		return nil
	}
	t, err := time.ParseInLocation(dateLayout, s, time.Local)
	if err != nil {
		return fmt.Errorf("日期格式应为 YYYY-MM-DD：%w", err)
	}
	d.Time = t
	return nil
}

// Value 实现 driver.Valuer；零值写 NULL。
func (d Date) Value() (driver.Value, error) {
	if d.Time.IsZero() {
		return nil, nil
	}
	return d.Time.Format(dateLayout), nil
}

// Scan 实现 sql.Scanner：既接受 time.Time（pgx 对 date 的返回），也接受字符串。
func (d *Date) Scan(v any) error {
	switch x := v.(type) {
	case nil:
		d.Time = time.Time{}
	case time.Time:
		d.Time = x
	case string:
		t, err := time.ParseInLocation(dateLayout, x, time.Local)
		if err != nil {
			return err
		}
		d.Time = t
	case []byte:
		t, err := time.ParseInLocation(dateLayout, string(x), time.Local)
		if err != nil {
			return err
		}
		d.Time = t
	default:
		return fmt.Errorf("prj_project.start_date 无法解析类型 %T", v)
	}
	return nil
}

// ===== 表 24/80 prj_project 项目 =====

// Project 项目。坐标系创建后不可更换（BR-05），换系须新建项目。
type Project struct {
	ID           int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID       int64      `gorm:"column:mine_id" json:"mineId"`
	Code         string     `gorm:"column:code" json:"code"`
	Name         string     `gorm:"column:name" json:"name"`
	ProjectType  string     `gorm:"column:project_type" json:"projectType"`
	CalcYear     int        `gorm:"column:calc_year" json:"calcYear"`
	Status       string     `gorm:"column:status" json:"status"`
	OwnerID      *int64     `gorm:"column:owner_id" json:"ownerId"`
	CrsID        int64      `gorm:"column:crs_id" json:"crsId"`
	VdatumID     int64      `gorm:"column:vdatum_id" json:"vdatumId"`
	UnitSchemeID *int64     `gorm:"column:unit_scheme_id" json:"unitSchemeId"`
	StartDate    *Date      `gorm:"column:start_date" json:"startDate"`
	ArchiveAt    *time.Time `gorm:"column:archive_at" json:"archiveAt"`
	CreatedAt    time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt    time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy    int64      `gorm:"column:created_by" json:"-"`
	UpdatedBy    int64      `gorm:"column:updated_by" json:"-"`
	DeletedAt    *time.Time `gorm:"column:deleted_at" json:"-"`
	Version      int        `gorm:"column:version" json:"version"`
	Remark       *string    `gorm:"column:remark" json:"remark"`
}

// TableName 固定表名，避免 gorm 复数化规则变动。
func (Project) TableName() string { return "prj_project" }

// ===== 表 17/80 prj_crs 坐标系 =====

// CRS 坐标系。version 说明「变更必须新建版本」，旧版本行永不原地改。
type CRS struct {
	ID              int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID          int64      `gorm:"column:mine_id" json:"mineId"`
	Code            string     `gorm:"column:code" json:"code"`
	Name            string     `gorm:"column:name" json:"name"`
	EPSG            int        `gorm:"column:epsg" json:"epsg"`
	ProjString      string     `gorm:"column:proj_string" json:"projString"`
	Ellipsoid       *string    `gorm:"column:ellipsoid" json:"ellipsoid"`
	CentralMeridian *float64   `gorm:"column:central_meridian" json:"centralMeridian"`
	ZoneNo          *int       `gorm:"column:zone_no" json:"zoneNo"`
	ZoneWidth       *int       `gorm:"column:zone_width" json:"zoneWidth"`
	YContainsZone   bool       `gorm:"column:y_contains_zone" json:"yContainsZone"`
	FalseEasting    float64    `gorm:"column:false_easting" json:"falseEasting"`
	FalseNorthing   float64    `gorm:"column:false_northing" json:"falseNorthing"`
	ScaleFactor     float64    `gorm:"column:scale_factor" json:"scaleFactor"`
	IsPartitionCRS  bool       `gorm:"column:is_partition_crs" json:"isPartitionCrs"`
	IsCurrent       bool       `gorm:"column:is_current" json:"isCurrent"`
	CreatedAt       time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt       time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy       int64      `gorm:"column:created_by" json:"-"`
	DeletedAt       *time.Time `gorm:"column:deleted_at" json:"-"`
	Version         int        `gorm:"column:version" json:"version"`
}

// TableName 固定表名。
func (CRS) TableName() string { return "prj_crs" }

// ===== 表 16/80 prj_vdatum 高程基准 =====

// Vdatum 高程基准。与平面坐标系解耦，允许任意组合（F-A03）。
type Vdatum struct {
	ID               int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID           int64      `gorm:"column:mine_id" json:"mineId"`
	Code             string     `gorm:"column:code" json:"code"`
	Name             string     `gorm:"column:name" json:"name"`
	VdatumType       string     `gorm:"column:vdatum_type" json:"vdatumType"`
	OffsetToNational float64    `gorm:"column:offset_to_national" json:"offsetToNational"`
	IsCurrent        bool       `gorm:"column:is_current" json:"isCurrent"`
	CreatedAt        time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt        time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy        int64      `gorm:"column:created_by" json:"-"`
	DeletedAt        *time.Time `gorm:"column:deleted_at" json:"-"`
	Version          int        `gorm:"column:version" json:"version"`
}

// TableName 固定表名。
func (Vdatum) TableName() string { return "prj_vdatum" }

// ===== 表 18/80 prj_unit_scheme 单位方案 =====

// UnitScheme 单位方案。footer_text 由服务层按系数矩阵生成，一处生成、处处打印（BR-23）。
type UnitScheme struct {
	ID          int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID      int64      `gorm:"column:mine_id" json:"mineId"`
	Code        string     `gorm:"column:code" json:"code"`
	Name        string     `gorm:"column:name" json:"name"`
	GradeUnit   string     `gorm:"column:grade_unit" json:"gradeUnit"`
	OreUnit     string     `gorm:"column:ore_unit" json:"oreUnit"`
	MetalUnit   string     `gorm:"column:metal_unit" json:"metalUnit"`
	DensityUnit string     `gorm:"column:density_unit" json:"densityUnit"`
	IsCurrent   bool       `gorm:"column:is_current" json:"isCurrent"`
	FooterText  string     `gorm:"column:footer_text" json:"footerText"`
	CreatedAt   time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt   time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy   int64      `gorm:"column:created_by" json:"-"`
	DeletedAt   *time.Time `gorm:"column:deleted_at" json:"-"`
	Version     int        `gorm:"column:version" json:"version"`
}

// TableName 固定表名。
func (UnitScheme) TableName() string { return "prj_unit_scheme" }

// ===== 表 19/80 prj_unit_factor 换算系数矩阵 =====

// UnitFactor 一行换算系数。金属量 = 矿石量 × 品位 × Factor。
type UnitFactor struct {
	ID           int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID       int64     `gorm:"column:mine_id" json:"mineId"`
	GradeUnit    string    `gorm:"column:grade_unit" json:"gradeUnit"`
	OreUnit      string    `gorm:"column:ore_unit" json:"oreUnit"`
	MetalUnit    string    `gorm:"column:metal_unit" json:"metalUnit"`
	Factor       float64   `gorm:"column:factor" json:"factor"`
	FormulaText  string    `gorm:"column:formula_text" json:"formulaText"`
	IsOverride   bool      `gorm:"column:is_override" json:"isOverride"`
	OverrideNote *string   `gorm:"column:override_note" json:"overrideNote"`
	TableVersion int       `gorm:"column:table_version" json:"tableVersion"`
	CreatedAt    time.Time `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt    time.Time `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy    int64     `gorm:"column:created_by" json:"-"`
	UpdatedBy    int64     `gorm:"column:updated_by" json:"-"`
}

// TableName 固定表名。
func (UnitFactor) TableName() string { return "prj_unit_factor" }

// ===== 表 20/80 prj_layer 图层字典 =====

// Layer 图层字典。layer_code 写进 DXF，禁止中文（编码问题）；中文名只在界面用。
type Layer struct {
	ID         int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID     int64      `gorm:"column:mine_id" json:"mineId"`
	LayerCode  string     `gorm:"column:layer_code" json:"layerCode"`
	LayerName  string     `gorm:"column:layer_name" json:"layerName"`
	Discipline string     `gorm:"column:discipline" json:"discipline"`
	ColorRGB   int        `gorm:"column:color_rgb" json:"colorRgb"`
	LineType   string     `gorm:"column:line_type" json:"lineType"`
	LineWeight int        `gorm:"column:line_weight" json:"lineWeight"`
	SortNo     int        `gorm:"column:sort_no" json:"sortNo"`
	InLegend   bool       `gorm:"column:in_legend" json:"inLegend"`
	IsActive   bool       `gorm:"column:is_active" json:"isActive"`
	CreatedAt  time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt  time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy  int64      `gorm:"column:created_by" json:"-"`
	DeletedAt  *time.Time `gorm:"column:deleted_at" json:"-"`
	Version    int        `gorm:"column:version" json:"version"`
}

// TableName 固定表名。
func (Layer) TableName() string { return "prj_layer" }

// ===== 表 21/80 prj_layer_map 图层映射 =====

// LayerMap 源图层 → 标准图层的映射，导入与出图复用同一份。
type LayerMap struct {
	ID          int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID      int64      `gorm:"column:mine_id" json:"mineId"`
	Code        string     `gorm:"column:code" json:"code"`
	Name        string     `gorm:"column:name" json:"name"`
	Direction   string     `gorm:"column:direction" json:"direction"`
	SrcLayer    string     `gorm:"column:src_layer" json:"srcLayer"`
	LayerID     int64      `gorm:"column:layer_id" json:"layerId"`
	EntityTypes *string    `gorm:"column:entity_types" json:"entityTypes"`
	UnitScale   float64    `gorm:"column:unit_scale" json:"unitScale"`
	CreatedAt   time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt   time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy   int64      `gorm:"column:created_by" json:"-"`
	DeletedAt   *time.Time `gorm:"column:deleted_at" json:"-"`
	Version     int        `gorm:"column:version" json:"version"`
}

// TableName 固定表名。
func (LayerMap) TableName() string { return "prj_layer_map" }

// ===== 表 22/80 prj_code_rule 编号规则 =====

// CodeRule 编号规则。current_seq 只在事务内 UPDATE … RETURNING 推进（ALG-26）。
type CodeRule struct {
	ID         int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID     int64      `gorm:"column:mine_id" json:"mineId"`
	RuleType   string     `gorm:"column:rule_type" json:"ruleType"`
	Template   string     `gorm:"column:template" json:"template"`
	SeqWidth   int        `gorm:"column:seq_width" json:"seqWidth"`
	CurrentSeq int64      `gorm:"column:current_seq" json:"currentSeq"`
	ResetScope string     `gorm:"column:reset_scope" json:"resetScope"`
	Sample     *string    `gorm:"column:sample" json:"sample"`
	CreatedAt  time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt  time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy  int64      `gorm:"column:created_by" json:"-"`
	DeletedAt  *time.Time `gorm:"column:deleted_at" json:"-"`
	Version    int        `gorm:"column:version" json:"version"`
}

// TableName 固定表名。
func (CodeRule) TableName() string { return "prj_code_rule" }

// ===== 表 23/80 prj_level 中段 =====

// Level 中段。排序一律按 elevation 数值，不按代号字符串（F-A04 规则③）。
type Level struct {
	ID        int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID    int64      `gorm:"column:mine_id" json:"mineId"`
	Code      string     `gorm:"column:code" json:"code"`
	Name      string     `gorm:"column:name" json:"name"`
	Elevation float64    `gorm:"column:elevation" json:"elevation"`
	LevelType string     `gorm:"column:level_type" json:"levelType"`
	SortNo    int        `gorm:"column:sort_no" json:"sortNo"`
	IsActive  bool       `gorm:"column:is_active" json:"isActive"`
	CreatedAt time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy int64      `gorm:"column:created_by" json:"-"`
	DeletedAt *time.Time `gorm:"column:deleted_at" json:"-"`
	Version   int        `gorm:"column:version" json:"version"`
}

// TableName 固定表名。
func (Level) TableName() string { return "prj_level" }
