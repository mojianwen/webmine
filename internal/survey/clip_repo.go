// clip_repo.go 岔口裁剪与验收量的持久化（sur_junction_clip / sur_quantity）。
//
// 差集为什么在 SQL 里做：CG_3DDifference 是 CGAL 的实现，输出的是重新三角化
// 过的 PolyhedralSurface。自己写一个能处理退化输入的三维差集是几万行的库，
// 而且"我写的和你库里的不一样"这件事在体积上会直接体现成对不上的三列。
package survey

import (
	"context"
	"fmt"

	"gorm.io/gorm"
)

// ClipRow sur_junction_clip 的一行。
//
// 显式写 json 标签：不写的话序列化出来是 VolumeBefore / OverlapCode 这种 Go
// 字段名，前端要么照着 Go 命名写 TS 类型（改字段名就静默失效），要么到处
// 做大小写映射。三列表格是这一页的核心，字段名对不上会表现成"表格全空"。
type ClipRow struct {
	ID             int64    `gorm:"column:id" json:"id"`
	TargetSolidID  int64    `gorm:"column:target_solid_id" json:"targetSolidId"`
	OverlapSolidID *int64   `gorm:"column:overlap_solid_id" json:"overlapSolidId"`
	OverlapCode    string   `gorm:"column:overlap_code" json:"overlapCode"`
	Seq            int      `gorm:"column:seq" json:"seq"`
	VolumeBefore   *float64 `gorm:"column:volume_before" json:"volumeBefore"`
	ClipVolume     *float64 `gorm:"column:clip_volume" json:"clipVolume"`
	VolumeAfter    *float64 `gorm:"column:volume_after" json:"volumeAfter"`
	ResultFileID   *int64   `gorm:"column:result_file_id" json:"resultFileId,omitempty"`
	CreatedAt      string   `gorm:"column:created_at" json:"createdAt,omitempty"`
}

// ClippableSolid 裁剪所需的实体信息。
type ClippableSolid struct {
	ID              int64    `gorm:"column:id"`
	Code            string   `gorm:"column:code"`
	Status          string   `gorm:"column:status"`
	GeomWKT         string   `gorm:"column:geom_wkt"`
	Volume          *float64 `gorm:"column:volume"`
	ExitCheckPassed bool     `gorm:"column:exit_check_passed"`
	MergedTunnelIDs string   `gorm:"column:merged_tunnel_ids"`
	// ShellCount 几何的连通壳数。被贯穿裁过的实体会变成多壳，而 SFCGAL 的
	// 任何布尔运算都要求单壳——不先挡住，用户会在下一次裁剪时收到一句
	// "Solid is invalid: not connected"，看不出是自己上一步造成了这个局面。
	ShellCount int `gorm:"column:shell_count"`
}

// GetClippableSolid 取一条可裁剪实体的几何与闸门状态。
func (r *Repo) GetClippableSolid(ctx context.Context, mineID, solidID int64) (*ClippableSolid, error) {
	const q = `SELECT id, code, status, COALESCE(ST_AsText(geom), '') AS geom_wkt,
		volume, exit_check_passed, merged_tunnel_ids::text AS merged_tunnel_ids,
		COALESCE(shell_count, 1) AS shell_count
		FROM sur_solid WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`
	var row ClippableSolid
	if err := r.db.WithContext(ctx).Raw(q, solidID, mineID).Scan(&row).Error; err != nil {
		return nil, err
	}
	if row.ID == 0 {
		return nil, ErrNotFound
	}
	return &row, nil
}

// OverlapHit 与目标实体相交的另一条实体。
type OverlapHit struct {
	ID     int64   `gorm:"column:id"`
	Code   string  `gorm:"column:code"`
	Volume float64 `gorm:"column:overlap_volume"`
}

// FindOverlaps 找出与目标实体真实相交（交叠体积 ≥ 阈值）的其他实体。
//
// 为什么先比 bbox：ST_3DIntersects 对万面级实体是几十毫秒一次，而库里可能
// 有上千条实体。bbox 是二维索引能直接筛的，先筛掉 99% 再算精确相交，
// 否则"提交裁剪"这个动作在数据量上来以后会慢到没法用。
//
// shell_count = 1 这个条件不是优化而是护栏：多壳实体（被贯穿裁过的）喂给
// CG_MakeSolid 会抛 "not connected"，整条 SQL 报错，用户看到的是 500 加一句
// CGAL 的英文——而真实原因是他上一步把这条巷道裁断了。
func (r *Repo) FindOverlaps(
	ctx context.Context, mineID, targetID int64, minVolume float64,
) ([]OverlapHit, error) {
	const q = `WITH t AS (
			SELECT geom, bbox, COALESCE(ST_AsText(geom), '') AS wkt
			FROM sur_solid WHERE id = ? AND mine_id = ? AND deleted_at IS NULL
		)
		SELECT s.id, s.code,
		       CG_Volume(CG_3DIntersection(CG_MakeSolid(s.geom), CG_MakeSolid(t.geom))) AS overlap_volume
		FROM sur_solid s, t
		WHERE s.mine_id = ? AND s.id <> ? AND s.deleted_at IS NULL
		  AND s.status = 'ready' AND s.geom IS NOT NULL AND s.bbox IS NOT NULL
		  AND COALESCE(s.shell_count, 1) = 1
		  AND t.bbox IS NOT NULL AND s.bbox && t.bbox
		  AND ST_3DIntersects(CG_MakeSolid(s.geom), CG_MakeSolid(t.geom))
		ORDER BY s.id`
	var rows []OverlapHit
	if err := r.db.WithContext(ctx).Raw(q, targetID, mineID, mineID, targetID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]OverlapHit, 0, len(rows))
	for _, row := range rows {
		if row.Volume >= minVolume {
			out = append(out, row)
		}
	}
	return out, nil
}

// ClipGeometry 目标实体减去一个重叠实体，返回差集的 WKT。
//
// **两个输入都必须 CG_MakeSolid**，这条是实测出来的，不写下来一定会被改回去：
//
//	target 原样（PolyhedralSurface）→ GEOMETRYCOLLECTION，24 条开口边，体积 206.32
//	target 也 MakeSolid            → POLYHEDRALSURFACE，闭合流形，体积 216.58
//
// 两种输入 SFCGAL 都**不报错**。真实算例里主干 230.4、交叠 13.824，正确答案是
// 216.576，而裸 target 给出 206.32——少的那 10.26 m³ 没有任何提示，只会在三列
// 校验里表现成"差集实测 206.32 与 230.4−13.824 对不上"。第一次遇到时很容易
// 往"巷道底板与支巷底板共面导致退化"上归因（它们确实共面），实际是没声明 solid。
//
// 只回几何、不回体积：体积由调用方用 geom.MeasureSurface 从这张曲面量出来。
// 因为差集在"支巷完全贯穿主干"时是**两壳**（主干被切两段），而 CG_Volume 与
// ST_Volume 内部都会先 CG_MakeSolid，一个 SOLID 必须是单壳，于是双双报
// "Solid is invalid: shell 0 is invalid: not connected"；CG_3DUnion 死在同一处。
// 但结果是闭合流形，散度定理可以直接算且对多壳可加。
func (r *Repo) ClipGeometry(ctx context.Context, wktTarget, wktOverlap string) (string, error) {
	const q = `SELECT ST_AsText(CG_3DDifference(
		CG_MakeSolid(ST_GeomFromText(?, 0)),
		CG_MakeSolid(ST_GeomFromText(?, 0)))) AS wkt`
	var wkt string
	if err := r.db.WithContext(ctx).Raw(q, wktTarget, wktOverlap).Scan(&wkt).Error; err != nil {
		return "", err
	}
	return wkt, nil
}

// UpdateSolidAfterClip 把裁剪后的几何与体积写回目标实体。
//
// 原地更新而不是新建一条"裁剪后实体"：sur_quantity.solid_id 必须指向裁剪后
// 实体（ALG-24 C2），而"当前实体"按巷道只应有一份。新建一份就要处理两份
// 当前实体的取舍，还会让 SupersedeByTraverse 把原实体当旧结果软删——
// 而它正是裁剪前体积的唯一凭据，删了就没法复核。
//
// shell_count 一起写：被贯穿裁过的实体会变成多壳，这是"以后不能再参与布尔
// 运算"的客观事实，落在库上比每次靠 SFCGAL 抛异常去发现要可靠。
func (r *Repo) UpdateSolidAfterClip(
	ctx context.Context, tx *gorm.DB, mineID, solidID int64,
	wkt string, volume float64, shellCount int,
) error {
	const q = `UPDATE sur_solid SET
		geom = ST_GeomFromText(?, 0),
		bbox = ST_Envelope(ST_Force2D(ST_GeomFromText(?, 0))),
		volume = ?, shell_count = ?,
		validated_at = now(), updated_at = now(), version = version + 1
		WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`
	return r.conn(tx).WithContext(ctx).Exec(q, wkt, wkt, volume, shellCount, solidID, mineID).Error
}

// InsertClipRow 写一行裁剪留痕。
//
// volume_after 不在 INSERT 列表里：它是 GENERATED ALWAYS AS (volume_before -
// clip_volume) STORED。显式写它会报 428C9（cannot insert into generated column），
// 而在开发期这个错会被当成"字段拼错了"，改半天。
func (r *Repo) InsertClipRow(ctx context.Context, tx *gorm.DB, c *ClipRow, mineID, userID int64) (int64, error) {
	const q = `INSERT INTO sur_junction_clip
		(mine_id, target_solid_id, overlap_solid_id, seq, volume_before, clip_volume, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`
	var id int64
	err := r.conn(tx).WithContext(ctx).Raw(q, mineID, c.TargetSolidID, c.OverlapSolidID,
		c.Seq, c.VolumeBefore, c.ClipVolume, userID).Scan(&id).Error
	return id, err
}

// ListClips 目标实体的裁剪明细（按 seq）。
func (r *Repo) ListClips(ctx context.Context, mineID, targetID int64) ([]ClipRow, error) {
	const q = `SELECT c.id, c.target_solid_id, c.overlap_solid_id,
		COALESCE(s.code, '') AS overlap_code,
		c.seq, c.volume_before, c.clip_volume, c.volume_after, c.result_file_id,
		to_char(c.created_at, 'YYYY-MM-DD"T"HH24:MI:SSOF') AS created_at
		FROM sur_junction_clip c
		LEFT JOIN sur_solid s ON s.id = c.overlap_solid_id
		WHERE c.mine_id = ? AND c.target_solid_id = ?
		ORDER BY c.seq ASC, c.id ASC`
	var rows []ClipRow
	if err := r.db.WithContext(ctx).Raw(q, mineID, targetID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []ClipRow{}
	}
	return rows, nil
}

// UpsertQuantity 写/更新验收工程量。
//
// 唯一索引是 (mine_id, tunnel_id, period, support_type)，而 tunnel_id 在 M5
// 里恒为 NULL——PostgreSQL 的唯一索引不约束 NULL，所以同一实体同一期次可以
// 插出无数行，报表出来体积翻好几倍。这里按 (mine_id, solid_id, period,
// support_type) 手工 upsert 兜住。
func (r *Repo) UpsertQuantity(
	ctx context.Context, tx *gorm.DB, mineID, userID int64, q QuantityWrite,
) (int64, error) {
	c := r.conn(tx).WithContext(ctx)
	const find = `SELECT id FROM sur_quantity
		WHERE mine_id = ? AND solid_id = ? AND period = ?
		  AND COALESCE(support_type, '') = COALESCE(?, '')`
	var id int64
	if err := c.Raw(find, mineID, q.SolidID, q.Period, q.SupportType).Scan(&id).Error; err != nil {
		return 0, err
	}
	if id > 0 {
		const upd = `UPDATE sur_quantity SET volume = ?, is_clipped = ?, method = 'solid_volume',
			support_qty = ?::jsonb, project_id = ?, tunnel_id = ? WHERE id = ?`
		if err := c.Exec(upd, q.Volume, q.IsClipped, q.SupportQtyJSON,
			q.ProjectID, q.TunnelID, id).Error; err != nil {
			return 0, err
		}
		return id, nil
	}
	const ins = `INSERT INTO sur_quantity
		(mine_id, project_id, tunnel_id, period, volume, solid_id, is_clipped,
		 support_type, support_qty, method, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?::jsonb, 'solid_volume', ?) RETURNING id`
	err := c.Raw(ins, mineID, q.ProjectID, q.TunnelID, q.Period, q.Volume,
		q.SolidID, q.IsClipped, q.SupportType, q.SupportQtyJSON, userID).Scan(&id).Error
	return id, err
}

// QuantityWrite 一次计量写入的参数。
type QuantityWrite struct {
	SolidID        int64
	ProjectID      *int64
	TunnelID       *int64
	Period         string
	Volume         float64
	IsClipped      bool
	SupportType    *string
	SupportQtyJSON *string
}

// QuantityRow 验收工程量列表的一行。
type QuantityRow struct {
	ID           int64    `gorm:"column:id"`
	Period       string   `gorm:"column:period"`
	Volume       *float64 `gorm:"column:volume"`
	IsClipped    bool     `gorm:"column:is_clipped"`
	SolidID      *int64   `gorm:"column:solid_id"`
	SolidCode    string   `gorm:"column:solid_code"`
	TunnelID     *int64   `gorm:"column:tunnel_id"`
	TunnelName   string   `gorm:"column:tunnel_name"`
	SupportType  *string  `gorm:"column:support_type"`
	Method       string   `gorm:"column:method"`
	ClipVolume   *float64 `gorm:"column:clip_volume"`
	VolumeBefore *float64 `gorm:"column:volume_before"`
	CreatedAt    string   `gorm:"column:created_at"`
}

// ListQuantities 验收工程量列表。
//
// clip_volume / volume_before 用子查询带出来：界面要求三列同屏（UI-70），
// 而三列分别在 sur_quantity 与 sur_junction_clip 两张表。让前端为每行再发
// 一次请求既慢又会出现"列表里有、明细还空着"的状态。
func (r *Repo) ListQuantities(
	ctx context.Context, mineID int64, period string, limit, offset int,
) ([]QuantityRow, int, error) {
	// 指向已软删实体的行不出现（2026-12-05）：实体重建后旧台账行若还在，
	// 报表会把同一段巷道按"旧实体 + 新实体"算两遍。写入侧已经在
	// SupersedeByTraverse 里一并清理，这里再兜一层——别的路径（手工 SQL、
	// 旧版本遗留数据）留下的孤儿行同样不该进报表。solid_id 为 NULL 的行
	// （断面面积法）照常保留。
	where := ` WHERE q.mine_id = ? AND NOT EXISTS (
		SELECT 1 FROM sur_solid sx WHERE sx.id = q.solid_id AND sx.deleted_at IS NOT NULL)`
	args := []any{mineID}
	if period != "" {
		where += ` AND q.period = ?`
		args = append(args, period)
	}
	var total int
	if err := r.db.WithContext(ctx).Raw(
		`SELECT count(*) FROM sur_quantity q`+where, args...).Scan(&total).Error; err != nil {
		return nil, 0, err
	}
	q := `SELECT q.id, q.period, q.volume, q.is_clipped, q.solid_id,
		COALESCE(s.code, '') AS solid_code,
		q.tunnel_id, COALESCE(t.name, '') AS tunnel_name,
		q.support_type, q.method,
		(SELECT sum(c.clip_volume) FROM sur_junction_clip c
		  WHERE c.mine_id = q.mine_id AND c.target_solid_id = q.solid_id) AS clip_volume,
		(SELECT max(c.volume_before) FROM sur_junction_clip c
		  WHERE c.mine_id = q.mine_id AND c.target_solid_id = q.solid_id) AS volume_before,
		to_char(q.created_at, 'YYYY-MM-DD"T"HH24:MI:SSOF') AS created_at
		FROM sur_quantity q
		LEFT JOIN sur_solid s ON s.id = q.solid_id
		LEFT JOIN sur_tunnel t ON t.id = q.tunnel_id` + where +
		` ORDER BY q.period DESC, q.id DESC LIMIT ? OFFSET ?`
	var rows []QuantityRow
	if err := r.db.WithContext(ctx).Raw(q, append(args, limit, offset)...).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	if rows == nil {
		rows = []QuantityRow{}
	}
	return rows, total, nil
}

// periodPattern 校验 period 的格式（sur_quantity 有 CHECK 约束，提前判能给出
// 比 23514 更好的提示）。
func periodPattern(p string) error {
	if len(p) != 7 || p[4] != '-' {
		return fmt.Errorf("期次格式应为 YYYY-MM（当前 %q）", p)
	}
	return nil
}
