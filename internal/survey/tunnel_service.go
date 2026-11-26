// tunnel_service.go 巷道派生与查询（E09 的前置，设计未列接口，本批补）。
//
// 设计 7.2 的 M5 接口表里没有 sur_tunnel 的写入口：它假定"巷道"是断面与实体生成
// 的副产品。但 ALG-25 要求腰线沿 sur_tunnel.centerline 展点，而 sur_grade_line.tunnel_id
// 是 NOT NULL 外键——没有巷道就写不进腰线。所以本批把这条路补上，做成**从导线派生**：
// 一条导线 = 一条巷道，幂等，可重复调用。
//
// 为什么不让前端手工建巷道：现场数据本来就是按导线录的（PG-60 导的是导线与支距），
// 要求用户再手工填一遍巷道编号与中线，等于让他把已经有的数据抄第二遍——抄错一位
// 就得到一条位置偏移的巷道，而后续所有腰线与出图都跟着错。
package survey

import (
	"context"
	"fmt"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// DeriveTunnelsRequest 从导线派生巷道。
type DeriveTunnelsRequest struct {
	// TraverseIDs 要派生的导线。为空时**不做任何事**（不是"全部导线"）。
	TraverseIDs []int64 `json:"traverseIds"`
}

// DeriveTunnelsResult 派生结果。
type DeriveTunnelsResult struct {
	TunnelIDs []int64      `json:"tunnelIds"`
	Tunnels   []TunnelView `json:"tunnels"`
	Warnings  []string     `json:"warnings"`
}

// DeriveTunnels 按导线幂等生成巷道。
func (s *Service) DeriveTunnels(ctx context.Context, mineID, userID int64, in DeriveTunnelsRequest) (*DeriveTunnelsResult, error) {
	if len(in.TraverseIDs) == 0 {
		return nil, errs.New(errs.CodeBadParam, "请先选择要派生巷道的导线（一次最多 200 条）")
	}
	if len(in.TraverseIDs) > 200 {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"一次最多派生 200 条巷道，本次选了 %d 条", len(in.TraverseIDs)))
	}

	// 先看哪些导线没有中线或测站不足：这类导线派生出来的巷道会是一条空线，
	// 而空巷道在 PG-64 里看起来像"生成了但腰线算不出来"，用户得反过来猜原因。
	warns := make([]string, 0, 2)
	traverses, err := s.repo.ListTraversesByIDs(ctx, mineID, in.TraverseIDs)
	if err != nil {
		return nil, err
	}
	found := map[int64]bool{}
	for _, t := range traverses {
		found[t.ID] = true
		if t.GeomText == "" {
			warns = append(warns, fmt.Sprintf("导线 %s 还没有测站（无中线），已跳过", t.Code))
		}
	}
	for _, id := range in.TraverseIDs {
		if !found[id] {
			warns = append(warns, fmt.Sprintf("导线 %d 不存在或不属于本矿山，已跳过", id))
		}
	}

	ids, err := s.repo.EnsureTunnels(ctx, nil, mineID, userID, in.TraverseIDs)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, errs.New(errs.CodeBadParam,
			"没有可派生的巷道：选中的导线都缺少中线（测站不足 2 个）")
	}
	list, err := s.repo.ListTunnels(ctx, mineID, "", 200)
	if err != nil {
		return nil, err
	}
	want := map[int64]bool{}
	for _, id := range ids {
		want[id] = true
	}
	out := make([]TunnelView, 0, len(ids))
	for _, v := range list {
		if want[v.ID] {
			out = append(out, v)
		}
	}
	return &DeriveTunnelsResult{TunnelIDs: ids, Tunnels: out, Warnings: warns}, nil
}

// ListTunnels 巷道列表（PG-64 左栏）。
func (s *Service) ListTunnels(ctx context.Context, mineID int64, keyword string) ([]TunnelView, error) {
	return s.repo.ListTunnels(ctx, mineID, keyword, 200)
}

// ListTraversesByIDs 按 id 批量取导线。
//
// 为什么不在 EnsureTunnels 里顺手做这个校验：SQL 里做校验只能靠"插入 0 行"，
// 而 0 行的原因可能是"id 不存在"也可能是"没有 geom"，两种处置完全不同——
// 前者让用户确认选中项，后者让他先去补测站。
func (r *Repo) ListTraversesByIDs(ctx context.Context, mineID int64, ids []int64) ([]Traverse, error) {
	if len(ids) == 0 {
		return []Traverse{}, nil
	}
	const q = `SELECT id, mine_id, project_id, code, tunnel_name, level_id, traverse_type,
		       from_point, to_point, total_length,
		       COALESCE(ST_AsText(geom), '') AS geom_text,
		       created_at, updated_at, created_by, version
		FROM sur_traverse
		WHERE mine_id = ? AND id IN (?) AND deleted_at IS NULL
		ORDER BY id`
	var rows []Traverse
	if err := r.db.WithContext(ctx).Raw(q, mineID, ids).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []Traverse{}
	}
	return rows, nil
}
