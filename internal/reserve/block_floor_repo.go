// block_floor_repo.go 块段底板高程的取数与回填（B-06）。
//
// 两条 SQL，分工很清楚：
//   - BlockFloorRows 一次拿全「算高程要的原料」：中段标高、关联矿段的起点深度、
//     孔口 Z、最近一次计算的垂直厚度。都是一对一/一对零，不会把行数放大。
//   - BlockFloorUpdate 回填一块，带 mine_id + deleted_at 守卫；影响 0 行说明块段
//     已被删或不属于该矿，调用方跳过即可，不必当成错误。
//
// 为什么不是一条 UPDATE ... FROM：块段只有几百个，逐条在事务里改反而更好读、
// 出错能定位到具体块段号；一条大 SQL 失败时只知道"整批挂了"。
package reserve

import (
	"context"

	"gorm.io/gorm"
)

// BlockFloorRow 一块的底板高程原料。
//
// 全部用指针：没有中段、没有关联矿段、孔口 Z 缺失、还没算过厚度，都是正常情形，
// 回填逻辑要能分别说出"卡在哪一级"，所以不能拿 0 当"没有"——0 在矿山高程里是合法值。
type BlockFloorRow struct {
	ID             int64    `gorm:"column:id"`
	BlockNo        string   `gorm:"column:block_no"`
	FloorElevation *float64 `gorm:"column:floor_elevation"`
	FloorSource    *string  `gorm:"column:floor_source"`
	LevelElevation *float64 `gorm:"column:level_elevation"`
	DepthFrom      *float64 `gorm:"column:depth_from"`
	CollarZ        *float64 `gorm:"column:collar_z"`
	ThicknessVert  *float64 `gorm:"column:thickness_vertical"`
}

// BlockFloorRows 项目内所有块段的高程原料（按块段号排序，统计结果稳定）。
func (r *Repo) BlockFloorRows(ctx context.Context, mineID, projectID int64) ([]BlockFloorRow, error) {
	rows := make([]BlockFloorRow, 0, 64)
	err := r.db.WithContext(ctx).Raw(`
		SELECT b.id, b.block_no, b.floor_elevation, b.floor_source,
		       lv.elevation AS level_elevation,
		       sg.depth_from,
		       ST_Z(h.collar) AS collar_z,
		       c.thickness_vertical
		FROM res_block b
		LEFT JOIN prj_level lv ON lv.id = b.level_id AND lv.deleted_at IS NULL
		LEFT JOIN res_segment sg ON sg.id = b.segment_id AND sg.deleted_at IS NULL
		LEFT JOIN geo_hole h ON h.id = sg.hole_id AND h.deleted_at IS NULL
		LEFT JOIN LATERAL (
			SELECT bc.thickness_vertical
			FROM res_block_calc bc
			WHERE bc.block_id = b.id AND bc.mine_id = b.mine_id
			ORDER BY bc.is_valid DESC, bc.created_at DESC, bc.id DESC
			LIMIT 1
		) c ON true
		WHERE b.mine_id = ? AND b.project_id = ? AND b.deleted_at IS NULL
		ORDER BY b.block_no`, mineID, projectID).Scan(&rows).Error
	return nonNil(rows), err
}

// BlockFloorUpdate 回填一块的底板高程与来源。
//
// 走 pick(tx)：回填要么全成要么全不成，中途失败留下"一半块段有高程"比没有更难排查。
// 影响 0 行 = 块段已被删（或不属于该矿），返回 false 让调用方记一条跳过原因。
func (r *Repo) BlockFloorUpdate(ctx context.Context, tx *gorm.DB, mineID, blockID, updatedBy int64,
	floor float64, source string) (bool, error) {
	res := r.pick(tx).WithContext(ctx).Exec(`
		UPDATE res_block
		   SET floor_elevation = ?, floor_source = ?, floor_filled_at = now(),
		       updated_by = ?, version = version + 1
		 WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`,
		floor, source, updatedBy, blockID, mineID)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}
