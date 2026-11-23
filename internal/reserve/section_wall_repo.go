// section_wall_repo.go 三维切片墙的批量读取（只读，不参与计算）。
//
// 为什么单独给一个"整系列轮廓"的查询：
//
//	切片墙要一次画完一个系列的所有断面。若复用 PolygonListBySection 循环，
//	5 条断面是 5 次往返（还能忍），50 条就是 50 次 DB 查询 + 50 次网络往返——
//	用户看到的是逐片刷出来的空架子，而不是"整个矿体连不连续"。
//
// 这条 SQL 只读、无副作用，也不进任何计算链（三维不参与储量口径），
// 所以放在 repo 层的读口上，不需要事务也不需要锁。
package reserve

import "context"

// PolygonListBySeries 系列下所有断面的轮廓（按桩号 → 矿体 → 夹石排序）。
//
// 排序不是随手写的：切片墙同屏叠很多面片，绘制顺序稳定才不会有"同一个数据两次
// 打开深浅不一样"的观感问题；矿体在前、夹石在后，也与 PolygonListBySection 一致。
func (r *Repo) PolygonListBySeries(ctx context.Context, mineID, seriesID int64) ([]SectionPolygon, error) {
	var rows []SectionPolygon
	err := r.db.WithContext(ctx).Raw(`
		SELECT p.id, p.mine_id, p.section_id, p.polygon_no, p.polygon_kind, p.area_value, p.vertex_count,
		       p.is_closed, p.is_self_intersect, p.is_extrapolated, p.source_segment_id,
		       p.created_at, p.updated_at, p.created_by, p.deleted_at, p.version,
		       ST_AsText(p.geom) AS geom_wkt
		FROM res_section_polygon p
		JOIN res_section s ON s.id = p.section_id
		WHERE p.mine_id = ? AND s.series_id = ?
		  AND p.deleted_at IS NULL AND s.deleted_at IS NULL
		ORDER BY s.station ASC, p.polygon_kind DESC, p.polygon_no ASC`, mineID, seriesID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	// 空系列必须回 []，不能是 nil（JSON null 会让前端 .filter() 直接崩，见 nonnull.go）
	return nonNil(rows), nil
}
