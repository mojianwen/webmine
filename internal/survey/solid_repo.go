// solid_repo.go 巷道实体的持久化与 SFCGAL 几何运算。
//
// 为什么几何运算不写在 Go 里：
//
//	CG_Volume / CG_3DUnion / CG_3DDifference 是 CGAL 的实现，自己写一个能处理
//	退化输入的三维布尔，是几万行的专业库。设计文档也明确"纯 SQL（SFCGAL），
//	Go 只做编排与留痕"。
//
// 为什么整表不映射成 GORM struct：
//
//	sur_solid 有 bigint[]（merged_tunnel_ids）与 jsonb（merge_record），
//	GORM 对 pg 数组要额外的 Scanner 实现；而这张表的写入路径只有"建→改结果"
//	两条，直接写 SQL 比引一个数组类型依赖干净。
package survey

import (
	"context"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// SectionRingRow 蒙皮输入：一个断面的三维环与桩号。
type SectionRingRow struct {
	ID        int64    `gorm:"column:id"`
	SectionNo string   `gorm:"column:section_no"`
	Station   *float64 `gorm:"column:station"`
	GeomWKT   string   `gorm:"column:geom_wkt"`
	Area      *float64 `gorm:"column:area"`
	IsClosed  bool     `gorm:"column:is_closed"`
}

// SectionRings 取一条导线下的全部断面（按桩号升序）。
//
// 排序放在 SQL 里而不是 Go 里：ALG-21 的桩号单调检查（70002）就是按这个顺序做的，
// 如果在 Go 里重排，"库里存的顺序"和"实际用的顺序"就有了两次机会不一致。
func (r *Repo) SectionRings(ctx context.Context, mineID, traverseID int64) ([]SectionRingRow, error) {
	const q = `SELECT id, section_no, station, ST_AsText(geom) AS geom_wkt, area, is_closed
		FROM sur_tunnel_section
		WHERE mine_id = ? AND traverse_id = ? AND deleted_at IS NULL
		ORDER BY station ASC NULLS LAST, id ASC`
	var rows []SectionRingRow
	if err := r.db.WithContext(ctx).Raw(q, mineID, traverseID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []SectionRingRow{}
	}
	return rows, nil
}

// TunnelSolid sur_solid 的一行（只映射本模块用到的列）。
type TunnelSolid struct {
	ID                int64
	MineID            int64
	TunnelID          *int64
	Code              string
	FaceCount         int64
	VertexCount       int64
	Volume            *float64
	VolumeBeforeMerge *float64
	BBoxWKT           string
	// GeomWKT 实体几何（PolyhedralSurfaceZ 的 WKT）。空串表示"本次不更新"，
	// 由 UpdateSolidResult 写成 NULL——不保留旧值，因为几何和体积必须是同一份，
	// 留旧几何配新体积会让下一次出口检查算出对不上的开口环。
	GeomWKT         string
	IsClosed        bool
	IsSelfIntersect bool
	ExitCheckPassed bool
	Status          string // building / ready / invalid
	MergedTunnelIDs []int64
	MergeRecordJSON []byte
	CreatedBy       int64
	Version         int
}

// PrepareSolid 为一条巷道预建实体行（status='building'），返回实体 id。
//
// 为什么先建行再跑任务：API-142 是 202，响应里要给出 solidIds 让前端能立刻
// 挂上进度与占位；等任务跑完再建行的话，前端在"提交成功但还没跑完"这段时间里
// 没有任何可指向的对象。
//
// 这里**按 code 去重**，只管"同一个 code 重复提交"这一种情形（比如同一批重试）。
// 按导线去重必须走 SupersedeByTraverse：code 里带批次与条数信息
// （单条 S-<trav>、多条 B<mine>-<trav>、合并 S-a+b），同一条导线先后以单条、
// 多条、合并三种方式生成会得到三个不同的 code，靠 code 一个都清不掉——
// 结果就是同一条巷道挂着好几份"当前实体"，算量时重复计量而账面完全正常。
func (r *Repo) PrepareSolid(ctx context.Context, tx *gorm.DB, s *TunnelSolid) (int64, error) {
	c := r.conn(tx).WithContext(ctx)
	if err := c.Exec(`UPDATE sur_solid SET deleted_at = now(), updated_at = now()
		WHERE mine_id = ? AND code = ? AND deleted_at IS NULL`, s.MineID, s.Code).Error; err != nil {
		return 0, err
	}
	var id int64
	// merged_tunnel_ids 在建行时就写进去，不留到 UpdateSolidResult：
	// 后面按导线去重全靠这一列，等到回填阶段才写，任务失败或进程被回收时
	// 这一行就成了"谁也不知道它属于哪条巷道"的孤儿。
	err := c.Raw(`INSERT INTO sur_solid
		(mine_id, tunnel_id, code, status, created_by, merged_tunnel_ids)
		VALUES (?, ?, ?, 'building', ?, ?::bigint[]) RETURNING id`,
		s.MineID, s.TunnelID, s.Code, s.CreatedBy,
		int64ArrayLiteral(s.MergedTunnelIDs)).Scan(&id).Error
	return id, err
}

// SupersedeByTraverse 把"当前实体"里涉及这些导线的一律软删。
//
// 判据是 merged_tunnel_ids 与入参有交集（&&）：一条导线可能以单条实体存在，
// 也可能是某次两两合并里的一半，两种都必须让位给新结果，否则同一条巷道会
// 同时挂着"独立实体"和"合并实体"，算量把它们加起来就是重复计量（BR-30 存在的
// 全部意义）。必须在同一个事务里先软删再插新行，否则中途失败会留下两份。
//
// **台账要在同一句里一并作废**（2026-12-05）。实体让位只解决了"当前实体"重复，
// 没有解决"验收量"重复：sur_quantity 的唯一索引是
// (mine_id, tunnel_id, period, support_type)，而 tunnel_id 在 M5 恒为 NULL
// （sur_tunnel 表还不存在）——PG 的唯一索引不约束 NULL，同一巷道同一期次
// 能插出无数行。旧行指向已软删的实体，任何 sum(volume) 的地方都会把同一段
// 巷道算两遍（实测虚增 499.452 m³），而每一行的字段都合法、账面看不出异常。
//
// 这里是**物理删除**而不是软删：sur_quantity 没有 deleted_at 列，而且这一行的
// 语义已经被新实体的行完全取代，留着只会在报表里重新冒出来。删除范围严格
// 限定在“刚刚被我们软删的那些实体”上，不动其它期次、其它实体的行。
func (r *Repo) SupersedeByTraverse(ctx context.Context, tx *gorm.DB, mineID int64, traverseIDs []int64) error {
	if len(traverseIDs) == 0 {
		return nil
	}
	// 数据修改型 CTE 在 PG 里保证各执行一次，与主查询是否引用无关；
	// 但仍然把两边都 count 出来，读的人不用去记这条冷知识，也能顺手拿到规模。
	const q = `WITH gone AS (
		UPDATE sur_solid SET deleted_at = now(), updated_at = now()
		 WHERE mine_id = ? AND deleted_at IS NULL
		   AND merged_tunnel_ids && ?::bigint[]
		 RETURNING id
	), purged AS (
		DELETE FROM sur_quantity q USING gone g WHERE q.solid_id = g.id
		 RETURNING q.id
	)
	SELECT (SELECT count(*) FROM gone) AS solids, (SELECT count(*) FROM purged) AS quantities`
	var n struct {
		Solids     int64 `gorm:"column:solids"`
		Quantities int64 `gorm:"column:quantities"`
	}
	return r.conn(tx).WithContext(ctx).Raw(q, mineID, int64ArrayLiteral(traverseIDs)).Scan(&n).Error
}

// UpdateSolidResult 回填实体结果（体积、面数、几何、校验状态）。
func (r *Repo) UpdateSolidResult(ctx context.Context, tx *gorm.DB, s *TunnelSolid) error {
	const q = `UPDATE sur_solid SET
		face_count = ?, vertex_count = ?, volume = ?, volume_before_merge = ?,
		bbox = CASE WHEN ? = '' THEN NULL ELSE ST_GeomFromText(?, 0) END,
		geom = CASE WHEN ? = '' THEN NULL ELSE ST_GeomFromText(?, 0) END,
		is_closed = ?, is_self_intersect = ?, exit_check_passed = ?,
		merged_tunnel_ids = ?, merge_record = ?::jsonb,
		status = ?, validated_at = now(), updated_at = now(), version = version + 1
		WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`
	res := r.conn(tx).WithContext(ctx).Exec(q,
		s.FaceCount, s.VertexCount, s.Volume, s.VolumeBeforeMerge,
		s.BBoxWKT, s.BBoxWKT,
		s.GeomWKT, s.GeomWKT,
		s.IsClosed, s.IsSelfIntersect, s.ExitCheckPassed,
		int64ArrayLiteral(s.MergedTunnelIDs), mergeRecordOrNull(s.MergeRecordJSON),
		s.Status, s.ID, s.MineID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrConflict
	}
	return nil
}

// SolidRow 列表/详情用的读模型。
type SolidRow struct {
	ID                int64    `gorm:"column:id"`
	TunnelID          *int64   `gorm:"column:tunnel_id"`
	TraverseID        *int64   `gorm:"column:traverse_id"`
	Code              string   `gorm:"column:code"`
	TraverseCode      string   `gorm:"column:traverse_code"`
	TunnelName        string   `gorm:"column:tunnel_name"`
	FaceCount         int64    `gorm:"column:face_count"`
	VertexCount       int64    `gorm:"column:vertex_count"`
	Volume            *float64 `gorm:"column:volume"`
	VolumeBeforeMerge *float64 `gorm:"column:volume_before_merge"`
	IsClosed          bool     `gorm:"column:is_closed"`
	IsSelfIntersect   bool     `gorm:"column:is_self_intersect"`
	ExitCheckPassed   bool     `gorm:"column:exit_check_passed"`
	Status            string   `gorm:"column:status"`
	MergedTunnelIDs   string   `gorm:"column:merged_tunnel_ids"` // "{1,2}"
	MergeRecord       *string  `gorm:"column:merge_record"`
	BBoxWKT           string   `gorm:"column:bbox_wkt"`
	ValidatedAt       *string  `gorm:"column:validated_at"`
	Version           int      `gorm:"column:version"`
	CreatedAt         string   `gorm:"column:created_at"`
}

// 实体读取统一走这条 SELECT：tunnel_id 在 M5-4 里一直是 NULL（蒙皮单元是导线），
// 用 merged_tunnel_ids 的首个元素回填 traverse_id，前端才有"这条实体对应哪条巷道"可显示。
const solidSelect = `SELECT s.id, s.tunnel_id,
	s.merged_tunnel_ids[1] AS traverse_id,
	s.code,
	COALESCE(t.code, '') AS traverse_code,
	COALESCE(t.tunnel_name, '') AS tunnel_name,
	s.face_count, s.vertex_count, s.volume, s.volume_before_merge,
	s.is_closed, s.is_self_intersect, s.exit_check_passed, s.status,
	s.merged_tunnel_ids::text AS merged_tunnel_ids,
	s.merge_record::text AS merge_record,
	COALESCE(ST_AsText(s.bbox), '') AS bbox_wkt,
	to_char(s.validated_at, 'YYYY-MM-DD"T"HH24:MI:SSOF') AS validated_at,
	s.version,
	to_char(s.created_at, 'YYYY-MM-DD"T"HH24:MI:SSOF') AS created_at
	FROM sur_solid s
	LEFT JOIN sur_traverse t ON t.id = s.merged_tunnel_ids[1] AND t.deleted_at IS NULL`

// GetSolid 取单条实体。
func (r *Repo) GetSolid(ctx context.Context, mineID, id int64) (*SolidRow, error) {
	q := solidSelect + ` WHERE s.id = ? AND s.mine_id = ? AND s.deleted_at IS NULL`
	var row SolidRow
	if err := r.db.WithContext(ctx).Raw(q, id, mineID).Scan(&row).Error; err != nil {
		return nil, err
	}
	if row.ID == 0 {
		return nil, ErrNotFound
	}
	return &row, nil
}

// ListSolids 实体列表（可按状态筛）。
func (r *Repo) ListSolids(ctx context.Context, mineID int64, status string, limit, offset int) ([]SolidRow, int, error) {
	where := ` WHERE s.mine_id = ? AND s.deleted_at IS NULL`
	args := []any{mineID}
	if strings.TrimSpace(status) != "" {
		where += ` AND s.status = ?`
		args = append(args, status)
	}
	var total int
	if err := r.db.WithContext(ctx).Raw(
		`SELECT count(*) FROM sur_solid s`+where, args...).Scan(&total).Error; err != nil {
		return nil, 0, err
	}
	q := solidSelect + where + ` ORDER BY s.id DESC LIMIT ? OFFSET ?`
	var rows []SolidRow
	if err := r.db.WithContext(ctx).Raw(q, append(args, limit, offset)...).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	if rows == nil {
		rows = []SolidRow{}
	}
	return rows, total, nil
}

// SolidVolume 用 SFCGAL 求闭合实体的体积。
//
// CG_ 前缀而不是 ST_：PostGIS 3.5 起 ST_Volume 是废弃别名，每次调用都往日志刷
// "signature was deprecated"。两者同一个实现，用新名字不改变任何语义。
//
// CG_MakeSolid 把 PolyhedralSurface 声明成 solid。少了这一步，SFCGAL 会把输入
// 当成"一叠面片"，体积按面片包围处理，结果可能是 0 或没有意义的小数。
//
// **不要在构体主链路上调它**（2026-12-03 实测，v1.3）：650 面 / 351 点的拱巷实体
// 一次调用要 **4 分 38 秒**（98 面只要 1.5 s，随面数超线性；降到 3 位小数 5 分 08 秒、
// 三角化后 5 分 09 秒，与精度和面形状都无关）。构体体积已改用 pkg/geom 的棱柱公式
// （ALG-21 的规定口径，与这里的结果一致到 1e-6）。本方法保留给离线核对/排查用。
func (r *Repo) SolidVolume(ctx context.Context, polyhedralWKT string) (float64, error) {
	const q = `SELECT CG_Volume(CG_MakeSolid(ST_GeomFromText(?, 0)))`
	var v float64
	if err := r.db.WithContext(ctx).Raw(q, polyhedralWKT).Scan(&v).Error; err != nil {
		return 0, err
	}
	return v, nil
}

// SolidOverlap 两个实体的交叠体积与相交判定。
//
// 先判 ST_3DIntersects 再求交：不相交时求交集是白算一次布尔，
// 而"不相交"恰恰是最常见的情况（两条平行巷道）。
func (r *Repo) SolidOverlap(ctx context.Context, wktA, wktB string) (interVol float64, intersects bool, err error) {
	const q = `WITH a AS (SELECT CG_MakeSolid(ST_GeomFromText(?, 0)) AS g),
		b AS (SELECT CG_MakeSolid(ST_GeomFromText(?, 0)) AS g)
		SELECT ST_3DIntersects(a.g, b.g) AS hit,
		       CASE WHEN ST_3DIntersects(a.g, b.g)
		            THEN CG_Volume(CG_3DIntersection(a.g, b.g)) ELSE 0 END AS overlap
		FROM a, b`
	var out struct {
		Hit     bool    `gorm:"column:hit"`
		Overlap float64 `gorm:"column:overlap"`
	}
	if err := r.db.WithContext(ctx).Raw(q, wktA, wktB).Scan(&out).Error; err != nil {
		return 0, false, err
	}
	return out.Overlap, out.Hit, nil
}

// SolidUnion 两个实体的布尔并集：体积 + 合并后的几何 WKT。
//
// 为什么要把 WKT 一起带回来：M5-5 起 sur_solid.geom 是出口检查与后续布尔裁剪的
// 唯一输入。合并后的实体如果只落体积不落几何，这条合并实体就永远无法参与
// ALG-23/ALG-24——而它恰恰是最需要检查的那一类（多条巷道交叉处最容易破面）。
func (r *Repo) SolidUnion(ctx context.Context, wktA, wktB string) (float64, string, error) {
	const q = `WITH a AS (SELECT CG_MakeSolid(ST_GeomFromText(?, 0)) AS g),
		b AS (SELECT CG_MakeSolid(ST_GeomFromText(?, 0)) AS g),
		u AS (SELECT CG_3DUnion(a.g, b.g) AS g FROM a, b)
		SELECT CG_Volume(u.g) AS v, ST_AsText(u.g) AS wkt FROM u`
	var out struct {
		V   float64 `gorm:"column:v"`
		WKT string  `gorm:"column:wkt"`
	}
	if err := r.db.WithContext(ctx).Raw(q, wktA, wktB).Scan(&out).Error; err != nil {
		return 0, "", err
	}
	return out.V, out.WKT, nil
}

// int64ArrayLiteral 生成 pg 数组字面量 '{1,2}'。
// 空切片写 '{}' 而不是 NULL：merged_tunnel_ids 是 NOT NULL DEFAULT '{}'。
func int64ArrayLiteral(ids []int64) string {
	if len(ids) == 0 {
		return "{}"
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatInt(id, 10))
	}
	b.WriteByte('}')
	return b.String()
}

func mergeRecordOrNull(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	return string(raw)
}
