// version_repo.go 储量成果版本的持久化（API-119~124 的全部 SQL）。
//
// 三条设计纪律在这里落地（6.8.3）：
//  1. 状态只能通过 VersionTransition 改，业务层不得出现 UPDATE ... status = 'xxx'；
//  2. 乐观迁移：WHERE id = ? AND status = ? 且影响 0 行即冲突，返回 10005/409；
//  3. 每次迁移写 sys_audit_log，且与状态迁移**同一事务**（分开写就会出现
//     "状态变了但没留痕"或"留了痕但状态没变"两种都查不清的情况）。
//
// 另一条自律：所有读写都带 mine_id。跨矿读一条成果版本，比读不到更危险——
// 储量数据是矿权资产，串矿等于泄露。
package reserve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// VersionGet 取单个成果版本（含全部字段）。
func (r *Repo) VersionGet(ctx context.Context, mineID, id int64) (*ReserveVersion, error) {
	var out ReserveVersion
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).
		Take(&out).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// VersionList 列出项目的成果版本（projectID = 0 表示不限项目）。
func (r *Repo) VersionList(ctx context.Context, mineID, projectID int64, status string) ([]VersionListRow, error) {
	q := r.db.WithContext(ctx).Raw(`
		SELECT id, code, name, version_no, calc_method, status,
		       total_volume, total_tonnage, is_readonly,
		       submitted_at, approved_at, published_at, created_at, version
		FROM res_reserve_version
		WHERE mine_id = ? AND deleted_at IS NULL
		  AND (? = 0 OR project_id = ?)
		  AND (? = '' OR status = ?)
		ORDER BY id DESC`,
		mineID, projectID, projectID, status, status)
	var out []VersionListRow
	if err := q.Scan(&out).Error; err != nil {
		return nil, err
	}
	return nonNil(out), nil
}

// VersionFindDraft 找同项目、同计算路径的草稿（用于"反复重算只留一条草稿"）。
func (r *Repo) VersionFindDraft(ctx context.Context, tx *gorm.DB, mineID, projectID int64) (*ReserveVersion, error) {
	var out ReserveVersion
	err := r.pick(tx).WithContext(ctx).Raw(`
		SELECT * FROM res_reserve_version
		WHERE mine_id = ? AND project_id = ? AND status = 'draft' AND deleted_at IS NULL
		ORDER BY id DESC LIMIT 1`, mineID, projectID).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	if out.ID == 0 {
		return nil, ErrNotFound
	}
	return &out, nil
}

// VersionInsert 新建成果版本（状态 draft）。
func (r *Repo) VersionInsert(ctx context.Context, tx *gorm.DB, v *ReserveVersion) (int64, error) {
	var id int64
	err := r.pick(tx).WithContext(ctx).Raw(`
		INSERT INTO res_reserve_version
		(mine_id, project_id, code, name, version_no, calc_method,
		 block_chain_id, section_chain_id,
		 total_volume, total_tonnage, avg_grades, metal_mass, category_summary,
		 status, created_by, updated_by)
		VALUES (?,?,?,?,?,?,?,?,?,?,?::jsonb,?::jsonb,?::jsonb,'draft',?,?)
		RETURNING id`,
		v.MineID, v.ProjectID, v.Code, v.Name, max(v.VersionNo, 1), v.CalcMethod,
		v.BlockChainID, v.SectionChainID,
		v.TotalVolume, v.TotalTonnage,
		rawJSONOrEmptyObject(v.AvgGrades), rawJSONOrEmptyObject(v.MetalMass), nullJSONOrNull(v.CategorySummary),
		v.CreatedBy, v.UpdatedBy).Scan(&id).Error
	return id, err
}

// VersionUpdateDraft 覆盖草稿的汇总内容（只允许 draft，状态校验由 SQL 兜住）。
//
// 为什么允许改 code / name：草稿是"还没定名"的中间态，
// 用户在 PG-45 上第一次填的名字往往就是随手写的；提交后就不许改了。
func (r *Repo) VersionUpdateDraft(ctx context.Context, tx *gorm.DB, v *ReserveVersion, expectVer int) error {
	res := r.pick(tx).WithContext(ctx).Exec(`
		UPDATE res_reserve_version SET
			code = ?, name = ?, calc_method = ?,
			block_chain_id = ?, section_chain_id = ?,
			total_volume = ?, total_tonnage = ?,
			avg_grades = ?::jsonb, metal_mass = ?::jsonb, category_summary = ?::jsonb,
			updated_by = ?, updated_at = now(), version = version + 1
		WHERE id = ? AND mine_id = ? AND status = 'draft' AND deleted_at IS NULL
		  AND (? = 0 OR version = ?)`,
		v.Code, v.Name, v.CalcMethod, v.BlockChainID, v.SectionChainID,
		v.TotalVolume, v.TotalTonnage,
		rawJSONOrEmptyObject(v.AvgGrades), rawJSONOrEmptyObject(v.MetalMass), nullJSONOrNull(v.CategorySummary),
		v.UpdatedBy, v.ID, v.MineID, expectVer, expectVer)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errs.New(errs.CodeStateConflict,
			"该成果已被提交或删除（只有草稿才能修改），请刷新后重试")
	}
	return nil
}

// versionTransitionPatch 一次迁移要附加的字段。
//
// 用"标记位 + 值"而不是多个可选指针：迁移只有五种（提交/通过/驳回/发布/作废），
// 每种要写的字段固定，堆指针会让调用方误以为可以任意组合。
type versionTransitionPatch struct {
	SubmittedBy    int64
	StampSubmit    bool
	ApprovedBy     int64
	StampApprove   bool
	ApproveComment string
	StampPublish   bool
	Readonly       bool
	UpdatedBy      int64
}

// VersionTransition 状态迁移的唯一入口。
//
// 顺序：行锁预检（给出精确原因）→ 带 status 守卫的 UPDATE（守住并发）→ 审计。
// 预检与 UPDATE 都在同一事务，且 UPDATE 仍带 status 条件：
// 预检负责"说清楚为什么不行"，UPDATE 条件负责"在并发下真的不写进去"。
func (r *Repo) VersionTransition(
	ctx context.Context, mineID, id int64,
	from, to string, patch versionTransitionPatch, expectVer int,
	action, userName, remark string,
) (*ReserveVersion, error) {
	var out *ReserveVersion
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cur ReserveVersion
		if err := tx.Raw(`
			SELECT * FROM res_reserve_version
			WHERE id = ? AND mine_id = ? AND deleted_at IS NULL
			FOR UPDATE`, id, mineID).Scan(&cur).Error; err != nil {
			return err
		}
		if cur.ID == 0 {
			return ErrNotFound
		}
		if cur.Status != from {
			return errs.New(errs.CodeStateConflict, fmt.Sprintf(
				"该成果当前状态为「%s」，不能执行「%s」（可能已被他人处理，请刷新后重试）",
				VersionStatusText(cur.Status), VersionStatusText(to)))
		}
		if expectVer > 0 && cur.Version != expectVer {
			return newErrWithDetails(errs.CodeStateConflict, fmt.Sprintf(
				"该成果已被他人修改（当前版本 %d，你提交的是 %d），请刷新后重试", cur.Version, expectVer),
				map[string]any{"currentVersion": cur.Version})
		}

		res := tx.Exec(`
			UPDATE res_reserve_version SET
				status = ?,
				submitted_by   = COALESCE(NULLIF(?, 0), submitted_by),
				submitted_at   = CASE WHEN ?::boolean THEN now() ELSE submitted_at END,
				approved_by    = COALESCE(NULLIF(?, 0), approved_by),
				approved_at    = CASE WHEN ?::boolean THEN now() ELSE approved_at END,
				approve_comment = COALESCE(NULLIF(?, ''), approve_comment),
				published_at   = CASE WHEN ?::boolean THEN now() ELSE published_at END,
				is_readonly    = CASE WHEN ?::boolean THEN true ELSE is_readonly END,
				updated_by = ?, updated_at = now(), version = version + 1
			WHERE id = ? AND mine_id = ? AND status = ? AND deleted_at IS NULL`,
			to,
			patch.SubmittedBy, patch.StampSubmit,
			patch.ApprovedBy, patch.StampApprove,
			patch.ApproveComment,
			patch.StampPublish,
			patch.Readonly,
			patch.UpdatedBy, id, mineID, from)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			// 行锁已经预检过，走到这里说明有人在本事务之外改了这一行（极少但可能）。
			return errs.New(errs.CodeStateConflict, "该成果状态已变化，请刷新后重试")
		}

		if err := insertVersionAudit(tx, mineID, patch.UpdatedBy, userName, action, id, from, to, remark); err != nil {
			return err
		}

		var fresh ReserveVersion
		if err := tx.Raw(`SELECT * FROM res_reserve_version WHERE id = ?`, id).Scan(&fresh).Error; err != nil {
			return err
		}
		out = &fresh
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// insertVersionAudit 写审计（sys_audit_log 只 INSERT，分区表）。
func insertVersionAudit(tx *gorm.DB, mineID, userID int64, userName, action string, id int64, from, to, remark string) error {
	if userName == "" {
		userName = fmt.Sprintf("user#%d", userID)
	}
	before, _ := json.Marshal(map[string]any{"status": from})
	after, _ := json.Marshal(map[string]any{"status": to, "remark": remark})
	return tx.Exec(`
		INSERT INTO sys_audit_log
		(mine_id, user_id, user_name, source, action, object_type, object_id, before_value, after_value)
		VALUES (?, ?, ?, 'web', ?, 'res_reserve_version', ?, ?::jsonb, ?::jsonb)`,
		mineID, userID, userName, action, fmt.Sprintf("%d", id), string(before), string(after)).Error
}

// UserNameByID 取用户名（审计留痕用；查不到时返回空串，由调用方兜底）。
func (r *Repo) UserNameByID(ctx context.Context, userID int64) string {
	if userID <= 0 {
		return ""
	}
	var name string
	if err := r.db.WithContext(ctx).Raw(
		`SELECT username FROM sys_user WHERE id = ?`, userID).Scan(&name).Error; err != nil {
		return ""
	}
	return name
}

// ChainBrief 计算链的归属与类型（校验"这条链能不能挂到该成果上"）。
//
// 只取三列：挂接只需要知道"是不是本矿本项目""是块段法还是断面法"。
// 把整行 chain（含 input_manifest 这个可能很大的 jsonb）捞出来，
// 一次详情请求就多传输几十 KB，而页面并不显示它。
func (r *Repo) ChainBrief(ctx context.Context, mineID, chainID int64) (projectID int64, calcType string, err error) {
	var row struct {
		ProjectID int64  `gorm:"column:project_id"`
		CalcType  string `gorm:"column:calc_type"`
	}
	if err := r.db.WithContext(ctx).Raw(`
		SELECT project_id, calc_type FROM res_calc_chain
		WHERE id = ? AND mine_id = ?`, chainID, mineID).Scan(&row).Error; err != nil {
		return 0, "", err
	}
	if row.CalcType == "" {
		return 0, "", ErrNotFound
	}
	return row.ProjectID, row.CalcType, nil
}

// ===== 两法汇总取数 =====
// BlockChainSummary 汇总一条块段法计算链（res_block_calc）。
//
// 品位按吨位加权、金属量按元素求和，与 ALG-15 同一口径：
// 平均品位 = Σ(Qᵢ·Cᵢ)/ΣQᵢ。这里在 SQL 里算完再返回，
// 不把几万行明细捞到 Go 里循环——报告页刷新一次不该拖走整张表。
func (r *Repo) BlockChainSummary(ctx context.Context, mineID, chainID int64) (*MethodSummary, error) {
	out := &MethodSummary{ChainID: chainID, Method: CalcMethodBlock,
		AvgGrades: map[string]float64{}, MetalMass: map[string]float64{}}

	var head struct {
		SegmentCount int      `gorm:"column:segment_count"`
		TotalVolume  float64  `gorm:"column:total_volume"`
		TotalTonnage *float64 `gorm:"column:total_tonnage"`
	}
	if err := r.db.WithContext(ctx).Raw(`
		SELECT count(*) AS segment_count,
		       COALESCE(sum(volume), 0) AS total_volume,
		       sum(tonnage) AS total_tonnage
		FROM res_block_calc
		WHERE mine_id = ? AND chain_id = ? AND is_valid`, mineID, chainID).Scan(&head).Error; err != nil {
		return nil, err
	}
	if head.SegmentCount == 0 {
		return nil, ErrNotFound
	}
	out.SegmentCount = head.SegmentCount
	out.TotalVolume = head.TotalVolume
	out.TotalTonnage = head.TotalTonnage

	var grades []struct {
		Key   string   `gorm:"column:key"`
		Value *float64 `gorm:"column:value"`
	}
	if err := r.db.WithContext(ctx).Raw(`
		SELECT g.key AS key,
		       sum(g.value::numeric * COALESCE(bc.tonnage, 0))
		         / NULLIF(sum(COALESCE(bc.tonnage, 0)), 0) AS value
		FROM res_block_calc bc
		JOIN LATERAL jsonb_each_text(bc.grades) g ON true
		WHERE bc.mine_id = ? AND bc.chain_id = ? AND bc.is_valid
		GROUP BY g.key`, mineID, chainID).Scan(&grades).Error; err != nil {
		return nil, err
	}
	for _, g := range grades {
		if g.Value != nil {
			out.AvgGrades[g.Key] = *g.Value
		}
	}

	var metals []struct {
		Key   string   `gorm:"column:key"`
		Value *float64 `gorm:"column:value"`
	}
	if err := r.db.WithContext(ctx).Raw(`
		SELECT g.key AS key, sum(g.value::numeric) AS value
		FROM res_block_calc bc
		JOIN LATERAL jsonb_each_text(bc.metal_mass) g ON true
		WHERE bc.mine_id = ? AND bc.chain_id = ? AND bc.is_valid
		GROUP BY g.key`, mineID, chainID).Scan(&metals).Error; err != nil {
		return nil, err
	}
	for _, m := range metals {
		if m.Value != nil {
			out.MetalMass[m.Key] = *m.Value
		}
	}

	var cats []struct {
		Category string   `gorm:"column:category"`
		Volume   float64  `gorm:"column:volume"`
		Tonnage  *float64 `gorm:"column:tonnage"`
		Metal    float64  `gorm:"column:metal"`
		Segments int      `gorm:"column:segments"`
	}
	// 分类别的金属量取"该类别下各元素金属量之和"。
	// 多元素同时赋存时这个数没有物理意义（不同元素不能相加），
	// 所以页面上只把它当量级参考，元素级明细在 avgGrades/metalMass 里。
	if err := r.db.WithContext(ctx).Raw(`
		SELECT bc.reserve_category AS category,
		       COALESCE(sum(bc.volume), 0) AS volume,
		       sum(bc.tonnage) AS tonnage,
		       COALESCE(sum((SELECT sum(v::numeric) FROM jsonb_each_text(bc.metal_mass) AS x(k, v))), 0) AS metal,
		       count(*) AS segments
		FROM res_block_calc bc
		WHERE bc.mine_id = ? AND bc.chain_id = ? AND bc.is_valid
		GROUP BY bc.reserve_category
		ORDER BY bc.reserve_category`, mineID, chainID).Scan(&cats).Error; err != nil {
		return nil, err
	}
	for _, c := range cats {
		ca := CategoryAmount{Category: c.Category, Volume: c.Volume, Metal: c.Metal, Segments: c.Segments}
		if c.Tonnage != nil {
			ca.Tonnage = *c.Tonnage
		}
		out.CategorySummary = append(out.CategorySummary, ca)
	}
	return out, nil
}

// SectionChainSummary 汇总一条断面法计算链（res_section_calc 单行已是汇总）。
func (r *Repo) SectionChainSummary(ctx context.Context, mineID, chainID int64) (*MethodSummary, error) {
	var row struct {
		TotalVolume     float64  `gorm:"column:total_volume"`
		TotalTonnage    *float64 `gorm:"column:total_tonnage"`
		AvgGrades       []byte   `gorm:"column:avg_grades"`
		MetalMass       []byte   `gorm:"column:metal_mass"`
		SegmentCount    int      `gorm:"column:segment_count"`
		CategorySummary []byte   `gorm:"column:category_summary"`
		ExtrapVolume    float64  `gorm:"column:extrap_volume"`
		GradeFallback   *string  `gorm:"column:grade_fallback"`
	}
	if err := r.db.WithContext(ctx).Raw(`
		SELECT sc.total_volume, sc.total_tonnage, sc.avg_grades, sc.metal_mass,
		       sc.segment_count, sc.category_summary, sc.extrap_volume,
		       ch.input_manifest ->> 'gradeFallback' AS grade_fallback
		FROM res_section_calc sc
		JOIN res_calc_chain ch ON ch.id = sc.chain_id
		WHERE sc.mine_id = ? AND sc.chain_id = ? AND sc.is_valid
		ORDER BY sc.id DESC LIMIT 1`, mineID, chainID).Scan(&row).Error; err != nil {
		return nil, err
	}
	if row.SegmentCount == 0 && row.TotalVolume == 0 {
		return nil, ErrNotFound
	}

	out := &MethodSummary{
		ChainID:      chainID,
		Method:       CalcMethodSection,
		TotalVolume:  row.TotalVolume,
		TotalTonnage: row.TotalTonnage,
		AvgGrades:    decodeFloatMap(row.AvgGrades),
		MetalMass:    decodeFloatMap(row.MetalMass),
		SegmentCount: row.SegmentCount,
	}
	out.CategorySummary = decodeCategoryAmounts(row.CategorySummary)
	if row.ExtrapVolume > 0 {
		ev := row.ExtrapVolume
		out.ExtrapVolume = &ev
		if row.TotalVolume > 0 {
			ratio := ev / row.TotalVolume
			out.ExtrapRatio = &ratio
		}
	}
	if row.GradeFallback != nil && strings.EqualFold(*row.GradeFallback, "true") {
		out.GradeFallback = true
	}
	return out, nil
}

// decodeCategoryAmounts 解析断面法的分类别数组。
func decodeCategoryAmounts(b []byte) []CategoryAmount {
	out := []CategoryAmount{}
	if len(b) == 0 {
		return out
	}
	if json.Unmarshal(b, &out) != nil {
		return []CategoryAmount{}
	}
	return out
}

// ===== 小工具 =====

func rawJSONOrEmptyObject(b []byte) string {
	if len(b) == 0 {
		return "{}"
	}
	if !json.Valid(b) {
		return "{}"
	}
	return string(b)
}

func nullJSONOrNull(b []byte) any {
	if len(b) == 0 || !json.Valid(b) {
		return nil
	}
	return string(b)
}
