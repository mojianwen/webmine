// report_repo.go 报表模板与导出记录的数据访问。
//
// 两个与别处不同的点：
//  1. **模板保存是 upsert（mine_id + code 唯一）**，不是"先查后插"——两个标签页同时
//     保存同一 code 时，先查后插会撞唯一索引并抛 23505（500），upsert 直接改。
//  2. **is_default 的互斥在事务里先清后设**。库里是部分唯一索引
//     （每矿每数据源最多一个默认），直接设会撞索引；不清旧的就换不了默认模板。
package output

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

const rptTemplateCols = `id, mine_id, code, name, data_source, file_id, mapping, summary_dims,
	header_fields, sheet_name, is_default, created_at, updated_at, created_by, version`

// builtinTemplate 内置模板定义。
//
// 为什么内置模板要带一份 mapping 而不是"运行时按字段字典生成"：
// 用户能改内置模板的列顺序与取舍（客户表样常常就是改出来的），
// 运行时生成会让"我改过了怎么又变回去"变成一个无法解释的现象。
// 字段字典升级时由迁移同步更新内置模板，这是可预期的。
type builtinTemplate struct {
	Code   string
	Name   string
	Source string
	Dims   []SummaryDimView
}

// builtinTemplates 开箱即用的四套。
//
// 设计 5.9 说 0009 种子会带"3 套标准报表模板元数据"，但 M6 之前报表没实现，
// 这四套一直没有落地。数量比设计多一套（质量表）的理由：内外检质量统计是
// 地质报告必附的表，而它不属于储量表，缺了它用户第一次打开 PG-70 会找不到模板。
var builtinTemplates = []builtinTemplate{
	{"STD-BLOCK", "块段法储量表（标准）", srcBlock, []SummaryDimView{
		{By: "level", Label: "中段"}, {By: "category", Label: "储量类别"},
	}},
	{"STD-SECTION", "断面法计算表（标准）", srcSection, nil},
	{"STD-QUALITY", "内外检质量统计表（标准）", srcQuality, []SummaryDimView{
		{By: "checkType", Label: "检查类型"},
	}},
	{"STD-QUANTITY", "验收工程量月报表（标准）", srcQuantity, []SummaryDimView{
		{By: "level", Label: "中段"},
	}},
}

// builtinHeaderFields 内置模板的表头字段落位。
//
// 内置版式的前四行是标题区（矿山名 / 报表名 / 口径行 / 表头行），
// 所以数据区从第 5 行开始——这与客户模板的 mapping 语义完全一致（D5 = 数据第一格）。
var builtinHeaderFields = map[string]string{
	"mineName":   "A1",
	"reportName": "A2",
	"crsName":    "A3",
	"versionTag": "F3",
	"date":       "H3",
	"footer":     "A99",
}

// EnsureDefaultTemplates 矿山没有报表模板时补四套内置模板。
//
// 与图框同理（见 EnsureDefaultFrames）：放迁移里只对新库生效，老矿永远没有模板。
func (r *Repo) EnsureDefaultTemplates(ctx context.Context, mineID int64) error {
	var n int64
	if err := r.db.WithContext(ctx).Raw(
		`SELECT count(*) FROM rpt_template WHERE mine_id = ? AND deleted_at IS NULL`, mineID).Scan(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, b := range builtinTemplates {
			ds := dataSourceByCode(b.Source)
			if ds == nil {
				continue
			}
			mapping, rowStart, err := defaultMapping(ds)
			if err != nil {
				return err
			}
			dims, _ := json.Marshal(b.Dims)
			headers, _ := json.Marshal(builtinHeaderFields)
			mappingJSON, _ := json.Marshal(mapping)
			if err := tx.Exec(`
				INSERT INTO rpt_template
					(mine_id, code, name, data_source, mapping, summary_dims, header_fields, is_default, created_by, version)
				VALUES (?, ?, ?, ?, ?::jsonb, ?::jsonb, ?::jsonb, true, 0, 1)
				ON CONFLICT (mine_id, code) WHERE deleted_at IS NULL DO NOTHING`,
				mineID, b.Code, b.Name, b.Source, string(mappingJSON), string(dims), string(headers)).Error; err != nil {
				return err
			}
			_ = rowStart
		}
		return nil
	})
}

// defaultMapping 按字段字典生成内置模板的列映射。
//
// 从 A 列起、第 5 行起：内置版式的第 1~4 行是标题区（矿山名 / 报表名 / 口径行 / 表头），
// 数据从第 5 行开始。客户模板习惯把 A~C 留给行号与备注，内置版式没有这些列，所以从 A 起。
func defaultMapping(ds *dataSourceDef) (map[string]string, int, error) {
	out := make(map[string]string, len(ds.Fields))
	startRow := 5
	for i, f := range ds.Fields {
		out[cellName(1+i, startRow)] = f.Key
	}
	return out, startRow, nil
}

// cellName (col, row) → "D5"。col 从 1 开始（A=1）。
func cellName(col, row int) string {
	if col <= 0 || row <= 0 {
		return ""
	}
	var b strings.Builder
	for col > 0 {
		col--
		b.WriteByte(byte('A' + col%26))
		col /= 26
	}
	name := b.String()
	// 上面的循环生成的是反序，倒过来。
	runes := []rune(name)
	for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
		runes[i], runes[j] = runes[j], runes[i]
	}
	return string(runes) + fmt.Sprint(row)
}

// ListTemplates 模板列表。
func (r *Repo) ListTemplates(ctx context.Context, mineID int64) ([]RptTemplate, error) {
	var out []RptTemplate
	err := r.db.WithContext(ctx).Raw(
		`SELECT `+rptTemplateCols+` FROM rpt_template
		 WHERE mine_id = ? AND deleted_at IS NULL
		 ORDER BY data_source, is_default DESC, id`, mineID).Scan(&out).Error
	return out, err
}

// GetTemplate 取一个模板。
func (r *Repo) GetTemplate(ctx context.Context, mineID, id int64) (*RptTemplate, error) {
	var out RptTemplate
	err := r.db.WithContext(ctx).Raw(
		`SELECT `+rptTemplateCols+` FROM rpt_template
		 WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`, id, mineID).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	if out.ID == 0 {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf("报表模板 #%d 不存在或不属于该矿山", id))
	}
	return &out, nil
}

// GetDefaultTemplate 取某数据源的默认模板。
func (r *Repo) GetDefaultTemplate(ctx context.Context, mineID int64, dataSource string) (*RptTemplate, error) {
	var out RptTemplate
	err := r.db.WithContext(ctx).Raw(
		`SELECT `+rptTemplateCols+` FROM rpt_template
		 WHERE mine_id = ? AND data_source = ? AND deleted_at IS NULL
		 ORDER BY is_default DESC, id LIMIT 1`, mineID, dataSource).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	if out.ID == 0 {
		return nil, nil
	}
	return &out, nil
}

// SaveTemplate 保存模板（新建或更新）。
func (r *Repo) SaveTemplate(ctx context.Context, mineID, userID int64, in TemplateInput, id int64) (*RptTemplate, error) {
	mappingJSON, err := json.Marshal(in.Mapping)
	if err != nil {
		return nil, errs.New(errs.CodeBadParam, "列映射不是合法的 JSON 对象："+err.Error())
	}
	dimsJSON, _ := json.Marshal(in.SummaryDims)
	headersJSON, _ := json.Marshal(in.HeaderFields)
	sheet := strings.TrimSpace(in.SheetName)

	var savedID int64
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 默认模板互斥：先把同数据源的其它默认清掉，否则部分唯一索引直接 23505。
		if in.IsDefault {
			if err := tx.Exec(
				`UPDATE rpt_template SET is_default = false
				 WHERE mine_id = ? AND data_source = ? AND is_default AND deleted_at IS NULL`,
				mineID, in.DataSource).Error; err != nil {
				return err
			}
		}
		if id > 0 {
			// 乐观锁：条件里用**调用方传上来的** version。
			res := tx.Exec(`
				UPDATE rpt_template
				   SET name = ?, data_source = ?, file_id = ?, mapping = ?::jsonb,
				       summary_dims = ?::jsonb, header_fields = ?::jsonb, sheet_name = NULLIF(?, ''),
				       is_default = ?, updated_at = now(), version = version + 1
				 WHERE id = ? AND mine_id = ? AND deleted_at IS NULL AND version = ?`,
				in.Name, in.DataSource, in.FileID, string(mappingJSON),
				string(dimsJSON), string(headersJSON), sheet,
				in.IsDefault, id, mineID, in.Version)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return errs.New(errs.CodeStateConflict,
					"该模板已被他人修改，请刷新后重试（乐观锁版本不一致）")
			}
			savedID = id
			return nil
		}
		return tx.Raw(`
			INSERT INTO rpt_template
				(mine_id, code, name, data_source, file_id, mapping, summary_dims, header_fields,
				 sheet_name, is_default, created_by, version)
			VALUES (?, ?, ?, ?, ?, ?::jsonb, ?::jsonb, ?::jsonb, NULLIF(?, ''), ?, ?, 1)
			RETURNING id`,
			mineID, in.Code, in.Name, in.DataSource, in.FileID, string(mappingJSON),
			string(dimsJSON), string(headersJSON), sheet, in.IsDefault, userID).Scan(&savedID).Error
	})
	if err != nil {
		// 23505 里唯一可能撞的是 (mine_id, code)（默认互斥已在事务里清掉）。
		if isUniqueViolation(err) {
			return nil, errs.New(errs.CodeBadParam,
				fmt.Sprintf("模板编码「%s」已被占用，请换一个", in.Code))
		}
		return nil, err
	}
	return r.GetTemplate(ctx, mineID, savedID)
}

// DeleteTemplate 停用模板（软删除）。
func (r *Repo) DeleteTemplate(ctx context.Context, mineID, id int64) error {
	res := r.db.WithContext(ctx).Exec(
		`UPDATE rpt_template SET deleted_at = now(), is_default = false
		 WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`, id, mineID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errs.New(errs.CodeBadParam, fmt.Sprintf("报表模板 #%d 不存在或已删除", id))
	}
	return nil
}

// ===== 导出记录 =====

// CreateExport 预建导出记录（拿 exportId 回给前端）。
//
// 为什么在任务开始前就建一行：前端要立刻拿到 exportId 去轮询/回显；
// 任务失败时这行留着 status 靠 file_id 为空体现，也是"这次导出尝试过"的痕迹。
func (r *Repo) CreateExport(ctx context.Context, mineID, userID int64, e RptExport) (int64, error) {
	snap := e.VersionSnapshot
	if len(snap) == 0 {
		snap = []byte(`{}`)
	}
	var id int64
	err := r.db.WithContext(ctx).Raw(`
		INSERT INTO rpt_export
			(mine_id, project_id, template_id, reserve_version_id, data_source,
			 with_watermark, footer_text, version_snapshot, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?::jsonb, ?)
		RETURNING id`,
		mineID, e.ProjectID, e.TemplateID, e.ReserveVersionID, e.DataSource,
		e.WithWatermark, e.FooterText, string(snap), userID).Scan(&id).Error
	return id, err
}

// SetExportFile 回填产物文件。
func (r *Repo) SetExportFile(ctx context.Context, exportID, fileID int64) error {
	return r.db.WithContext(ctx).Exec(
		`UPDATE rpt_export SET file_id = ? WHERE id = ?`, fileID, exportID).Error
}

// GetExport 取导出记录。
func (r *Repo) GetExport(ctx context.Context, mineID, id int64) (*RptExport, error) {
	var out RptExport
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, mine_id, project_id, template_id, reserve_version_id, data_source,
		       file_id, with_watermark, footer_text, version_snapshot, created_at, created_by
		FROM rpt_export WHERE id = ? AND mine_id = ?`, id, mineID).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	if out.ID == 0 {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf("导出记录 #%d 不存在或不属于该矿山", id))
	}
	return &out, nil
}

// ListExports 最近导出记录（PG-71 的"最近导出"）。
func (r *Repo) ListExports(ctx context.Context, mineID int64, limit int) ([]RptExport, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	var out []RptExport
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, mine_id, project_id, template_id, reserve_version_id, data_source,
		       file_id, with_watermark, footer_text, version_snapshot, created_at, created_by
		FROM rpt_export WHERE mine_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`,
		mineID, limit).Scan(&out).Error
	return out, err
}

// ===== 版本与口径 =====

// ReserveVersionBrief 储量成果版本的摘要（水印判定与版本快照都要它）。
type ReserveVersionBrief struct {
	ID           int64      `gorm:"column:id"`
	Code         string     `gorm:"column:code"`
	Name         string     `gorm:"column:name"`
	VersionNo    int        `gorm:"column:version_no"`
	Status       string     `gorm:"column:status"`
	CalcMethod   string     `gorm:"column:calc_method"`
	BlockChain   *int64     `gorm:"column:block_chain_id"`
	SectionChain *int64     `gorm:"column:section_chain_id"`
	ApprovedAt   *time.Time `gorm:"column:approved_at"`
	PublishedAt  *time.Time `gorm:"column:published_at"`
	ProjectID    int64      `gorm:"column:project_id"`
}

// GetReserveVersion 取成果版本摘要。
func (r *Repo) GetReserveVersion(ctx context.Context, mineID, id int64) (*ReserveVersionBrief, error) {
	var out ReserveVersionBrief
	err := r.db.WithContext(ctx).Raw(`
		SELECT id, code, name, version_no, status, calc_method, block_chain_id, section_chain_id,
		       approved_at, published_at, project_id
		FROM res_reserve_version WHERE id = ? AND mine_id = ?`, id, mineID).Scan(&out).Error
	if err != nil {
		return nil, err
	}
	if out.ID == 0 {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf("储量成果版本 #%d 不存在或不属于该矿山", id))
	}
	return &out, nil
}

// UnitFooter 取矿山单位方案的页脚口径原文与换算参数。
//
// 设计 BR-23 / 本模块铁律：页脚文本只能由 units.FooterText 生成，
// 报表不许自己拼。这里把"单位 + 系数 + 系数表版本"取出来交给服务层拼。
type UnitFooter struct {
	GradeUnit    string  `gorm:"column:grade_unit"`
	OreUnit      string  `gorm:"column:ore_unit"`
	MetalUnit    string  `gorm:"column:metal_unit"`
	Factor       float64 `gorm:"column:factor"`
	TableVersion int     `gorm:"column:table_version"`
	IsOverride   bool    `gorm:"column:is_override"`
	OverrideNote string  `gorm:"column:override_note"`
}

// GetUnitFooter 取矿山单位方案的换算参数（页脚口径用）。
//
// 注意：prj_unit_factor 按 mine_id 直接挂，**没有 scheme_id，也没有 element 列**
// （多元素矿山会有多行：Au 用 g/t、Cu 用 %）。这里取 id 最小的那一行，
// 即"最早建立的那套系数"。局限写在明处：多元素矿山的报表页脚显示的是主元素那套，
// 页脚同时带出"系数表 vN"，用户能据此判断口径对不对——这比静默拼一个可能不对的页脚强。
func (r *Repo) GetUnitFooter(ctx context.Context, mineID int64) (*UnitFooter, error) {
	var out UnitFooter
	err := r.db.WithContext(ctx).Raw(`
		SELECT grade_unit, ore_unit, metal_unit, factor, table_version,
		       is_override, COALESCE(override_note, '') AS override_note
		FROM prj_unit_factor WHERE mine_id = ? ORDER BY id LIMIT 1`, mineID).Scan(&out).Error
	return &out, err
}

// isUniqueViolation 判断唯一索引冲突（SQLSTATE 23505）。
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "23505") || strings.Contains(msg, "duplicate key")
}
