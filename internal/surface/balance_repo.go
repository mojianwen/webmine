// balance_repo.go 土方平衡结果（srf_balance）的数据访问。
//
// 这张表与 srf_volume_result 刻意保持同构：一张结果表、params jsonb 存诊断、
// is_valid 做失效标记、code 在同矿山内唯一（重算按编号覆盖）。
// 不这么对齐的话，前端要写第二套"结果是否还有效"的判断，两套逻辑迟早会不一致。
package surface

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"gorm.io/gorm"
)

// Balance srf_balance 的 GORM 映射（B-05）。
type Balance struct {
	ID         int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID     int64      `gorm:"column:mine_id" json:"mineId"`
	ProjectID  *int64     `gorm:"column:project_id" json:"projectId"`
	Code       string     `gorm:"column:code" json:"code"`
	DtmID      int64      `gorm:"column:dtm_id" json:"dtmId"`
	Boundary   polygonWKT `gorm:"column:boundary" json:"-"`
	TargetMode string     `gorm:"column:target_mode" json:"targetMode"`
	// 指定标高（elevation 模式）；balance 模式下按 ck_balance_target_pair 必须为空
	TargetElevation  *float64  `gorm:"column:target_elevation" json:"targetElevation"`
	BalanceElevation *float64  `gorm:"column:balance_elevation" json:"balanceElevation"`
	ClipVolume       float64   `gorm:"column:clip_volume" json:"clipVolume"`
	FillVolume       float64   `gorm:"column:fill_volume" json:"fillVolume"`
	BalanceError     float64   `gorm:"column:balance_error" json:"balanceError"`
	Iterations       int       `gorm:"column:iterations" json:"iterations"`
	IsConverged      bool      `gorm:"column:is_converged" json:"isConverged"`
	Params           []byte    `gorm:"column:params" json:"-"`
	IsValid          bool      `gorm:"column:is_valid" json:"isValid"`
	CreatedAt        time.Time `gorm:"column:created_at" json:"createdAt"`
	CreatedBy        int64     `gorm:"column:created_by" json:"createdBy"`
}

// TableName 固定表名。
func (Balance) TableName() string { return "srf_balance" }

// BalanceInsert 插入平衡结果。
func (r *Repo) BalanceInsert(ctx context.Context, tx *gorm.DB, b *Balance) error {
	return r.pick(tx).WithContext(ctx).Create(b).Error
}

// BalanceBoundary 求土方平衡的计算范围：DTM 边界 ∧（可选）用户范围。
//
// 与 BoundaryIntersection 的差别只有一个：这里只有一期 DTM，没有"两期交集"。
// 但"用户范围"这一层优先级照旧——用户圈了一块地算平整，结果就不能溢出到
// 圈外去（那里没有设计意图，也没有必要挖填）。
//
// 返回值语义与 BoundaryIntersection 一致：wkt 是面积最大部件的 2D WKT
// （srf_balance.boundary 是 Polygon 不是 MultiPolygon），parts 是部件数。
func (r *Repo) BalanceBoundary(ctx context.Context, mineID, dtmID int64, userWKT string) (wkt string, area float64, parts int, err error) {
	base := `ST_Force2D(ST_CollectionExtract(d.boundary, 3))`
	var args []any
	if userWKT != "" {
		base = `ST_Force2D(ST_CollectionExtract(ST_Intersection(` + base +
			`, ST_GeomFromText(?, 0)), 3))`
		args = append(args, userWKT)
	}
	args = append(args, dtmID, mineID)
	q := `
WITH inter AS (
    SELECT ` + base + ` AS g
      FROM srf_dtm d
     WHERE d.id = ? AND d.mine_id = ? AND d.deleted_at IS NULL
), parts AS (
    SELECT (ST_Dump(g)).geom AS p FROM inter WHERE g IS NOT NULL
)
SELECT ST_AsText(p) AS wkt, ST_Area(p) AS area, (SELECT COUNT(*) FROM parts) AS parts
  FROM parts
 WHERE NOT ST_IsEmpty(p)
 ORDER BY ST_Area(p) DESC
 LIMIT 1`
	row := r.db.WithContext(ctx).Raw(q, args...).Row()
	var wktStr string
	var areaF float64
	var p int64
	// 用 Row().Scan 按列序取值：GORM 把 "wkt/area" 映射到匿名字段时会静默给 0
	// （M4 构网那次踩过，查了半天）。
	if err := row.Scan(&wktStr, &areaF, &p); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", 0, 0, ErrNotFound
		}
		return "", 0, 0, err
	}
	return wktStr, areaF, int(p), nil
}

// BalanceGet 取平衡结果（带 mine 隔离）。
func (r *Repo) BalanceGet(ctx context.Context, mineID, id int64) (*Balance, error) {
	var b Balance
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ?", id, mineID).
		First(&b).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// BalanceList 平衡结果列表（按时间倒序，limit 上限 200）。
func (r *Repo) BalanceList(ctx context.Context, mineID, projectID, dtmID int64, limit int) ([]Balance, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := r.db.WithContext(ctx).Where("mine_id = ?", mineID)
	if projectID > 0 {
		q = q.Where("project_id = ?", projectID)
	}
	if dtmID > 0 {
		q = q.Where("dtm_id = ?", dtmID)
	}
	var out []Balance
	if err := q.Order("id DESC").Limit(limit).Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// InvalidateBalancesByDtmID 把引用了指定 DTM 的平衡结果置为失效（只打标记，不改数值）。
//
// 与 InvalidateVolumesByDtmID 同一个理由：挖填量是"某一版图形上的结果"，
// 图形换了它就是历史数据，删了报表解释不清、留着又会被当现行值用。
func (r *Repo) InvalidateBalancesByDtmID(ctx context.Context, tx *gorm.DB, mineID, dtmID int64, reason string) (int64, error) {
	res := r.pick(tx).WithContext(ctx).Exec(
		`UPDATE srf_balance b
		    SET is_valid = false,
		        params = coalesce(b.params, '{}'::jsonb)
		                 || jsonb_build_object('invalidReason', ?::text, 'invalidatedAt', now())
		  WHERE b.mine_id = ? AND b.is_valid AND b.dtm_id = ?`,
		reason, mineID, dtmID)
	return res.RowsAffected, res.Error
}

// InvalidateBalancesByDtmCode 把引用了该编号 DTM（任意版本）的平衡结果置为失效。
//
// 按编号而不是按 id：构网"同编号重算"会新增一版行，用户的心智是"这份数据的
// 图形变了"，平衡结果跟着失格才符合直觉。
func (r *Repo) InvalidateBalancesByDtmCode(ctx context.Context, tx *gorm.DB, mineID int64, code, reason string) (int64, error) {
	res := r.pick(tx).WithContext(ctx).Exec(
		`UPDATE srf_balance b
		    SET is_valid = false,
		        params = coalesce(b.params, '{}'::jsonb)
		                 || jsonb_build_object('invalidReason', ?::text, 'invalidatedAt', now())
		  WHERE b.mine_id = ? AND b.is_valid
		    AND EXISTS (SELECT 1 FROM srf_dtm d
		                 WHERE d.id = b.dtm_id AND d.mine_id = ? AND d.code = ?)`,
		reason, mineID, mineID, code)
	return res.RowsAffected, res.Error
}
