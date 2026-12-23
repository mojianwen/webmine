// grade_repo.go 腰线（sur_grade_line）的数据访问层。
//
// 唯一索引是 (tunnel_id, code) WHERE deleted_at IS NULL，没有 mine_id——
// 因为 tunnel_id 已经带矿（sur_tunnel.mine_id 是隔离的第一道闸）。所以
// ON CONFLICT 的推断必须写成 (tunnel_id, code) + 同一段谓词。
package survey

import (
	"context"

	"gorm.io/gorm"
)

// GradeLineRow sur_grade_line 的一行。
type GradeLineRow struct {
	DetailSnapshot []byte   `gorm:"column:detail_snapshot"`
	ID             int64    `gorm:"column:id"`
	TunnelID       int64    `gorm:"column:tunnel_id"`
	Code           string   `gorm:"column:code"`
	GeomWKT        string   `gorm:"column:geom_wkt"`
	ExtendStart    float64  `gorm:"column:extend_start"`
	ExtendEnd      float64  `gorm:"column:extend_end"`
	DensifyDist    float64  `gorm:"column:densify_dist"`
	AvgSlope       *float64 `gorm:"column:avg_slope"`
	MaxSlope       *float64 `gorm:"column:max_slope"`
	SlopeDirection *string  `gorm:"column:slope_direction"`
	IsMonotonic    bool     `gorm:"column:is_monotonic"`
	PointCount     int      `gorm:"column:point_count"`
	Length         *float64 `gorm:"column:length"`
	CreatedAt      string   `gorm:"column:created_at"`
	UpdatedAt      string   `gorm:"column:updated_at"`
	Version        int      `gorm:"column:version"`
}

// UpsertGradeLine 按 (tunnel_id, code) 覆盖写入腰线，回填 id 与 version。
//
// 为什么是覆盖而不是"每次新建一条"：
//   - 同一巷道的腰线是**唯一的一条基准线**，重生成时应替换而不是并列两条
//     （并列之后出图会画出两条几乎重合的线，用户分不清哪条是当前的）；
//   - 唯一索引本来就只允许 (tunnel_id, code) 一条，插第二次是 23505。
//
// 用 upsert 而不是"先软删再插"：软删会把 id 换掉，而回执里要回同一条记录的 id
// 给前端刷新选中项；换 id 之后前端拿旧 id 再查详情就是 10001。
func (r *Repo) UpsertGradeLine(ctx context.Context, tx *gorm.DB, mineID, userID int64, g *GradeLineRow) error {
	const q = `INSERT INTO sur_grade_line AS gl
		(mine_id, tunnel_id, code, geom, extend_start, extend_end, densify_dist,
		 avg_slope, max_slope, slope_direction, is_monotonic, created_by, detail_snapshot)
		VALUES (?, ?, ?, ST_GeomFromText(?, 0), ?, ?, ?, ?, ?, ?, ?, ?, ?::jsonb)
		ON CONFLICT (tunnel_id, code) WHERE deleted_at IS NULL DO UPDATE SET
		    geom            = EXCLUDED.geom,
		    detail_snapshot = EXCLUDED.detail_snapshot,
		    extend_start    = EXCLUDED.extend_start,
		    extend_end      = EXCLUDED.extend_end,
		    densify_dist    = EXCLUDED.densify_dist,
		    avg_slope       = EXCLUDED.avg_slope,
		    max_slope       = EXCLUDED.max_slope,
		    slope_direction = EXCLUDED.slope_direction,
		    is_monotonic    = EXCLUDED.is_monotonic,
		    updated_at      = now(),
		    version         = gl.version + 1
		RETURNING id, version`
	var out struct {
		ID      int64 `gorm:"column:id"`
		Version int   `gorm:"column:version"`
	}
	err := r.conn(tx).WithContext(ctx).Raw(q,
		mineID, g.TunnelID, g.Code, g.GeomWKT,
		g.ExtendStart, g.ExtendEnd, g.DensifyDist,
		g.AvgSlope, g.MaxSlope, g.SlopeDirection, g.IsMonotonic, userID, g.DetailSnapshot,
	).Scan(&out).Error
	if err != nil {
		return err
	}
	g.ID, g.Version = out.ID, out.Version
	return nil
}

// ListGradeLines 按巷道取腰线（tunnelID 为 0 时返回该矿全部，供列表页）。
func (r *Repo) ListGradeLines(ctx context.Context, mineID, tunnelID int64, limit int) ([]GradeLineRow, error) {
	if limit <= 0 {
		limit = 200
	}
	const q = `SELECT gl.id, gl.tunnel_id, gl.code,
		       gl.detail_snapshot,
		       CASE WHEN gl.detail_snapshot IS NULL THEN ST_AsText(gl.geom) ELSE '' END AS geom_wkt,
		       gl.extend_start, gl.extend_end, gl.densify_dist,
		       gl.avg_slope, gl.max_slope, gl.slope_direction, gl.is_monotonic,
		       COALESCE(ST_NPoints(gl.geom), 0) AS point_count,
		       CASE WHEN gl.geom IS NULL THEN NULL ELSE ST_Length(gl.geom) END AS length,
		       to_char(gl.created_at, 'YYYY-MM-DD"T"HH24:MI:SSOF') AS created_at,
		       to_char(gl.updated_at, 'YYYY-MM-DD"T"HH24:MI:SSOF') AS updated_at,
		       gl.version
		FROM sur_grade_line gl
		WHERE gl.mine_id = ? AND gl.deleted_at IS NULL
		  AND (? = 0 OR gl.tunnel_id = ?)
		ORDER BY gl.tunnel_id, gl.code
		LIMIT ?`
	var rows []GradeLineRow
	if err := r.db.WithContext(ctx).Raw(q, mineID, tunnelID, tunnelID, limit).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []GradeLineRow{}
	}
	return rows, nil
}

// GetGradeLine 取一条腰线。
func (r *Repo) GetGradeLine(ctx context.Context, mineID, id int64) (*GradeLineRow, error) {
	rows, err := r.ListGradeLines(ctx, mineID, 0, 2000)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if rows[i].ID == id {
			return &rows[i], nil
		}
	}
	return nil, ErrNotFound
}

// DeleteGradeLine 软删（界面"删除腰线"用）。
func (r *Repo) DeleteGradeLine(ctx context.Context, tx *gorm.DB, mineID, id int64) error {
	const q = `UPDATE sur_grade_line SET deleted_at = now(), updated_at = now(),
		version = version + 1
		WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`
	res := r.conn(tx).WithContext(ctx).Exec(q, id, mineID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}
