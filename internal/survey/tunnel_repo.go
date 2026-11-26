// tunnel_repo.go 巷道（sur_tunnel）的数据访问层。
//
// 为什么 M5-6 才补这张表：M5-1~M5-5 的一切都挂在 sur_traverse（导线）上——
// 断面挂导线、实体挂导线、计量只能按 solid 分组。而 sur_grade_line.tunnel_id 是
// NOT NULL 外键指向 sur_tunnel，腰线根本写不进去。设计要求腰线「沿
// sur_tunnel.centerline 展点」，所以这一层不是可选项。
//
// 派生规则（一条导线 = 一条巷道）：
//
//	tunnel_no   ← sur_traverse.code（矿内唯一，两边都有唯一索引，天然一一对应）
//	name        ← sur_traverse.tunnel_name
//	centerline  ← sur_traverse.geom
//	tunnel_type ← traverse_type 映射（见 tunnelTypeOf）
//	level_id / project_id / length 直接沿用
//	source_traverse_id ← sur_traverse.id（0025 新增，显式记录派生来源）
//
// 为什么用「幂等 upsert」而不是「生成时插一次」：实体生成、腰线生成、出图三处
// 都要用到 tunnel，各自插一次会撞唯一索引；而"先查后插"在并发下会两个请求同时
// 查到空、再同时插（23505）。upsert 把这两件事压成一条语句。
package survey

import (
	"context"
	"strings"

	"gorm.io/gorm"
)

// TunnelRow 巷道表行（内部用，含几何 WKT）。
type TunnelRow struct {
	ID               int64    `gorm:"column:id"`
	MineID           int64    `gorm:"column:mine_id"`
	ProjectID        *int64   `gorm:"column:project_id"`
	TunnelNo         string   `gorm:"column:tunnel_no"`
	Name             string   `gorm:"column:name"`
	TunnelType       string   `gorm:"column:tunnel_type"`
	LevelID          *int64   `gorm:"column:level_id"`
	Length           *float64 `gorm:"column:length"`
	CenterlineWKT    string   `gorm:"column:centerline_wkt"`
	SourceTraverseID *int64   `gorm:"column:source_traverse_id"`
	// TraverseID 取"派生的导线"：优先 source_traverse_id，回落到 tunnel_no = code
	// 的约定匹配。腰线要读测站，必须有这个 id。
	TraverseID *int64 `gorm:"column:traverse_id"`
	Version    int    `gorm:"column:version"`
}

// TunnelView 巷道列表项（PG-64 左栏）。
type TunnelView struct {
	ID             int64    `json:"id"`
	TunnelNo       string   `json:"tunnelNo"`
	Name           string   `json:"name"`
	TunnelType     string   `json:"tunnelType"`
	TunnelTypeName string   `json:"tunnelTypeName"`
	LevelID        *int64   `json:"levelId"`
	Length         *float64 `json:"length"`
	// TraverseID 派生来源。为零值时说明这条巷道不是从导线派生的（历史数据或手工建）。
	TraverseID *int64 `json:"traverseId"`
	// StationCount / SectionCount 来自导线侧，腰线生成需要至少 2 个测站。
	StationCount int `json:"stationCount"`
	SectionCount int `json:"sectionCount"`
	// GradeLineCount 已有腰线条数：界面要提示"重生成会覆盖"。
	GradeLineCount int    `json:"gradeLineCount"`
	CenterlineWKT  string `json:"-"`
	CreatedAt      string `json:"createdAt"`
}

// tunnelTypeOf 导线类型 → 巷道类型（sur_tunnel.ck_tunnel_type 白名单）。
//
// 映射不是一一对应：导线只有 main/branch/raise/connection 四种，而巷道有
// drift/crosscut/raise/shaft/inclined/chamber 六种。branch（支导线）在巷道语义里
// 最常见的是穿脉，但支导线也可能是沿脉的短支；这里取 crosscut 并在界面允许人工改。
// connection（联络道）按穿脉处理：它本来就是连通两条巷道的短段。
func tunnelTypeOf(traverseType string) string {
	switch traverseType {
	case "main":
		return "drift"
	case "raise":
		return "raise"
	default: // branch / connection
		return "crosscut"
	}
}

// EnsureTunnels 按导线幂等派生巷道，返回受影响的巷道 id。
//
// traverseIDs 为空时不做事（不是"全部"）——把空切片当"所有导线"会让一次误调用
// 在库里长出几十条巷道，而这些巷道会出现在出图的巷道清单里。
func (r *Repo) EnsureTunnels(ctx context.Context, tx *gorm.DB, mineID, userID int64, traverseIDs []int64) ([]int64, error) {
	if len(traverseIDs) == 0 {
		return []int64{}, nil
	}
	// ON CONFLICT 必须带部分索引的谓词（WHERE deleted_at IS NULL），否则 PG 推断不到
	// uq_sur_tunnel 这个唯一索引，会报 "there is no unique or exclusion constraint
	// matching the ON CONFLICT specification"。
	const q = `INSERT INTO sur_tunnel AS tu
		(mine_id, project_id, tunnel_no, name, tunnel_type, level_id,
		 centerline, length, source_traverse_id, created_by)
		SELECT t.mine_id, t.project_id, t.code, t.tunnel_name,
		       CASE t.traverse_type
		            WHEN 'main'   THEN 'drift'
		            WHEN 'raise'  THEN 'raise'
		            ELSE 'crosscut'
		       END,
		       t.level_id, t.geom, t.total_length, t.id, ?
		FROM sur_traverse t
		WHERE t.mine_id = ? AND t.id IN (?) AND t.deleted_at IS NULL AND t.geom IS NOT NULL
		ON CONFLICT (mine_id, tunnel_no) WHERE deleted_at IS NULL DO UPDATE SET
		    name               = EXCLUDED.name,
		    centerline         = EXCLUDED.centerline,
		    length             = EXCLUDED.length,
		    source_traverse_id = EXCLUDED.source_traverse_id,
		    level_id           = EXCLUDED.level_id,
		    updated_at         = now()
		RETURNING id`
	var ids []int64
	if err := r.conn(tx).WithContext(ctx).Raw(q, userID, mineID, traverseIDs).Scan(&ids).Error; err != nil {
		return nil, err
	}
	if ids == nil {
		ids = []int64{}
	}
	return ids, nil
}

// ListTunnels 巷道列表。keyword 模糊匹配编号与名称（空则不筛）。
func (r *Repo) ListTunnels(ctx context.Context, mineID int64, keyword string, limit int) ([]TunnelView, error) {
	if limit <= 0 {
		limit = 200
	}
	kw := strings.TrimSpace(keyword)
	const q = `SELECT tu.id, tu.tunnel_no, tu.name, tu.tunnel_type, tu.level_id, tu.length,
		       tu.source_traverse_id AS traverse_id,
		       COALESCE(ST_AsText(tu.centerline), '') AS centerline_wkt,
		       to_char(tu.created_at, 'YYYY-MM-DD"T"HH24:MI:SSOF') AS created_at,
		       (SELECT count(*) FROM sur_station st
		          JOIN sur_traverse tv ON tv.id = st.traverse_id
		         WHERE tv.mine_id = tu.mine_id AND tv.code = tu.tunnel_no
		           AND tv.deleted_at IS NULL) AS station_count,
		       (SELECT count(*) FROM sur_tunnel_section se
		         WHERE se.tunnel_id = tu.id AND se.deleted_at IS NULL) AS section_count,
		       (SELECT count(*) FROM sur_grade_line gl
		         WHERE gl.tunnel_id = tu.id AND gl.deleted_at IS NULL) AS grade_line_count
		FROM sur_tunnel tu
		WHERE tu.mine_id = ? AND tu.deleted_at IS NULL
		  AND (? = '' OR tu.tunnel_no ILIKE '%' || ? || '%' OR tu.name ILIKE '%' || ? || '%')
		ORDER BY tu.tunnel_no
		LIMIT ?`
	var rows []TunnelView
	if err := r.db.WithContext(ctx).Raw(q, mineID, kw, kw, kw, limit).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []TunnelView{}
	}
	for i := range rows {
		rows[i].TunnelTypeName = tunnelTypeName(rows[i].TunnelType)
	}
	return rows, nil
}

// GetTunnel 取一条巷道（含中线 WKT 与派生来源导线）。
func (r *Repo) GetTunnel(ctx context.Context, mineID, tunnelID int64) (*TunnelRow, error) {
	// LEFT JOIN 而不是只读 source_traverse_id：0025 之前派生出来的巷道那一列是空
	// （或者手工建的巷道从来没填过），而它们的 tunnel_no 照样等于导线 code。
	// 只用 source_traverse_id 会让这类巷道"存在但生成不了腰线"，报的是
	// "巷道 0 个测站"，用户看不出是派生关系缺失。
	const q = `SELECT tu.id, tu.mine_id, tu.project_id, tu.tunnel_no, tu.name, tu.tunnel_type,
		       tu.level_id, tu.length,
		       COALESCE(ST_AsText(tu.centerline), '') AS centerline_wkt,
		       tu.source_traverse_id,
		       COALESCE(tu.source_traverse_id, t.id) AS traverse_id,
		       tu.version
		FROM sur_tunnel tu
		LEFT JOIN sur_traverse t
		       ON t.mine_id = tu.mine_id AND t.code = tu.tunnel_no AND t.deleted_at IS NULL
		WHERE tu.id = ? AND tu.mine_id = ? AND tu.deleted_at IS NULL`
	var out TunnelRow
	if err := r.db.WithContext(ctx).Raw(q, tunnelID, mineID).Scan(&out).Error; err != nil {
		return nil, err
	}
	if out.ID == 0 {
		return nil, ErrNotFound
	}
	return &out, nil
}

// TunnelByTraverse 按导线取巷道（腰线接口允许直接传 traverseId）。
func (r *Repo) TunnelByTraverse(ctx context.Context, mineID, traverseID int64) (*TunnelRow, error) {
	const q = `SELECT tu.id, tu.mine_id, tu.project_id, tu.tunnel_no, tu.name, tu.tunnel_type,
		       tu.level_id, tu.length,
		       COALESCE(ST_AsText(tu.centerline), '') AS centerline_wkt,
		       tu.source_traverse_id,
		       COALESCE(tu.source_traverse_id, t.id) AS traverse_id,
		       tu.version
		FROM sur_tunnel tu
		JOIN sur_traverse t ON t.mine_id = tu.mine_id AND t.code = tu.tunnel_no
		WHERE t.id = ? AND t.mine_id = ? AND tu.deleted_at IS NULL
		LIMIT 1`
	var out TunnelRow
	if err := r.db.WithContext(ctx).Raw(q, traverseID, mineID).Scan(&out).Error; err != nil {
		return nil, err
	}
	if out.ID == 0 {
		return nil, ErrNotFound
	}
	return &out, nil
}

// tunnelTypeName 巷道类型的中文名（与 sys_dict_item 的 tunnel_type 对齐）。
func tunnelTypeName(t string) string {
	switch t {
	case "drift":
		return "沿脉"
	case "crosscut":
		return "穿脉"
	case "raise":
		return "天井"
	case "shaft":
		return "竖井"
	case "inclined":
		return "斜井"
	case "chamber":
		return "硐室"
	default:
		return t
	}
}
