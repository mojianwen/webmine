// block_model.go 块段（M3 主线2）的三张表映射与对外视图。
//
// 依据《webMine 系统概要设计说明书》：
//   - 5.5 表 47 res_block / 表 48 res_calc_chain / 表 49 res_block_calc
//   - C.3 F-C07~F-C12（投影面积与厚度、三角网块段、手工块段、厚度计算方式、合并分解、块段报告）
//
// 与 segment 模型的两处形态差异（都是表结构决定的，不是偷懒）：
//
//	① boundary 是 PostGIS geometry(Polygon,0)，GORM 不认识这个类型。所以它
//	   不进 GORM 的写入路径，读写都走原生 SQL 的 ST_GeomFromText / ST_AsText；
//	   结构体里用 `gorm:"-"` 的字段承接，避免 INSERT 时把 WKT 文本塞进 geometry 列。
//	② res_block_calc 没有 updated_at / version：计算结果是一次性快照，
//	   要改就换一条 calc chain 重算（BR-01「只追加」）。
package reserve

import (
	"time"
)

// ===== 表 47/80 res_block 块段 =====

// Block 块段。
//
// SegmentID 可空：三角网块段可以跨越多个矿段，甚至不挂矿段（F-C08）。
// 但「不挂矿段」的块段拿不到厚度来源，计算时会要求手填厚度（见 block_service.go）。
type Block struct {
	ID              int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID          int64      `gorm:"column:mine_id" json:"mineId"`
	ProjectID       int64      `gorm:"column:project_id" json:"projectId"`
	SegmentID       *int64     `gorm:"column:segment_id" json:"segmentId"`
	BlockNo         string     `gorm:"column:block_no" json:"blockNo"`
	BlockName       *string    `gorm:"column:block_name" json:"blockName"`
	AreaHorizontal  *float64   `gorm:"column:area_horizontal" json:"areaHorizontal"`
	AreaVertical    *float64   `gorm:"column:area_vertical" json:"areaVertical"`
	AreaTrue        *float64   `gorm:"column:area_true" json:"areaTrue"`
	ReserveCategory string     `gorm:"column:reserve_category" json:"reserveCategory"`
	SourceMode      string     `gorm:"column:source_mode" json:"sourceMode"`
	LevelID         *int64     `gorm:"column:level_id" json:"levelId"`
	ExploreLine     *string    `gorm:"column:explore_line" json:"exploreLine"`
	HoleCount       int        `gorm:"column:hole_count" json:"holeCount"`
	IsExtrapolated  bool       `gorm:"column:is_extrapolated" json:"isExtrapolated"`
	CalcStatus      string     `gorm:"column:calc_status" json:"calcStatus"`
	CreatedAt       time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt       time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy       int64      `gorm:"column:created_by" json:"-"`
	UpdatedBy       int64      `gorm:"column:updated_by" json:"-"`
	DeletedAt       *time.Time `gorm:"column:deleted_at" json:"-"`
	// 与其他表同一条规矩：default:1 让 GORM 在零值时省略该列，否则新行写成 version=0。
	Version int     `gorm:"column:version;not null;default:1" json:"version"`
	Remark  *string `gorm:"column:remark" json:"remark"`

	// FloorElevation 底板高程（m），三维棱柱的起算面（B-06，迁移 0021）。
	//
	// 只有 floor_source 同时有值时才有意义（库里有 ck_block_floor_pair 约束）：
	// 高程是"数"，来源是"这个数怎么来的"，缺一边就等于没有。
	FloorElevation *float64   `gorm:"column:floor_elevation" json:"floorElevation"`
	FloorSource    *string    `gorm:"column:floor_source" json:"floorSource"`
	FloorFilledAt  *time.Time `gorm:"column:floor_filled_at" json:"floorFilledAt"`

	// Boundary 块段边界（WKT，SRID=0 平面坐标）。只读列：查询用 ST_AsText 起别名
	// boundary_wkt 带出（`->` 标记让 GORM 在 INSERT 时跳过它）；写入走原生 SQL 的
	// ST_GeomFromText(?, 0)。直接让 GORM 写 geometry 列会把它当文本插，报类型错。
	Boundary string `gorm:"column:boundary_wkt;->" json:"boundary"`
}

// TableName 固定表名。
func (Block) TableName() string { return "res_block" }

// ===== 表 48/80 res_calc_chain 计算链快照 =====

// CalcChain 计算链快照（只追加）。
//
// BR-01：缺一项结果不合法。这里是「这份储量是按什么算的」的唯一答案，
// 报告的计算依据页直接渲染它——所以字段多且一个都不能省。
type CalcChain struct {
	ID                 int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID             int64     `gorm:"column:mine_id" json:"mineId"`
	ProjectID          int64     `gorm:"column:project_id" json:"projectId"`
	Code               string    `gorm:"column:code" json:"code"`
	CalcType           string    `gorm:"column:calc_type" json:"calcType"`
	DatasetVersionID   int64     `gorm:"column:dataset_version_id" json:"datasetVersionId"`
	CutoffSchemeID     *int64    `gorm:"column:cutoff_scheme_id" json:"cutoffSchemeId"`
	CompositeSchemeID  *int64    `gorm:"column:composite_scheme_id" json:"compositeSchemeId"`
	UnitSchemeID       int64     `gorm:"column:unit_scheme_id" json:"unitSchemeId"`
	UnitFactorID       int64     `gorm:"column:unit_factor_id" json:"unitFactorId"`
	ThicknessType      string    `gorm:"column:thickness_type" json:"thicknessType"`
	ProjectionType     string    `gorm:"column:projection_type" json:"projectionType"`
	OreDip             *float64  `gorm:"column:ore_dip" json:"oreDip"`
	VolumeFormula      *string   `gorm:"column:volume_formula" json:"volumeFormula"`
	DensityMode        string    `gorm:"column:density_mode" json:"densityMode"`
	DensityValue       *float64  `gorm:"column:density_value" json:"densityValue"`
	DensitySampleCount *int      `gorm:"column:density_sample_count" json:"densitySampleCount"`
	MoistureEnabled    bool      `gorm:"column:moisture_enabled" json:"moistureEnabled"`
	InputManifest      []byte    `gorm:"column:input_manifest" json:"-"`
	SoftwareVersion    string    `gorm:"column:software_version" json:"softwareVersion"`
	CreatedAt          time.Time `gorm:"column:created_at" json:"createdAt"`
	CreatedBy          int64     `gorm:"column:created_by" json:"-"`
}

// TableName 固定表名。
func (CalcChain) TableName() string { return "res_calc_chain" }

// ===== 表 49/80 res_block_calc 块段计算 =====

// BlockCalc 块段计算结果（一次计算一行，按 chain 隔离）。
type BlockCalc struct {
	ID                  int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID              int64     `gorm:"column:mine_id" json:"mineId"`
	ProjectID           int64     `gorm:"column:project_id" json:"projectId"`
	BlockID             int64     `gorm:"column:block_id" json:"blockId"`
	ChainID             int64     `gorm:"column:chain_id" json:"chainId"`
	AreaValue           float64   `gorm:"column:area_value" json:"areaValue"`
	AreaType            string    `gorm:"column:area_type" json:"areaType"`
	ThicknessTrue       float64   `gorm:"column:thickness_true" json:"thicknessTrue"`
	ThicknessVertical   float64   `gorm:"column:thickness_vertical" json:"thicknessVertical"`
	ThicknessHorizontal float64   `gorm:"column:thickness_horizontal" json:"thicknessHorizontal"`
	ThicknessUsed       float64   `gorm:"column:thickness_used" json:"thicknessUsed"`
	ThicknessSource     string    `gorm:"column:thickness_source" json:"thicknessSource"`
	Volume              float64   `gorm:"column:volume" json:"volume"`
	Density             float64   `gorm:"column:density" json:"density"`
	Tonnage             *float64  `gorm:"column:tonnage" json:"tonnage"`
	Grades              []byte    `gorm:"column:grades" json:"-"`
	MetalMass           []byte    `gorm:"column:metal_mass" json:"-"`
	ReserveCategory     string    `gorm:"column:reserve_category" json:"reserveCategory"`
	IsExtrapolated      bool      `gorm:"column:is_extrapolated" json:"isExtrapolated"`
	IsValid             bool      `gorm:"column:is_valid" json:"isValid"`
	CreatedAt           time.Time `gorm:"column:created_at" json:"createdAt"`
}

// TableName 固定表名。
func (BlockCalc) TableName() string { return "res_block_calc" }

// ===== 常量（与 CHECK 约束逐字对齐）=====

// 块段划分方式（ck_block_source）。
const (
	BlockSourceTIN      = "tin"       // 三角网块段（依赖 M4 曲面/图形模块）
	BlockSourceManual   = "manual"    // 手工划块（画多边形）
	BlockSourceAutoLine = "auto_line" // 按勘探线自动划分
)

// 块段计算状态（ck_block_calc_status）。
const (
	BlockCalcPending    = "pending"
	BlockCalcCalculated = "calculated"
	BlockCalcStale      = "stale"
)

// 面积口径（ck_blockcalc_area_type）。
const (
	AreaTypeHorizontal    = "horizontal"
	AreaTypeVerticalLong  = "vertical_long"
	AreaTypeVerticalCross = "vertical_cross"
	AreaTypeTrue          = "true"
)

// 厚度来源（ck_blockcalc_thickness_src）。
const (
	ThicknessSourceMeasuredAvg  = "measured_avg" // 块段覆盖矿段的实测厚度加权平均
	ThicknessSourceDipConvert   = "dip_convert"  // 由视厚度/法距按倾角换算
	ThicknessSourceManual       = "manual"       // 手工填（必须在 remark 写依据）
	ThicknessSourceExtrapolated = "extrapolated" // 外推块段借用相邻块段厚度
)

// 计算类型（ck_chain_type）。
const (
	ChainTypeBlock   = "block"
	ChainTypeSection = "section"
)

// calcChainCodePrefix 计算链编号前缀（项目内唯一，uq_res_calc_chain_code）。
const calcChainCodePrefix = "CH"

// blockNoPrefix 块段号前缀（项目内唯一，uq_res_block_no）。
const blockNoPrefix = "B"
