// repo.go 项目与坐标系模块的数据访问层。
//
// 约定（与 platform/repo.go 一致）：
//   - 所有方法必须显式带 mine_id 条件，禁止裸查业务表（设计 10.4.4）；
//   - 软删除表统一加 deleted_at IS NULL，不依赖 gorm 的软删插件（迁移是唯一事实来源）；
//   - 需要与业务数据同事务的方法额外收一个 tx 参数（nil 表示用默认连接）。
package project

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// ErrNotFound 记录不存在（或不属于该矿山——不区分，避免探测其他矿山的 ID）。
var ErrNotFound = errors.New("project: 记录不存在")

// isUniqueViolation 判断 PostgreSQL 唯一键冲突（SQLSTATE 23505）。
//
// 用错误文本判断而不是引 pgconn：M1 只需要区分"编号撞车"这一种情况，
// 引入驱动内部类型会让 mock 与未来换驱动都变麻烦，而 23505 与
// "duplicate key value" 在 pgx 与 lib/pq 下都是稳定出现的。
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "23505") || strings.Contains(s, "duplicate key value")
}

// Repo 数据访问层。
type Repo struct {
	db *gorm.DB
}

// NewRepo 构造仓储。
func NewRepo(db *gorm.DB) *Repo { return &Repo{db: db} }

// DB 暴露底层连接，供 service 开事务。
func (r *Repo) DB() *gorm.DB { return r.db }

func (r *Repo) pick(tx *gorm.DB) *gorm.DB {
	if tx != nil {
		return tx
	}
	return r.db
}

// ===== 矿山（sys_mine 属平台表，这里只读取建项目所需的 4 个字段）=====

// MineBindings 读矿山的坐标原点与三件套绑定。
func (r *Repo) MineBindings(ctx context.Context, mineID int64) (MineBindings, error) {
	// 逐列打 column 标签：Raw + Scan 不做命名策略转换，字段名与列名不一致时会静默留零值。
	var row struct {
		ID           int64   `gorm:"column:id"`
		OriginX      float64 `gorm:"column:origin_x"`
		OriginY      float64 `gorm:"column:origin_y"`
		OriginZ      float64 `gorm:"column:origin_z"`
		CurrentCrsID *int64  `gorm:"column:current_crs_id"`
		VdatumID     *int64  `gorm:"column:vdatum_id"`
		UnitSchemeID *int64  `gorm:"column:unit_scheme_id"`
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, origin_x, origin_y, origin_z, current_crs_id, vdatum_id, unit_scheme_id
		  FROM sys_mine
		 WHERE id = ? AND deleted_at IS NULL`, mineID).Scan(&row).Error
	if err != nil {
		return MineBindings{}, err
	}
	if row.ID == 0 {
		return MineBindings{}, ErrNotFound
	}
	return MineBindings{
		MineID: row.ID, OriginX: row.OriginX, OriginY: row.OriginY, OriginZ: row.OriginZ,
		CurrentCrsID: row.CurrentCrsID, VdatumID: row.VdatumID, UnitSchemeID: row.UnitSchemeID,
	}, nil
}

// MineCode 矿山编码（编号规则里的 {mine} 变量）。
func (r *Repo) MineCode(ctx context.Context, mineID int64) (string, error) {
	var code string
	err := r.db.WithContext(ctx).Raw(
		`SELECT code FROM sys_mine WHERE id = ? AND deleted_at IS NULL`, mineID).Scan(&code).Error
	return code, err
}

// CountProjectRefs 统计引用某资源的项目数。
//
// column 只接受白名单（crs_id / vdatum_id / unit_scheme_id），
// 因为它是拼进 SQL 的列名，绝不能用外部字符串。
func (r *Repo) CountProjectRefs(ctx context.Context, mineID int64, column string, id int64) (int64, error) {
	switch column {
	case "crs_id", "vdatum_id", "unit_scheme_id":
	default:
		return 0, fmt.Errorf("project: 非法的引用列 %q", column)
	}
	var n int64
	err := r.db.WithContext(ctx).Raw(fmt.Sprintf(
		`SELECT count(*) FROM prj_project WHERE mine_id = ? AND %s = ? AND deleted_at IS NULL`, column),
		mineID, id).Scan(&n).Error
	return n, err
}

// ===== 项目 =====

// ProjectQuery 项目列表筛选。
type ProjectQuery struct {
	Status      string
	ProjectType string
	CalcYear    int
	Keyword     string
	Page        int
	Size        int
}

// ProjectList 分页列表（API-036）。
func (r *Repo) ProjectList(ctx context.Context, mineID int64, q ProjectQuery) ([]Project, int64, error) {
	db := r.db.WithContext(ctx).Model(&Project{}).
		Where("mine_id = ? AND deleted_at IS NULL", mineID)
	if q.Status != "" {
		db = db.Where("status = ?", q.Status)
	}
	if q.ProjectType != "" {
		db = db.Where("project_type = ?", q.ProjectType)
	}
	if q.CalcYear > 0 {
		db = db.Where("calc_year = ?", q.CalcYear)
	}
	if kw := strings.TrimSpace(q.Keyword); kw != "" {
		like := "%" + kw + "%"
		db = db.Where("(code ILIKE ? OR name ILIKE ?)", like, like)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if q.Size <= 0 || q.Size > 200 {
		q.Size = 20
	}
	if q.Page <= 0 {
		q.Page = 1
	}
	var out []Project
	err := db.Order("calc_year DESC, id DESC").
		Offset((q.Page - 1) * q.Size).Limit(q.Size).Find(&out).Error
	return out, total, err
}

// ProjectGet 取单个项目（带矿山隔离）。
func (r *Repo) ProjectGet(ctx context.Context, mineID, id int64) (*Project, error) {
	var p Project
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// ProjectActive 查同矿同类型同年度在办项目（用于"旧的转 historical"）。
func (r *Repo) ProjectActive(ctx context.Context, mineID int64, ptype string, year int) (*Project, error) {
	var p Project
	err := r.db.WithContext(ctx).
		Where(`mine_id = ? AND project_type = ? AND calc_year = ? AND status = 'active' AND deleted_at IS NULL`,
			mineID, ptype, year).
		Order("id DESC").First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// ProjectInsert 写项目。
func (r *Repo) ProjectInsert(ctx context.Context, tx *gorm.DB, p *Project) error {
	return r.pick(tx).WithContext(ctx).Create(p).Error
}

// ProjectUpdateFields 乐观锁更新（只改名称/负责人/年度/备注）。
func (r *Repo) ProjectUpdateFields(ctx context.Context, p *Project, expectVersion int) (bool, error) {
	res := r.db.WithContext(ctx).Model(&Project{}).
		Where("id = ? AND mine_id = ? AND version = ? AND deleted_at IS NULL",
			p.ID, p.MineID, expectVersion).
		Updates(map[string]any{
			"name":       p.Name,
			"owner_id":   p.OwnerID,
			"calc_year":  p.CalcYear,
			"remark":     p.Remark,
			"version":    gorm.Expr("version + 1"),
			"updated_at": gorm.Expr("now()"),
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// ProjectDemote 把旧的在办项目转 historical（新项目落库前调用，同一事务内）。
func (r *Repo) ProjectDemote(ctx context.Context, tx *gorm.DB, mineID, id, userID int64) error {
	return r.pick(tx).WithContext(ctx).Exec(`
		UPDATE prj_project SET status = 'historical', updated_at = now(), updated_by = ?, version = version + 1
		 WHERE id = ? AND mine_id = ? AND status = 'active' AND deleted_at IS NULL`,
		userID, id, mineID).Error
}

// ProjectArchive 归档（全项目只读）。
func (r *Repo) ProjectArchive(ctx context.Context, tx *gorm.DB, mineID, id, userID int64) (bool, error) {
	res := r.pick(tx).WithContext(ctx).Exec(`
		UPDATE prj_project
		   SET status = 'archived', archive_at = now(), updated_at = now(), updated_by = ?, version = version + 1
		 WHERE id = ? AND mine_id = ? AND status <> 'archived' AND deleted_at IS NULL`,
		userID, id, mineID)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// ===== 坐标系 =====

// CRSList 坐标系列表。
func (r *Repo) CRSList(ctx context.Context, mineID int64) ([]CRS, error) {
	var out []CRS
	err := r.db.WithContext(ctx).
		Where("mine_id = ? AND deleted_at IS NULL", mineID).
		Order("version DESC, id DESC").Find(&out).Error
	return out, err
}

// CRSGet 取坐标系。
func (r *Repo) CRSGet(ctx context.Context, mineID, id int64) (*CRS, error) {
	var c CRS
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).First(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// CRSByCode 按编码取（用于"同编码视为同一坐标系的新版本"）。
func (r *Repo) CRSByCode(ctx context.Context, mineID int64, code string) (*CRS, error) {
	var c CRS
	err := r.db.WithContext(ctx).
		Where("mine_id = ? AND code = ? AND deleted_at IS NULL", mineID, code).
		Order("version DESC").First(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// CRSInsert 写坐标系。
func (r *Repo) CRSInsert(ctx context.Context, tx *gorm.DB, c *CRS) error {
	return r.pick(tx).WithContext(ctx).Create(c).Error
}

// CRSSetCurrent 置为矿山当前坐标系：先清同矿其它 current，再置本行 + 回写 sys_mine。
func (r *Repo) CRSSetCurrent(ctx context.Context, tx *gorm.DB, mineID, id, userID int64) error {
	db := r.pick(tx).WithContext(ctx)
	if err := db.Exec(`UPDATE prj_crs SET is_current = false, updated_at = now()
	                    WHERE mine_id = ? AND is_current AND deleted_at IS NULL`, mineID).Error; err != nil {
		return err
	}
	if err := db.Exec(`UPDATE prj_crs SET is_current = true, updated_at = now()
	                    WHERE id = ? AND mine_id = ?`, id, mineID).Error; err != nil {
		return err
	}
	return db.Exec(`UPDATE sys_mine SET current_crs_id = ?, updated_at = now(), updated_by = ?
	                 WHERE id = ? AND deleted_at IS NULL`, id, userID, mineID).Error
}

// ===== 高程基准 =====

// VdatumList 基准列表。
func (r *Repo) VdatumList(ctx context.Context, mineID int64) ([]Vdatum, error) {
	var out []Vdatum
	err := r.db.WithContext(ctx).
		Where("mine_id = ? AND deleted_at IS NULL", mineID).
		Order("is_current DESC, id").Find(&out).Error
	return out, err
}

// VdatumGet 取基准。
func (r *Repo) VdatumGet(ctx context.Context, mineID, id int64) (*Vdatum, error) {
	var v Vdatum
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).First(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// VdatumInsert 写基准。
func (r *Repo) VdatumInsert(ctx context.Context, tx *gorm.DB, v *Vdatum) error {
	return r.pick(tx).WithContext(ctx).Create(v).Error
}

// VdatumSetCurrent 置为当前基准并回写 sys_mine。
func (r *Repo) VdatumSetCurrent(ctx context.Context, tx *gorm.DB, mineID, id, userID int64) error {
	db := r.pick(tx).WithContext(ctx)
	var lockedID int64
	if err := db.Raw(`SELECT id FROM sys_mine WHERE id = ? AND deleted_at IS NULL FOR UPDATE`, mineID).Row().Scan(&lockedID); err != nil {
		return err
	}
	var target Vdatum
	err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("mine_id = ? AND id = ? AND deleted_at IS NULL", mineID, id).First(&target).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := db.Exec(`UPDATE prj_vdatum SET is_current = false, updated_at = now()
	                    WHERE mine_id = ? AND is_current AND deleted_at IS NULL`, mineID).Error; err != nil {
		return err
	}
	if err := db.Exec(`UPDATE prj_vdatum SET is_current = true, updated_at = now()
	                    WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`, id, mineID).Error; err != nil {
		return err
	}
	return db.Exec(`UPDATE sys_mine SET vdatum_id = ?, updated_at = now(), updated_by = ?
	                 WHERE id = ? AND deleted_at IS NULL`, id, userID, mineID).Error
}

// ===== 单位方案 =====

// UnitSchemeList 方案列表。
func (r *Repo) UnitSchemeList(ctx context.Context, mineID int64) ([]UnitScheme, error) {
	var out []UnitScheme
	err := r.db.WithContext(ctx).
		Where("mine_id = ? AND deleted_at IS NULL", mineID).
		Order("is_current DESC, id").Find(&out).Error
	return out, err
}

// UnitSchemeGet 取方案。
func (r *Repo) UnitSchemeGet(ctx context.Context, mineID, id int64) (*UnitScheme, error) {
	var u UnitScheme
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).First(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// UnitSchemeByCode 按编码取方案。
func (r *Repo) UnitSchemeByCode(ctx context.Context, mineID int64, code string) (*UnitScheme, error) {
	var u UnitScheme
	err := r.db.WithContext(ctx).
		Where("mine_id = ? AND code = ? AND deleted_at IS NULL", mineID, code).
		Order("version DESC").First(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// UnitSchemeInsert 写方案。
func (r *Repo) UnitSchemeInsert(ctx context.Context, tx *gorm.DB, u *UnitScheme) error {
	return r.pick(tx).WithContext(ctx).Create(u).Error
}

// UnitSchemeSetCurrent 置为当前方案并回写 sys_mine。
func (r *Repo) UnitSchemeSetCurrent(ctx context.Context, tx *gorm.DB, mineID, id, userID int64) error {
	db := r.pick(tx).WithContext(ctx)
	if err := db.Exec(`UPDATE prj_unit_scheme SET is_current = false, updated_at = now()
	                    WHERE mine_id = ? AND is_current AND deleted_at IS NULL`, mineID).Error; err != nil {
		return err
	}
	if err := db.Exec(`UPDATE prj_unit_scheme SET is_current = true, updated_at = now()
	                    WHERE id = ? AND mine_id = ?`, id, mineID).Error; err != nil {
		return err
	}
	return db.Exec(`UPDATE sys_mine SET unit_scheme_id = ?, updated_at = now(), updated_by = ?
	                 WHERE id = ? AND deleted_at IS NULL`, id, userID, mineID).Error
}

// UnitFactors 取该矿全部换算系数行（系数矩阵的唯一来源）。
func (r *Repo) UnitFactors(ctx context.Context, mineID int64) ([]UnitFactor, error) {
	var out []UnitFactor
	err := r.db.WithContext(ctx).
		Where("mine_id = ?", mineID).
		Order("grade_unit, ore_unit, metal_unit").Find(&out).Error
	return out, err
}

// ===== 图层 =====

// LayerList 图层字典（按专业 + 排序号）。
func (r *Repo) LayerList(ctx context.Context, mineID int64, discipline string) ([]Layer, error) {
	db := r.db.WithContext(ctx).Where("mine_id = ? AND deleted_at IS NULL", mineID)
	if discipline != "" {
		db = db.Where("discipline = ?", discipline)
	}
	var out []Layer
	err := db.Order("discipline, sort_no, id").Find(&out).Error
	return out, err
}

// LayerGet 取图层。
func (r *Repo) LayerGet(ctx context.Context, mineID, id int64) (*Layer, error) {
	var l Layer
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).First(&l).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

// LayerInsert 写图层。
func (r *Repo) LayerInsert(ctx context.Context, l *Layer) error {
	return r.db.WithContext(ctx).Create(l).Error
}

// LayerUpdate 改图层（颜色/线型/排序/专业/图例/启用）。
func (r *Repo) LayerUpdate(ctx context.Context, l *Layer) error {
	return r.db.WithContext(ctx).Model(&Layer{}).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", l.ID, l.MineID).
		Updates(map[string]any{
			"layer_name":  l.LayerName,
			"discipline":  l.Discipline,
			"color_rgb":   l.ColorRGB,
			"line_type":   l.LineType,
			"line_weight": l.LineWeight,
			"sort_no":     l.SortNo,
			"in_legend":   l.InLegend,
			"is_active":   l.IsActive,
			"version":     gorm.Expr("version + 1"),
			"updated_at":  gorm.Expr("now()"),
		}).Error
}

// LayerMapList 映射方案列表。
func (r *Repo) LayerMapList(ctx context.Context, mineID int64, code string) ([]LayerMap, error) {
	db := r.db.WithContext(ctx).Where("mine_id = ? AND deleted_at IS NULL", mineID)
	if code != "" {
		db = db.Where("code = ?", code)
	}
	var out []LayerMap
	err := db.Order("code, id").Find(&out).Error
	return out, err
}

// LayerMapInsert 写映射。
func (r *Repo) LayerMapInsert(ctx context.Context, m *LayerMap) error {
	return r.db.WithContext(ctx).Create(m).Error
}

// ===== 中段 =====

// LevelList 中段列表：**按标高数值排序**，不按代号字符串（F-A04 规则③）。
func (r *Repo) LevelList(ctx context.Context, mineID int64) ([]Level, error) {
	var out []Level
	err := r.db.WithContext(ctx).
		Where("mine_id = ? AND deleted_at IS NULL", mineID).
		Order("elevation DESC, sort_no, id").Find(&out).Error
	return out, err
}

// LevelInsert 写中段。
func (r *Repo) LevelInsert(ctx context.Context, l *Level) error {
	return r.db.WithContext(ctx).Create(l).Error
}

func (repo *Repo) updateConfig(ctx context.Context, target any, mineID, id int64, version int, fields map[string]any) (bool, error) {
	fields["version"] = gorm.Expr("version + 1")
	result := repo.db.WithContext(ctx).Model(target).Clauses(clause.Returning{}).
		Where("mine_id = ? AND id = ? AND version = ? AND deleted_at IS NULL", mineID, id, version).Updates(fields)
	return result.RowsAffected == 1, result.Error
}

// ===== 编号规则 =====

// CodeRuleList 规则列表。
func (r *Repo) CodeRuleList(ctx context.Context, mineID int64) ([]CodeRule, error) {
	var out []CodeRule
	err := r.db.WithContext(ctx).
		Where("mine_id = ? AND deleted_at IS NULL", mineID).
		Order("rule_type").Find(&out).Error
	return out, err
}

// CodeRuleGet 取规则。
func (r *Repo) CodeRuleGet(ctx context.Context, mineID, id int64) (*CodeRule, error) {
	var c CodeRule
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).First(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// CodeRuleByType 按类型取规则。
func (r *Repo) CodeRuleByType(ctx context.Context, mineID int64, ruleType string) (*CodeRule, error) {
	var c CodeRule
	err := r.db.WithContext(ctx).
		Where("mine_id = ? AND rule_type = ? AND deleted_at IS NULL", mineID, ruleType).First(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// CodeRuleInsert 建规则。
func (r *Repo) CodeRuleInsert(ctx context.Context, c *CodeRule) error {
	return r.db.WithContext(ctx).Create(c).Error
}

// CodeRuleUpdate 改规则。
func (r *Repo) CodeRuleUpdate(ctx context.Context, tx *gorm.DB, id, mineID int64, fields map[string]any) error {
	fields["updated_at"] = gorm.Expr("now()")
	fields["version"] = gorm.Expr("version + 1")
	return r.pick(tx).WithContext(ctx).Model(&CodeRule{}).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).
		Updates(fields).Error
}

// NextSeq 原子取号（ALG-26）：UPDATE … RETURNING，行锁保证并发下不重号。
//
// 为什么不用「SELECT current_seq 再 UPDATE」：两个并发请求会读到同一个水位，
// 双双 +1 得到同号，而业务表的唯一索引通常只约束业务编号、不约束水位，
// 等到 INSERT 撞车时已经很难回溯是谁拿了重号。
func (r *Repo) NextSeq(ctx context.Context, tx *gorm.DB, mineID int64, ruleType string) (int64, *CodeRule, error) {
	var row struct {
		CurrentSeq int64
		Template   string
		SeqWidth   int
		ResetScope string
	}
	err := r.pick(tx).WithContext(ctx).Raw(`
		UPDATE prj_code_rule
		   SET current_seq = current_seq + 1, updated_at = now(), version = version + 1
		 WHERE mine_id = ? AND rule_type = ? AND deleted_at IS NULL
		RETURNING current_seq, template, seq_width, reset_scope`,
		mineID, ruleType).Scan(&row).Error
	if err != nil {
		return 0, nil, err
	}
	if row.CurrentSeq == 0 {
		e := errs.New(errs.CodeCodeRuleBad, fmt.Sprintf(
			"该矿山尚未配置「%s」编号规则，请先在【图层与工程号】中创建规则", ruleType))
		e.Details = map[string]any{"mineId": mineID, "ruleType": ruleType}
		return 0, nil, e
	}
	return row.CurrentSeq, &CodeRule{
		MineID: mineID, RuleType: ruleType, Template: row.Template,
		SeqWidth: row.SeqWidth, CurrentSeq: row.CurrentSeq, ResetScope: row.ResetScope,
	}, nil
}
