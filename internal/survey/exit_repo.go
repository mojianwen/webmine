// exit_repo.go 出口检查的持久化（sur_exit_check）与邻域查询。
//
// 邻域查询为什么放在 SQL 而不是把断面全捞回 Go 里算：
//
//	一条实体要查 2~4 个环，每个环要在一万级断面里找 0.5 m 内的邻居。
//	捞回 Go 算就是每次传输一万个多边形，而 PostGIS 的 ST_3DDWithin 在库里
//	一次判定完成。这不是"性能优化"，是这一层本来就该干的事。
package survey

import (
	"context"
	"fmt"
	"math"
	"strings"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/pkg/geom"
)

// ExitCheckRow sur_exit_check 的一行。
type ExitCheckRow struct {
	ID              int64    `gorm:"column:id"`
	Seq             int      `gorm:"column:seq"`
	ExitPointWKT    string   `gorm:"column:exit_point_wkt"`
	IsFalseExit     bool     `gorm:"column:is_false_exit"`
	ControlObjectID *int64   `gorm:"column:control_object_id"`
	Status          string   `gorm:"column:status"`
	Note            *string  `gorm:"column:note"`
	ConfirmedBy     *int64   `gorm:"column:confirmed_by"`
	ConfirmedAt     *string  `gorm:"column:confirmed_at"`
	Distance        *float64 `gorm:"column:distance"`
	AngleDeg        *float64 `gorm:"column:angle_deg"`
	EdgeCount       *int     `gorm:"column:edge_count"`
	// Offset 端面形心相对中线的横向偏移（m）：断面形状的固有偏心，
	// 不参与阈值判定，但必须与 Distance 一起显示——否则用户看到
	// "沿走向偏离 0.004 m" 会以为哪里不对（现场那个 0.829 m 的偏心是真数）。
	Offset      *float64 `gorm:"column:offset_m"`
	NeighborRef *string  `gorm:"column:neighbor_ref"`
}

// SolidGeomRow 实体的几何与归属导线。
type SolidGeomRow struct {
	GeomWKT         string   `gorm:"column:geom_wkt"`
	MergedTunnelIDs string   `gorm:"column:merged_tunnel_ids"`
	ExitCheckPassed bool     `gorm:"column:exit_check_passed"`
	Volume          *float64 `gorm:"column:volume"`
}

// SolidGeom 取实体几何（PolyhedralSurfaceZ 的 WKT）与归属导线。
func (r *Repo) SolidGeom(ctx context.Context, mineID, solidID int64) (*SolidGeomRow, error) {
	const q = `SELECT COALESCE(ST_AsText(geom), '') AS geom_wkt,
		merged_tunnel_ids::text AS merged_tunnel_ids,
		exit_check_passed, volume
		FROM sur_solid WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`
	var row SolidGeomRow
	if err := r.db.WithContext(ctx).Raw(q, solidID, mineID).Scan(&row).Error; err != nil {
		return nil, err
	}
	if row.GeomWKT == "" {
		// 几何为空有两种可能：实体还没建完（status=building），或它是 M5-4
		// 时期建的老实体（那时不落几何）。两种都必须让用户重新生成，
		// 而不是回一个"出口检查通过"——没几何根本无从检查。
		return nil, ErrNotFound
	}
	return &row, nil
}

// TraverseCenterlines 取若干导线的中线折线（世界坐标）。
func (r *Repo) TraverseCenterlines(ctx context.Context, mineID int64, ids []int64) ([][][3]float64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	const q = `SELECT COALESCE(ST_AsText(geom), '') AS wkt FROM sur_traverse
		WHERE mine_id = ? AND id = ANY(?::bigint[]) AND deleted_at IS NULL`
	var rows []struct {
		WKT string `gorm:"column:wkt"`
	}
	if err := r.db.WithContext(ctx).Raw(q, mineID, int64ArrayLiteral(ids)).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([][][3]float64, 0, len(rows))
	for _, row := range rows {
		pts, err := geom.ParseLineStringZWKT(row.WKT)
		if err != nil || len(pts) < 2 {
			continue
		}
		out = append(out, pts)
	}
	return out, nil
}

// NeighborRef 邻域里找到的相邻对象（用于"真出口"的依据）。
type NeighborRef struct {
	Kind string // section / shaft / tunnel
	Ref  string
}

// FindNeighbor 在给定点周围找相邻巷道断面或井筒。
//
// excludeTraverseIDs 必须包含**本实体自己**那些导线：它们的首尾断面正好落在
// 出口环心上，距离 0。不排除的话每一个出口都会"找到邻居"，于是全部判成真出口，
// 假出口一个都报不出来——而假出口恰恰是 BR-31 存在的全部理由。
//
// 为什么用 CG_3DDistance 而不是 ST_3DDWithin：
//
//	巷道断面是**竖直平面上的多边形**（沿巷道走向切一刀），它在 XY 平面上
//	投影退化成一条线段。PostGIS 核心里那些 3D 距离函数建立在 2D 投影 +
//	Z 的比较上，对这种退化输入会给出"到边界"的距离而不是"点在面内=0"。
//	实测：点正好落在断面内部，ST_3DDWithin(geom, p, 0.5) 返回 false，
//	ST_3DDistance 返回 1.2（正好是断面半宽），于是所有真出口都被判成假出口。
//	CG_3DDistance 是 SFCGAL 的真三维实现，同一组输入返回 0。
//
// bbox 预筛放在前面：CG_3DDistance 每次都要构造 SFCGAL 几何，比核心里
// 那些函数慢一个量级，先用 && 把明显不相邻的排除掉。
func (r *Repo) FindNeighbor(
	ctx context.Context, mineID int64, pointWKT string, radius float64, excludeTraverseIDs []int64,
) (*NeighborRef, error) {
	const q = `SELECT 'section' AS kind, section_no AS ref
		FROM sur_tunnel_section
		WHERE mine_id = ? AND deleted_at IS NULL
		  AND (traverse_id IS NULL OR NOT (traverse_id = ANY(?::bigint[])))
		  AND geom && ST_Expand(ST_Force2D(ST_GeomFromText(?, 0)), ?)
		  AND CG_3DDistance(geom, ST_GeomFromText(?, 0)) <= ?
		LIMIT 1`
	var out struct {
		Kind string `gorm:"column:kind"`
		Ref  string `gorm:"column:ref"`
	}
	if err := r.db.WithContext(ctx).Raw(q, mineID,
		int64ArrayLiteral(excludeTraverseIDs), pointWKT, radius, pointWKT, radius).Scan(&out).Error; err != nil {
		return nil, err
	}
	if out.Ref != "" {
		return &NeighborRef{Kind: out.Kind, Ref: out.Ref}, nil
	}

	// 井筒：sur_tunnel 目前没有写入路径（见 solid_service.go 文件头），
	// 但 DDL 允许它存在，将来补上巷道表后这条查询就自动生效。
	const q2 = `SELECT 'shaft' AS kind, tunnel_no AS ref
		FROM sur_tunnel
		WHERE mine_id = ? AND deleted_at IS NULL AND tunnel_type = 'shaft'
		  AND centerline && ST_Expand(ST_Force2D(ST_GeomFromText(?, 0)), ?)
		  AND CG_3DDistance(centerline, ST_GeomFromText(?, 0)) <= ?
		LIMIT 1`
	var shaft struct {
		Kind string `gorm:"column:kind"`
		Ref  string `gorm:"column:ref"`
	}
	if err := r.db.WithContext(ctx).Raw(q2, mineID, pointWKT, radius, pointWKT, radius).Scan(&shaft).Error; err != nil {
		return nil, err
	}
	if shaft.Ref != "" {
		return &NeighborRef{Kind: shaft.Kind, Ref: shaft.Ref}, nil
	}
	return nil, nil
}

// ListExitChecks 实体下的出口清单。
func (r *Repo) ListExitChecks(ctx context.Context, mineID, solidID int64) ([]ExitCheckRow, error) {
	const q = `SELECT id, seq,
		COALESCE(ST_AsText(exit_point), '') AS exit_point_wkt,
		is_false_exit, control_object_id, status, note, confirmed_by,
		to_char(confirmed_at, 'YYYY-MM-DD"T"HH24:MI:SSOF') AS confirmed_at,
		(check_meta->>'distance')::float8 AS distance,
		(check_meta->>'angleDeg')::float8 AS angle_deg,
		(check_meta->>'edgeCount')::int AS edge_count,
		(check_meta->>'offset')::float8 AS offset_m,
		check_meta->>'neighborRef' AS neighbor_ref
		FROM sur_exit_check
		WHERE mine_id = ? AND solid_id = ?
		ORDER BY seq ASC`
	var rows []ExitCheckRow
	if err := r.db.WithContext(ctx).Raw(q, mineID, solidID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []ExitCheckRow{}
	}
	return rows, nil
}

// ReplaceExitChecks 用新的检查结果替换实体的出口清单，并把旧行里"位置对得上"
// 的确认状态继承过来。
//
// 为什么不能简单地"全删再插"：API-144 的语义是"确认假出口并**重建实体**"，
// 重建后会立刻重跑一次检查。如果这次重跑把刚写的 confirmed 抹掉，用户点了
// 确认、实体也重建了，回头一看出口又变回待确认——而闸门要求全部确认，
// 于是他永远走不到计量那一步。
//
// 匹配用 0.1 m 的位置容差：几何重建后环心会有毫米级位移，但不会跳位置。
func (r *Repo) ReplaceExitChecks(
	ctx context.Context, tx *gorm.DB, mineID, solidID int64, rows []ExitCheckRow,
) error {
	c := r.conn(tx).WithContext(ctx)
	old, err := r.ListExitChecks(ctx, mineID, solidID)
	if err != nil {
		return err
	}
	if err := c.Exec(`DELETE FROM sur_exit_check WHERE mine_id = ? AND solid_id = ?`,
		mineID, solidID).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}

	for i := range rows {
		row := &rows[i]
		if row.Status == "" {
			row.Status = "pending"
		}
		// 继承：位置最近的旧行（0.1 m 内），且旧行已有明确处置。
		for _, o := range old {
			if o.Status == "pending" {
				continue
			}
			if !samePointWithin(o.ExitPointWKT, row.ExitPointWKT, 0.1) {
				continue
			}
			row.Status = o.Status
			row.Note = o.Note
			row.ControlObjectID = o.ControlObjectID
			row.ConfirmedBy = o.ConfirmedBy
			row.ConfirmedAt = o.ConfirmedAt
			break
		}
		const ins = `INSERT INTO sur_exit_check
			(mine_id, solid_id, seq, exit_point, is_false_exit, control_object_id,
			 status, note, confirmed_by, confirmed_at, check_meta)
			VALUES (?, ?, ?, ST_GeomFromText(?, 0), ?, ?, ?, ?, ?, ?::timestamptz, ?::jsonb)`
		if err := c.Exec(ins, mineID, solidID, row.Seq, row.ExitPointWKT,
			row.IsFalseExit, row.ControlObjectID, row.Status, row.Note,
			row.ConfirmedBy, row.ConfirmedAt, exitMetaJSON(row)).Error; err != nil {
			return err
		}
	}
	return nil
}

// ConfirmExit 处置一条出口（confirmed / rejected）。
func (r *Repo) ConfirmExit(
	ctx context.Context, tx *gorm.DB, mineID, solidID int64,
	seq int, status string, controlObjectID *int64, note *string, userID int64,
) error {
	const q = `UPDATE sur_exit_check SET
		status = ?, control_object_id = ?, note = ?, confirmed_by = ?, confirmed_at = now()
		WHERE mine_id = ? AND solid_id = ? AND seq = ?`
	res := r.conn(tx).WithContext(ctx).Exec(q, status, controlObjectID, note, userID,
		mineID, solidID, seq)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// ExitGate 返回实体的出口闸门状态：是否放行 + 阻挡原因。
//
// 判据（ALG-23 步骤 8）：存在任一 pending，或 is_false_exit 且 status≠confirmed
// → 禁止进入计量。真出口的 pending 也算——清单要人过目，这是设计原意。
// ExitGate 闸门判据：无 pending，且没有还没处置的假出口。
//
// false_n 只数 status='pending' 的假出口，**不数 rejected**：驳回的语义是
// "检出是误判，这里本来就通"，它已经是处置完毕的状态。写成
// `status <> 'confirmed'` 会把驳回也算成阻塞，于是"驳回"成了死路——用户要么
// 去画一条明知不该画的假控制线来绕过，要么永远进不了计量。确认（画了线）与
// 驳回（填了理由）都算处置完毕，两者都放行。
func (r *Repo) ExitGate(ctx context.Context, tx *gorm.DB, mineID, solidID int64) (bool, int, int, error) {
	const q = `SELECT
		count(*) FILTER (WHERE status = 'pending') AS pending_n,
		count(*) FILTER (WHERE is_false_exit AND status = 'pending') AS false_n,
		count(*) AS total
		FROM sur_exit_check WHERE mine_id = ? AND solid_id = ?`
	var out struct {
		Pending int `gorm:"column:pending_n"`
		FalseN  int `gorm:"column:false_n"`
		Total   int `gorm:"column:total"`
	}
	if err := r.conn(tx).WithContext(ctx).Raw(q, mineID, solidID).Scan(&out).Error; err != nil {
		return false, 0, 0, err
	}
	return out.Pending == 0 && out.FalseN == 0 && out.Total > 0, out.Pending, out.FalseN, nil
}

// SetExitCheckPassed 写 sur_solid.exit_check_passed。
func (r *Repo) SetExitCheckPassed(
	ctx context.Context, tx *gorm.DB, mineID, solidID int64, passed bool,
) error {
	return r.conn(tx).WithContext(ctx).Exec(
		`UPDATE sur_solid SET exit_check_passed = ?, updated_at = now(), version = version + 1
		 WHERE mine_id = ? AND id = ? AND deleted_at IS NULL`,
		passed, mineID, solidID).Error
}

// SurveyThresholds 从 sys_setting 读出口判定的三个阈值，缺省回落设计默认值。
//
// 取值顺序：矿山级（mine_id = 当前矿山）优先，其次全局（mine_id IS NULL），
// 最后代码默认。ALG-23 C2 要求"不硬编码"——现场 2 m 小断面和 6 m 大断面
// 用同一个 0.5 m 邻域，小断面会判出一堆假出口，大断面则漏判。
type SurveyThresholds struct {
	Exit       geom.ExitThresholds
	Neighbor   float64 // 邻域搜索半径（m）
	OverlapMin float64 // 交叠体积阈值（m³）
}

// DefaultSurveyThresholds 设计文档给的默认值。
func DefaultSurveyThresholds() SurveyThresholds {
	return SurveyThresholds{
		Exit:       geom.DefaultExitThresholds(),
		Neighbor:   0.5,
		OverlapMin: 0.001,
	}
}

// LoadThresholds 读阈值设置。
func (r *Repo) LoadThresholds(ctx context.Context, mineID int64) (SurveyThresholds, error) {
	out := DefaultSurveyThresholds()
	const q = `SELECT key, (value #>> '{}') AS v FROM sys_setting
		WHERE key IN ('survey.exitCenterTol','survey.exitNormalAngleTol',
		              'survey.exitNeighborRadius','survey.overlapMinVolume')
		  AND (mine_id = ? OR mine_id IS NULL)
		ORDER BY mine_id NULLS LAST`
	var rows []struct {
		Key string `gorm:"column:key"`
		V   string `gorm:"column:v"`
	}
	if err := r.db.WithContext(ctx).Raw(q, mineID).Scan(&rows).Error; err != nil {
		return out, err
	}
	seen := map[string]bool{}
	for _, row := range rows {
		// ORDER BY mine_id NULLS LAST 让矿山级排在前面，第一次见到的就是
		// 该 key 最具体的取值；后面的全局默认值直接跳过。
		if seen[row.Key] {
			continue
		}
		seen[row.Key] = true
		var f float64
		if _, err := fmt.Sscanf(strings.TrimSpace(row.V), "%g", &f); err != nil {
			continue
		}
		switch row.Key {
		case "survey.exitCenterTol":
			out.Exit.CenterTol = f
		case "survey.exitNormalAngleTol":
			out.Exit.NormalAngleTol = f
		case "survey.exitNeighborRadius":
			out.Neighbor = f
		case "survey.overlapMinVolume":
			out.OverlapMin = f
		}
	}
	return out, nil
}

// ControlLineExists 校验控制线对象存在、属于该矿山、且确实是线要素。
//
// 必须校验 obj_type：gfx_object 里什么都能存，用户从对象树里挑到一个"文字"
// 或"面"也能选中。存进去之后 sur_exit_check 的外键是通的、页面也显示"已确认"，
// 但那条控制线连不出任何拓扑关系——等到几个月后有人问"这条巷道的控制线在哪"，
// 才会发现挂的是一行标注文字。
func (r *Repo) ControlLineExists(ctx context.Context, mineID, objectID int64) (bool, error) {
	const q = `SELECT count(*) FROM gfx_object
		WHERE id = ? AND mine_id = ? AND deleted_at IS NULL
		  AND obj_type IN ('line','polyline')`
	var n int
	if err := r.db.WithContext(ctx).Raw(q, objectID, mineID).Scan(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

// samePointWithin 两个 POINT Z 的 WKT 距离是否在 tol 以内。
// 解析失败一律当"不同点"：宁可让用户重确认一次，也不要暗中继承一个错的确认。
func samePointWithin(a, b string, tol float64) bool {
	pa, err := geom.ParsePointZWKT(a)
	if err != nil {
		return false
	}
	pb, err := geom.ParsePointZWKT(b)
	if err != nil {
		return false
	}
	d := math.Sqrt((pa[0]-pb[0])*(pa[0]-pb[0]) + (pa[1]-pb[1])*(pa[1]-pb[1]) + (pa[2]-pb[2])*(pa[2]-pb[2]))
	return d <= tol
}

// exitMetaJSON 把判定依据一并存进 check_meta，事后能回答"当时凭什么这么判"。
func exitMetaJSON(row *ExitCheckRow) string {
	d, a, e := 0.0, 0.0, 0
	if row.Distance != nil {
		d = *row.Distance
	}
	if row.AngleDeg != nil {
		a = *row.AngleDeg
	}
	if row.EdgeCount != nil {
		e = *row.EdgeCount
	}
	ref := ""
	if row.NeighborRef != nil {
		ref = *row.NeighborRef
	}
	// offset 与 distance 分开存：distance 是判据（沿走向偏离），
	// offset 是断面固有偏心。两者混成一个数就会重演"拱巷端头全判假出口"。
	off := 0.0
	if row.Offset != nil {
		off = *row.Offset
	}
	return toJSONString(map[string]any{
		"distance": d, "angleDeg": a, "edgeCount": e, "offset": off, "neighborRef": ref,
	})
}
