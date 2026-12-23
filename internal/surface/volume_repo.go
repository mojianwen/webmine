// volume_repo.go 体积结果与分层明细的数据访问。
//
// 一张结果表 + 一张分层明细表，写入永远是"一个事务里先删后插分层、再写结果"：
// 分开写会留下"结果有、分层少一层"的半套数据，而 layerSumMatches 正是拿它
// 和总量对账的——半套数据会让前端看到 false 却查不出原因。
package surface

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// VolumeResult srf_volume_result 的 GORM 映射。
//
// net_volume 是 GENERATED ALWAYS 列，用 gorm:"->" 标成只读：不加这个标记，
// GORM 的 Create 会把它带进 INSERT，PostgreSQL 直接报"不允许插入生成列"。
type VolumeResult struct {
	ID           int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID       int64      `gorm:"column:mine_id" json:"mineId"`
	ProjectID    *int64     `gorm:"column:project_id" json:"projectId"`
	Code         string     `gorm:"column:code" json:"code"`
	Method       string     `gorm:"column:method" json:"method"`
	UpperDtmID   *int64     `gorm:"column:upper_dtm_id" json:"upperDtmId"`
	LowerDtmID   *int64     `gorm:"column:lower_dtm_id" json:"lowerDtmId"`
	Boundary     polygonWKT `gorm:"column:boundary" json:"-"`
	ClipVolume   float64    `gorm:"column:clip_volume" json:"clipVolume"`
	FillVolume   float64    `gorm:"column:fill_volume" json:"fillVolume"`
	NetVolume    float64    `gorm:"column:net_volume;->" json:"netVolume"`
	GridSpacing  *float64   `gorm:"column:grid_spacing" json:"gridSpacing"`
	MinThickness *float64   `gorm:"column:min_thickness" json:"minThickness"`
	LayerDSL     *string    `gorm:"column:layer_dsl" json:"layerDsl"`
	Params       []byte     `gorm:"column:params" json:"-"`
	IsValid      bool       `gorm:"column:is_valid" json:"isValid"`
	CreatedAt    time.Time  `gorm:"column:created_at" json:"createdAt"`
	CreatedBy    int64      `gorm:"column:created_by" json:"createdBy"`
}

// TableName 固定表名。
func (VolumeResult) TableName() string { return "srf_volume_result" }

// VolumeLayer srf_volume_layer 的 GORM 映射（net_volume 同样是生成列）。
type VolumeLayer struct {
	ID             int64   `gorm:"column:id;primaryKey"`
	MineID         int64   `gorm:"column:mine_id"`
	VolumeResultID int64   `gorm:"column:volume_result_id"`
	Seq            int     `gorm:"column:seq"`
	LayerFrom      float64 `gorm:"column:layer_from"`
	LayerTo        float64 `gorm:"column:layer_to"`
	IsLastClosed   bool    `gorm:"column:is_last_closed"`
	ClipVolume     float64 `gorm:"column:clip_volume"`
	FillVolume     float64 `gorm:"column:fill_volume"`
	NetVolume      float64 `gorm:"column:net_volume;->"`
}

// TableName 固定表名。
func (VolumeLayer) TableName() string { return "srf_volume_layer" }

// VolumeInsert 插入体积结果（net_volume 由数据库生成列算，不在这里赋值）。
func (repo *Repo) VolumeUpsert(ctx context.Context, tx *gorm.DB, result *VolumeResult) error {
	write := repo.pick(tx).WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "mine_id"}, {Name: "code"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"method", "upper_dtm_id", "lower_dtm_id", "boundary", "clip_volume", "fill_volume",
			"grid_spacing", "min_thickness", "layer_dsl", "params", "is_valid",
		}),
		Where: clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "srf_volume_result.project_id IS NOT DISTINCT FROM EXCLUDED.project_id"}}},
	}, clause.Returning{Columns: []clause.Column{{Name: "id"}}}).Create(result)
	if write.Error != nil {
		return write.Error
	}
	if write.RowsAffected == 0 {
		return gorm.ErrDuplicatedKey
	}
	return tx.WithContext(ctx).Where("mine_id = ? AND volume_result_id = ?", result.MineID, result.ID).Delete(&VolumeLayer{}).Error
}

// VolumeGet 取体积结果（带 mine 隔离）。
func (r *Repo) VolumeGet(ctx context.Context, mineID, id int64) (*VolumeResult, error) {
	var v VolumeResult
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ?", id, mineID).
		First(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// VolumeList 体积结果列表（按时间倒序，limit 上限 200）。
func (r *Repo) VolumeList(ctx context.Context, mineID, projectID int64, limit int) ([]VolumeResult, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := r.db.WithContext(ctx).Where("mine_id = ?", mineID)
	if projectID > 0 {
		q = q.Where("project_id = ?", projectID)
	}
	var out []VolumeResult
	if err := q.Order("id DESC").Limit(limit).Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// VolumeByPair 取同一对上下期 DTM 已有结果（用于两法互校时找另一种方法的结果）。
//
// 只要 is_valid 的：拿一条已失效（DTM 已重算/删除）的结果去"互校"，
// 差异大小说明的是数据换了版本，不是两种算法不一致，会误导人。
func (r *Repo) VolumeByPair(ctx context.Context, mineID, upperID, lowerID int64) ([]VolumeResult, error) {
	var out []VolumeResult
	err := r.db.WithContext(ctx).
		Where("mine_id = ? AND upper_dtm_id = ? AND lower_dtm_id = ? AND is_valid", mineID, upperID, lowerID).
		Order("id DESC").Limit(10).Find(&out).Error
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ChunkMetaByDtm 某 DTM 的分块元数据（不含 data 字节）。
//
// 体积算量按块流式读取：500 万点 DTM 一次把全部 data 拉进内存会是几百 MB，
// 而算量只需要"一块一块解码后合并"。file_id 与 byte_size 必须带上，
// 否则大块（落对象存储的那些）会读不出来。
func (r *Repo) ChunkMetaByDtm(ctx context.Context, mineID, dtmID int64) ([]MeshChunk, error) {
	var out []MeshChunk
	err := r.db.WithContext(ctx).
		Select("id, mine_id, dtm_id, chunk_no, chunk_x, chunk_y, lod_level, vertex_count, face_count, z_min, z_max, byte_size, file_id").
		Where("mine_id = ? AND dtm_id = ? AND lod_level = 0", mineID, dtmID).
		Order("chunk_no ASC").Find(&out).Error
	if err != nil {
		return nil, err
	}
	return out, nil
}

// VolumeLayersInsert 批量写分层明细。
func (r *Repo) VolumeLayersInsert(ctx context.Context, tx *gorm.DB, rows []VolumeLayer) error {
	if len(rows) == 0 {
		return nil
	}
	return r.pick(tx).WithContext(ctx).CreateInBatches(&rows, 50).Error
}

// VolumeLayers 取某结果的全部分层（按层序升序）。
func (r *Repo) VolumeLayers(ctx context.Context, mineID, volumeID int64) ([]VolumeLayer, error) {
	var out []VolumeLayer
	err := r.db.WithContext(ctx).
		Where("mine_id = ? AND volume_result_id = ?", mineID, volumeID).
		Order("seq ASC").Find(&out).Error
	if err != nil {
		return nil, err
	}
	return out, nil
}

// BoundaryIntersection 求两期 DTM 边界（可再与用户范围）的交集。
//
// 返回值：
//   - wkt：取面积最大部件的 2D WKT（srf_volume_result.boundary 是 Polygon 不是 MultiPolygon，
//     多部件时只能存一个，所以把部件数一起返回，让上层在 params 里留痕）；
//   - area：该部件面积；parts：交集共有几个部件。
//
// userWKT 非空时做三重交集：用户范围 ∧ 上期 ∧ 下期。只和上期求交会让范围
// 溢出到下期没数据的地方，那里两期都采不到高程，结果是"算出来偏小但没报错"。
func (r *Repo) BoundaryIntersection(ctx context.Context, mineID, upperID, lowerID int64, userWKT string) (wkt string, area float64, parts int, err error) {
	base := `ST_Force2D(ST_CollectionExtract(ST_Intersection(u.boundary, l.boundary), 3))`
	// 参数顺序按 SQL 文本里占位符出现的先后排：用户范围在 CTE 的 SELECT 里，
	// 早于 WHERE 的 id 条件。位置参数对不上会报"could not determine data type
	// of parameter"，错误还长得很像 SQL 语法问题。
	var args []any
	if userWKT != "" {
		base = `ST_Force2D(ST_CollectionExtract(ST_Intersection(` + base +
			`, ST_GeomFromText(?, 0)), 3))`
		args = append(args, userWKT)
	}
	// 两个 id + 两次 mine_id（u 与 l 各一个，少一个就会参数不足）
	args = append(args, upperID, lowerID, mineID, mineID)
	q := `
WITH inter AS (
    SELECT ` + base + ` AS g
      FROM srf_dtm u, srf_dtm l
     WHERE u.id = ? AND l.id = ? AND u.mine_id = ? AND l.mine_id = ?
), parts AS (
    SELECT (ST_Dump(g)).geom AS p FROM inter WHERE g IS NOT NULL
)
SELECT ST_AsText(p) AS wkt, ST_Area(p) AS area, (SELECT COUNT(*) FROM parts) AS parts
  FROM parts
 ORDER BY ST_Area(p) DESC
 LIMIT 1`
	row := r.db.WithContext(ctx).Raw(q, args...).Row()
	var wktStr string
	var areaF float64
	var p int64
	// 用 Row().Scan 按列序取值，不 Scan 到匿名结构：GORM 对 "wkt/area" 这类
	// 列名映射到匿名字段时会静默给 0（M4 构网那次踩过，查了半天）。
	if err := row.Scan(&wktStr, &areaF, &p); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", 0, 0, ErrNotFound
		}
		return "", 0, 0, err
	}
	return wktStr, areaF, int(p), nil
}
