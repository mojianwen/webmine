// section_model.go 断面法（M3 主线3）的六张表映射与常量。
//
// 依据《webMine 系统概要设计说明书》：
//   - 5.5 表 50 res_section_series / 表 51 res_section / 表 52 res_section_polygon
//     表 53 res_section_taper / 表 54 res_section_extrap / 表 55 res_section_calc
//     表 56 res_section_calc_item / 表 57 res_compare
//   - C.3 F-C13~F-C17
//
// 与块段模型同一条规矩：几何列（trace / geom / taper_point）是 PostGIS 类型，
// GORM 不认识，所以它们不进 GORM 的写入路径——
//   - 写：原生 SQL 的 ST_GeomFromText(?, 0)；
//   - 读：`SELECT ... ST_AsText(trace) AS trace_wkt`，用 `->` 标记的只读字段承接。
//
// 另外三张表（taper / extrap / section_calc_item）没有 updated_at / version：
// 它们是一次性记录，要改就删了重建（BR-01「只追加」）。
package reserve

import "time"

// ===== 表 50/80 res_section_series 断面系列 =====

// SectionSeries 断面系列。
//
// 方位 / 间距 / 切图厚度是成套的（F-C13）：一套系列只能有一种定位方式，
// 创建后位置不可改——改了等于把所有断面挪一遍，而断面上已经画好的轮廓
// 仍然是旧坐标，两者会错位且没人看得出来。要换就重建系列。
type SectionSeries struct {
	ID            int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID        int64      `gorm:"column:mine_id" json:"mineId"`
	ProjectID     int64      `gorm:"column:project_id" json:"projectId"`
	Code          string     `gorm:"column:code" json:"code"`
	Name          string     `gorm:"column:name" json:"name"`
	DirectionMode string     `gorm:"column:direction_mode" json:"directionMode"`
	Azimuth       float64    `gorm:"column:azimuth" json:"azimuth"`
	Spacing       float64    `gorm:"column:spacing" json:"spacing"`
	StartStation  *float64   `gorm:"column:start_station" json:"startStation"`
	EndStation    *float64   `gorm:"column:end_station" json:"endStation"`
	CutThickness  float64    `gorm:"column:cut_thickness" json:"cutThickness"`
	LevelID       *int64     `gorm:"column:level_id" json:"levelId"`
	SectionCount  int        `gorm:"column:section_count" json:"sectionCount"`
	CreatedAt     time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt     time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy     int64      `gorm:"column:created_by" json:"-"`
	DeletedAt     *time.Time `gorm:"column:deleted_at" json:"-"`
	Version       int        `gorm:"column:version;not null;default:1" json:"version"`
}

// TableName 固定表名。
func (SectionSeries) TableName() string { return "res_section_series" }

// SectionSeriesView 系列列表项（PG-46 顶部列表：条数 + 已闭合数 + 面积合计）。
type SectionSeriesView struct {
	ID            int64     `gorm:"column:id" json:"id"`
	Code          string    `gorm:"column:code" json:"code"`
	Name          string    `gorm:"column:name" json:"name"`
	DirectionMode string    `gorm:"column:direction_mode" json:"directionMode"`
	Azimuth       float64   `gorm:"column:azimuth" json:"azimuth"`
	Spacing       float64   `gorm:"column:spacing" json:"spacing"`
	StartStation  float64   `gorm:"column:start_station" json:"startStation"`
	EndStation    float64   `gorm:"column:end_station" json:"endStation"`
	CutThickness  float64   `gorm:"column:cut_thickness" json:"cutThickness"`
	LevelID       *int64    `gorm:"column:level_id" json:"levelId"`
	SectionCount  int       `gorm:"column:section_count" json:"sectionCount"`
	ClosedCount   int       `gorm:"column:closed_count" json:"closedCount"`
	AreaTotal     float64   `gorm:"column:area_total" json:"areaTotal"`
	CreatedAt     time.Time `gorm:"column:created_at" json:"createdAt"`
}

// ===== 表 51/80 res_section 断面 =====

// Section 断面（位置线 + 桩号 + 汇总面积）。
type Section struct {
	ID             int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID         int64      `gorm:"column:mine_id" json:"mineId"`
	SeriesID       int64      `gorm:"column:series_id" json:"seriesId"`
	SectionNo      string     `gorm:"column:section_no" json:"sectionNo"`
	Station        float64    `gorm:"column:station" json:"station"`
	Azimuth        float64    `gorm:"column:azimuth" json:"azimuth"`
	CutThickness   float64    `gorm:"column:cut_thickness" json:"cutThickness"`
	AreaTotal      *float64   `gorm:"column:area_total" json:"areaTotal"`
	PolygonCount   int        `gorm:"column:polygon_count" json:"polygonCount"`
	IsClosed       bool       `gorm:"column:is_closed" json:"isClosed"`
	IsMerged       bool       `gorm:"column:is_merged" json:"isMerged"`
	IsExtrapolated bool       `gorm:"column:is_extrapolated" json:"isExtrapolated"`
	CreatedAt      time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt      time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy      int64      `gorm:"column:created_by" json:"-"`
	DeletedAt      *time.Time `gorm:"column:deleted_at" json:"-"`
	Version        int        `gorm:"column:version;not null;default:1" json:"version"`

	// TraceWKT 断面位置线（WKT，只读；写入走原生 SQL 的 ST_GeomFromText）。
	TraceWKT string `gorm:"column:trace_wkt;->" json:"trace"`
}

// TableName 固定表名。
func (Section) TableName() string { return "res_section" }

// ===== 表 52/80 res_section_polygon 断面轮廓 =====

// SectionPolygon 断面轮廓（断面局部坐标：U=水平距基线，V=高程）。
type SectionPolygon struct {
	ID              int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID          int64      `gorm:"column:mine_id" json:"mineId"`
	SectionID       int64      `gorm:"column:section_id" json:"sectionId"`
	PolygonNo       string     `gorm:"column:polygon_no" json:"polygonNo"`
	PolygonKind     string     `gorm:"column:polygon_kind" json:"kind"`
	AreaValue       *float64   `gorm:"column:area_value" json:"areaValue"`
	VertexCount     int        `gorm:"column:vertex_count" json:"vertexCount"`
	IsClosed        bool       `gorm:"column:is_closed" json:"isClosed"`
	IsSelfIntersect bool       `gorm:"column:is_self_intersect" json:"isSelfIntersect"`
	IsExtrapolated  bool       `gorm:"column:is_extrapolated" json:"isExtrapolated"`
	SourceSegmentID *int64     `gorm:"column:source_segment_id" json:"sourceSegmentId"`
	CreatedAt       time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt       time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy       int64      `gorm:"column:created_by" json:"-"`
	DeletedAt       *time.Time `gorm:"column:deleted_at" json:"-"`
	Version         int        `gorm:"column:version;not null;default:1" json:"version"`

	// GeomWKT 轮廓几何（WKT，只读；写入走 ST_GeomFromText）。
	GeomWKT string `gorm:"column:geom_wkt;->" json:"geometry"`
}

// TableName 固定表名。
func (SectionPolygon) TableName() string { return "res_section_polygon" }

// ===== 表 53/80 res_section_taper 尖灭记录 =====

// SectionTaper 尖灭记录（挂在轮廓上，不是断面上）。
type SectionTaper struct {
	ID               int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID           int64     `gorm:"column:mine_id" json:"mineId"`
	SectionPolygonID int64     `gorm:"column:section_polygon_id" json:"sectionPolygonId"`
	TaperType        string    `gorm:"column:taper_type" json:"taperType"`
	TaperObjectID    *int64    `gorm:"column:taper_object_id" json:"taperObjectId"`
	BasisType        string    `gorm:"column:basis_type" json:"basisType"`
	AreaBefore       *float64  `gorm:"column:area_before" json:"areaBefore"`
	AreaAfter        *float64  `gorm:"column:area_after" json:"areaAfter"`
	CreatedAt        time.Time `gorm:"column:created_at" json:"createdAt"`
	CreatedBy        int64     `gorm:"column:created_by" json:"-"`

	TaperPointWKT string `gorm:"column:taper_point_wkt;->" json:"taperPoint"`
}

// TableName 固定表名。
func (SectionTaper) TableName() string { return "res_section_taper" }

// ===== 表 54/80 res_section_extrap 外推记录 =====

// SectionExtrap 外推记录。
type SectionExtrap struct {
	ID          int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID      int64     `gorm:"column:mine_id" json:"mineId"`
	SectionID   int64     `gorm:"column:section_id" json:"sectionId"`
	ExtrapType  string    `gorm:"column:extrap_type" json:"extrapType"`
	Distance    *float64  `gorm:"column:distance" json:"distance"`
	ScaleRatio  *float64  `gorm:"column:scale_ratio" json:"scaleRatio"`
	Azimuth     *float64  `gorm:"column:azimuth" json:"azimuth"`
	Dip         *float64  `gorm:"column:dip" json:"dip"`
	Params      []byte    `gorm:"column:params" json:"-"`
	VolumeAdded *float64  `gorm:"column:volume_added" json:"volumeAdded"`
	VolumeRatio *float64  `gorm:"column:volume_ratio" json:"volumeRatio"`
	BasisType   *string   `gorm:"column:basis_type" json:"basisType"`
	CreatedAt   time.Time `gorm:"column:created_at" json:"createdAt"`
	CreatedBy   int64     `gorm:"column:created_by" json:"-"`
}

// TableName 固定表名。
func (SectionExtrap) TableName() string { return "res_section_extrap" }

// ===== 表 55/80 res_section_calc 断面法计算 =====

// SectionCalc 断面法计算结果（一个系列一条链一行）。
type SectionCalc struct {
	ID              int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID          int64     `gorm:"column:mine_id" json:"mineId"`
	ProjectID       int64     `gorm:"column:project_id" json:"projectId"`
	SeriesID        int64     `gorm:"column:series_id" json:"seriesId"`
	ChainID         int64     `gorm:"column:chain_id" json:"chainId"`
	FormulaPolicy   string    `gorm:"column:formula_policy" json:"formulaPolicy"`
	TotalVolume     float64   `gorm:"column:total_volume" json:"totalVolume"`
	TotalTonnage    *float64  `gorm:"column:total_tonnage" json:"totalTonnage"`
	AvgGrades       []byte    `gorm:"column:avg_grades" json:"-"`
	MetalMass       []byte    `gorm:"column:metal_mass" json:"-"`
	SegmentCount    int       `gorm:"column:segment_count" json:"segmentCount"`
	CategorySummary []byte    `gorm:"column:category_summary" json:"-"`
	ExtrapVolume    float64   `gorm:"column:extrap_volume" json:"extrapVolume"`
	IsValid         bool      `gorm:"column:is_valid" json:"isValid"`
	CreatedAt       time.Time `gorm:"column:created_at" json:"createdAt"`
}

// TableName 固定表名。
func (SectionCalc) TableName() string { return "res_section_calc" }

// ===== 表 56/80 res_section_calc_item 断面逐段计算 =====

// SectionCalcItem 逐段积分明细（计算书附录）。
type SectionCalcItem struct {
	ID              int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID          int64     `gorm:"column:mine_id" json:"mineId"`
	SectionCalcID   int64     `gorm:"column:section_calc_id" json:"sectionCalcId"`
	Seq             int       `gorm:"column:seq" json:"seq"`
	FromSectionNo   string    `gorm:"column:from_section_no" json:"fromSectionNo"`
	ToSectionNo     string    `gorm:"column:to_section_no" json:"toSectionNo"`
	Area1           float64   `gorm:"column:area1" json:"area1"`
	Area2           float64   `gorm:"column:area2" json:"area2"`
	AreaRatio       *float64  `gorm:"column:area_ratio" json:"areaRatio"`
	Distance        float64   `gorm:"column:distance" json:"distance"`
	Formula         string    `gorm:"column:formula" json:"formula"`
	ItemVolume      float64   `gorm:"column:item_volume" json:"itemVolume"`
	CumVolume       float64   `gorm:"column:cum_volume" json:"cumVolume"`
	IsExtrapolated  bool      `gorm:"column:is_extrapolated" json:"isExtrapolated"`
	ReserveCategory *string   `gorm:"column:reserve_category" json:"reserveCategory"`
	CreatedAt       time.Time `gorm:"column:created_at" json:"createdAt"`
}

// TableName 固定表名。
func (SectionCalcItem) TableName() string { return "res_section_calc_item" }

// ===== 表 57/80 res_compare 两法对比 =====

// Compare 两法对比结果（uq_res_compare 限定一个成果版本一行）。
type Compare struct {
	ID               int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID           int64     `gorm:"column:mine_id" json:"mineId"`
	ProjectID        int64     `gorm:"column:project_id" json:"projectId"`
	ReserveVersionID int64     `gorm:"column:reserve_version_id" json:"reserveVersionId"`
	BlockTonnage     *float64  `gorm:"column:block_tonnage" json:"blockTonnage"`
	SectionTonnage   *float64  `gorm:"column:section_tonnage" json:"sectionTonnage"`
	TonnageDiffRate  *float64  `gorm:"column:tonnage_diff_rate" json:"tonnageDiffRate"`
	BlockMetal       []byte    `gorm:"column:block_metal" json:"-"`
	SectionMetal     []byte    `gorm:"column:section_metal" json:"-"`
	MetalDiffRate    []byte    `gorm:"column:metal_diff_rate" json:"-"`
	DiffNote         *string   `gorm:"column:diff_note" json:"diffNote"`
	IsExplained      bool      `gorm:"column:is_explained" json:"isExplained"`
	CreatedAt        time.Time `gorm:"column:created_at" json:"createdAt"`
	CreatedBy        int64     `gorm:"column:created_by" json:"-"`
	Version          int       `gorm:"column:version;not null;default:1" json:"version"`
}

// TableName 固定表名。
func (Compare) TableName() string { return "res_compare" }

// ===== 常量（与 CHECK 约束逐字对齐）=====

// 断面定位方式（ck_series_dir）。
const (
	SectionDirectionExploreLine = "explore_line" // 沿勘探线
	SectionDirectionAzimuth     = "azimuth"      // 按方位等间距
	SectionDirectionManual      = "manual"       // 手工
)

// 轮廓类型（ck_polygon_kind）。
const (
	PolygonKindOre     = "ore"     // 矿体
	PolygonKindWaste   = "waste"   // 夹石（面积从矿体里扣）
	PolygonKindOutline = "outline" // 辅助轮廓（不参与面积）
)

// 尖灭方式（ck_taper_type）与依据（ck_taper_basis）。
const (
	TaperTypePoint = "to_point" // 尖灭到点
	TaperTypeLine  = "to_line"  // 尖灭到线

	TaperBasisHoleBoundary = "hole_boundary" // 工程控制边界
	TaperBasisFault        = "fault"         // 断层
	TaperBasisLithology    = "lithology"     // 岩性界线
	TaperBasisLevel        = "level"         // 中段
	TaperBasisManual       = "manual"        // 手工
)

// 外推方式（ck_extrap_type）。
const (
	ExtrapTypeScaleArea  = "scale_area"  // 缩放面积
	ExtrapTypeDistance   = "distance"    // 两侧距离
	ExtrapTypeAzimuthDip = "azimuth_dip" // 方位倾角扩展
)

// 品位口径（grade_policy，落计算链 manifest）。
const (
	GradePolicySectionAvg = "section_avg"   // 断面加权（当前无逐面品位，会回落）
	GradePolicyBlockAvg   = "block_avg"     // 块段平均
	GradePolicyHoleWeight = "hole_weighted" // 钻孔长度加权
)

// SectionMaxSections 单次切制的断面数上限。
//
// 50 m 间距、25 km 长度才会到 500 条，正常矿山远小于此。设上限是为了拦住
// 一个典型的误操作：把间距填成 0.5（以为单位是"百米"），于是一次要生成
// 3 万条断面，每条都要写两行几何——库里会留下几万条没人看的断面，
// 而且软删也清不干净（还有轮廓与计算明细挂着）。
const SectionMaxSections = 500

// sectionNoSuffix 断面号后缀（给人看的：0线 / 50线）。
const sectionNoSuffix = "线"
