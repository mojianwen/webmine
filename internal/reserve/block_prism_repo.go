// block_prism_repo.go 块段棱柱的三维取数（PG-43 三维增强 / S3）。
//
// 三维要的东西和列表页不一样：列表页要"能翻页、能筛选、带矿段号"，
// 三维要"一次拿全 + 带中段标高 + 带最近一次计算的厚度 + 谁和谁真重叠"。
// 所以不复用 BlockList（它有分页，一页 50 条画不出整片矿），这里专门写两条查询。
//
// 两条查询都不写库、不加事务：三维是只读快照，编辑保存后前端重拉一次即可。
package reserve

import (
	"context"
	"time"
)

// BlockPrismRow 一块的棱柱原料（一块一行，已 LEFT JOIN 出中段标高与最近一次计算）。
//
// 所有"可能没有"的列都用指针：没有中段 → LevelElevation 为 nil（三维把它放到未定位层），
// 没有计算 → ThicknessVertical 为 nil（三维只画轮廓线，**不猜厚度**）。
type BlockPrismRow struct {
	ID              int64    `gorm:"column:id"`
	BlockNo         string   `gorm:"column:block_no"`
	BlockName       *string  `gorm:"column:block_name"`
	BoundaryWKT     string   `gorm:"column:boundary_wkt"`
	ReserveCategory string   `gorm:"column:reserve_category"`
	SourceMode      string   `gorm:"column:source_mode"`
	CalcStatus      string   `gorm:"column:calc_status"`
	IsExtrapolated  bool     `gorm:"column:is_extrapolated"`
	LevelID         *int64   `gorm:"column:level_id"`
	LevelCode       *string  `gorm:"column:level_code"`
	LevelName       *string  `gorm:"column:level_name"`
	LevelElevation  *float64 `gorm:"column:level_elevation"`
	// FloorElevation 底板高程（B-06 回填，迁移 0021）。它比中段标高更该优先用：
	// 中段为空时这是唯一来源，中段不空时两者应当一致（不一致由回填接口报警告）。
	FloorElevation  *float64   `gorm:"column:floor_elevation"`
	FloorSource     *string    `gorm:"column:floor_source"`
	AreaHorizontal  *float64   `gorm:"column:area_horizontal"`
	ThicknessVert   *float64   `gorm:"column:thickness_vertical"`
	ThicknessUsed   *float64   `gorm:"column:thickness_used"`
	ThicknessSource *string    `gorm:"column:thickness_source"`
	ChainID         *int64     `gorm:"column:chain_id"`
	CalcAt          *time.Time `gorm:"column:calc_at"`
	CalcValid       *bool      `gorm:"column:calc_valid"`
	// 以下三项来自同一条"最近一次计算"（LATERAL 里一起取），给三维按品位着色与统计用。
	//
	// 为什么要跟着 thickness 一起从 LATERAL 取、而不是单独查一次：
	// 三维里"这块多厚"和"这块多富"必须来自**同一次计算**。分别取最近一次会得到
	// 「厚度来自第 3 次计算、品位来自第 5 次」的拼装块，图上完全看不出来，
	// 但拿它去对报表就会对不上。
	Tonnage   *float64 `gorm:"column:tonnage"`
	Volume    *float64 `gorm:"column:volume"`
	GradesRaw []byte   `gorm:"column:grades"`
}

// BlockPrismList 项目内所有块段的棱柱原料（按块段号排序，保证画面里顺序稳定）。
//
// 关键在 `LEFT JOIN LATERAL ... LIMIT 1`：一个块段可能被好几条计算链算过，
// 三维只能显示一种厚度。取"最近一次"（created_at desc, id desc 兜同毫秒），
// 而不是取平均——平均出来的厚度**不存在于任何一次计算里**，图上看着合理却对不上报表。
func (r *Repo) BlockPrismList(ctx context.Context, mineID, projectID int64) ([]BlockPrismRow, error) {
	rows := make([]BlockPrismRow, 0, 64)
	err := r.db.WithContext(ctx).Raw(`
		SELECT b.id, b.block_no, b.block_name,
		       ST_AsText(b.boundary) AS boundary_wkt,
		       b.reserve_category, b.source_mode, b.calc_status, b.is_extrapolated,
		       b.level_id, lv.code AS level_code, lv.name AS level_name, lv.elevation AS level_elevation,
		       b.floor_elevation, b.floor_source,
		       b.area_horizontal,
		       c.thickness_vertical, c.thickness_used, c.thickness_source,
		       c.chain_id, c.created_at AS calc_at, c.is_valid AS calc_valid,
		       c.tonnage, c.volume, c.grades
		FROM res_block b
		LEFT JOIN prj_level lv ON lv.id = b.level_id AND lv.deleted_at IS NULL
		LEFT JOIN LATERAL (
			SELECT bc.thickness_vertical, bc.thickness_used, bc.thickness_source,
			       bc.chain_id, bc.created_at, bc.is_valid,
			       bc.tonnage, bc.volume, bc.grades
			FROM res_block_calc bc
			WHERE bc.block_id = b.id AND bc.mine_id = b.mine_id
			ORDER BY bc.created_at DESC, bc.id DESC
			LIMIT 1
		) c ON true
		WHERE b.mine_id = ? AND b.project_id = ? AND b.deleted_at IS NULL
		ORDER BY b.block_no`, mineID, projectID).Scan(&rows).Error
	return nonNil(rows), err
}

// BlockOverlapPair 一对真正重叠的块段（id 对）。
type BlockOverlapPair struct {
	A int64 `gorm:"column:a_id"`
	B int64 `gorm:"column:b_id"`
}

// BlockOverlapPairs 项目内两两真正重叠的块段对（id 对，a < b）。
//
// 判定口径与写入时的 BlockOverlapWithin **必须逐字一致**：
// `ST_Intersects` + `ST_Area(ST_Intersection) > 1e-6`。
//
// 为什么不能用 `&&`（包围盒相交）：相邻块段共用一条边界，包围盒天然相交，
// 用 && 会把满屏邻居都标成"重叠"，那这个高亮就彻底没用了。
// 1e-6 m² 的容差也正是为了放过"共用边界"这种正常划块。
//
// 这里不加事务：查的都是已提交行，只读展示用；写入路径仍然走带 tx 的
// BlockOverlapWithin，两者别互相替代。
func (r *Repo) BlockOverlapPairs(ctx context.Context, mineID, projectID int64) ([]BlockOverlapPair, error) {
	out := make([]BlockOverlapPair, 0, 8)
	err := r.db.WithContext(ctx).Raw(`
		SELECT a.id AS a_id, b.id AS b_id
		FROM res_block a
		JOIN res_block b ON a.id < b.id
		WHERE a.mine_id = ? AND a.project_id = ? AND a.deleted_at IS NULL
		  AND b.mine_id = ? AND b.project_id = ? AND b.deleted_at IS NULL
		  AND ST_Intersects(a.boundary, b.boundary)
		  AND ST_Area(ST_Intersection(a.boundary, b.boundary)) > 1e-6
		ORDER BY a.block_no, b.block_no`,
		mineID, projectID, mineID, projectID).Scan(&out).Error
	return nonNil(out), err
}
