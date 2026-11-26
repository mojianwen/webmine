// frame_repo.go 图框模板与图纸记录的数据访问。
//
// 与 M1~M5 同构：Repo 只做 SQL，业务判定在 service。几何/JSONB 一律显式转换
// （?::jsonb / ST_AsText），不依赖驱动对列类型的推断——踩过的坑见 survey/model.go 文件头。
package output

import (
	"context"
	"encoding/json"
	"fmt"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// Repo 出图模块的数据访问。
type Repo struct {
	db *gorm.DB
}

// NewRepo 建仓储。
func NewRepo(db *gorm.DB) *Repo { return &Repo{db: db} }

// DB 暴露底层连接（测试与任务层需要开事务）。
func (r *Repo) DB() *gorm.DB { return r.db }

// ===== 图框模板 =====

const frameCols = `id, mine_id, code, name, paper_size, scale_denom, file_id,
	frame_config, title_block, is_default, created_at, version`

// EnsureDefaultFrames 矿山没有图框模板时补一套标准图框。
//
// 为什么不是迁移里 INSERT 一批：迁移只跑一次，之后新建的矿山就一条图框都没有，
// 用户打开 PG-65 看到一个空下拉框，会以为功能没做完。放在"读图框"这条路上做，
// 新矿老矿一视同仁，且靠 (mine_id, code) 唯一索引天然幂等。
//
// 为什么不给图框配 title_block：空 title_block 表示"用默认九宫格版式"
// （见 sheet.go defaultTitleAnchors）。给坐标反而把版式写死在库里，
// 现场想改版式就得改数据。
func (r *Repo) EnsureDefaultFrames(ctx context.Context, mineID int64) error {
	var n int64
	if err := r.db.WithContext(ctx).Raw(
		`SELECT count(*) FROM drw_frame WHERE mine_id = ? AND deleted_at IS NULL`, mineID).Scan(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	type seed struct {
		code, name, paper string
		scale             int
		def               bool
	}
	seeds := []seed{
		{"A1-2000", "A1 标准图框 1:2000", "A1", 2000, true},
		{"A0-5000", "A0 图框 1:5000", "A0", 5000, false},
		{"A3-1000", "A3 图框 1:1000", "A3", 1000, false},
	}
	for _, s := range seeds {
		if err := r.db.WithContext(ctx).Exec(`
			INSERT INTO drw_frame (mine_id, code, name, paper_size, scale_denom, frame_config, is_default)
			VALUES (?, ?, ?, ?, ?, '{"margin":25,"coordNetSpacing":100}'::jsonb, ?)
			ON CONFLICT (mine_id, code) WHERE deleted_at IS NULL DO NOTHING`,
			mineID, s.code, s.name, s.paper, s.scale, s.def).Error; err != nil {
			return err
		}
	}
	return nil
}

// ListFrames 图框列表（API-147）。
func (r *Repo) ListFrames(ctx context.Context, mineID int64) ([]Frame, error) {
	out := make([]Frame, 0, 8)
	err := r.db.WithContext(ctx).Raw(`
		SELECT `+frameCols+`
		FROM drw_frame WHERE mine_id = ? AND deleted_at IS NULL
		ORDER BY is_default DESC, code`, mineID).Scan(&out).Error
	return out, err
}

// GetFrame 取一个图框。不存在时报"不属于本矿山"，不暴露存在性。
func (r *Repo) GetFrame(ctx context.Context, mineID, id int64) (*Frame, error) {
	var f Frame
	err := r.db.WithContext(ctx).Raw(`
		SELECT `+frameCols+`
		FROM drw_frame WHERE mine_id = ? AND id = ? AND deleted_at IS NULL`, mineID, id).Scan(&f).Error
	if err != nil {
		return nil, err
	}
	if f.ID == 0 {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"图框模板 %d 不存在或不属于本矿山；请到 PG-65 重新选择", id))
	}
	return &f, nil
}

// FrameInput 新建图框（API-148）。
//
// FileID 可空：不带 DXF 底图的图框照样能出图（图框由程序按图幅画），
// 底图只是让"院里的标准图框"能原样带过来。
type FrameInput struct {
	Code        string         `json:"code"`
	Name        string         `json:"name"`
	PaperSize   string         `json:"paperSize"`
	ScaleDenom  int            `json:"scaleDenom"`
	FileID      *int64         `json:"fileId"`
	FrameConfig map[string]any `json:"frameConfig"`
	TitleBlock  map[string]any `json:"titleBlock"`
	IsDefault   bool           `json:"isDefault"`
}

// CreateFrame 新建图框模板，返回落库后的视图。
func (r *Repo) CreateFrame(ctx context.Context, mineID, userID int64, in FrameInput) (*Frame, error) {
	cfg, _ := json.Marshal(in.FrameConfig)
	if len(cfg) == 0 || string(cfg) == "null" {
		cfg = []byte(`{}`)
	}
	tb, _ := json.Marshal(in.TitleBlock)
	if len(tb) == 0 || string(tb) == "null" {
		tb = []byte(`{}`)
	}

	var id int64
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 每矿只有一个默认图框（uq_drw_frame_default）。设新默认前先摘旧的，
		// 否则第二次"设为默认"直接撞唯一索引，报错信息里只有索引名。
		if in.IsDefault {
			if err := tx.Exec(`UPDATE drw_frame SET is_default = false
				WHERE mine_id = ? AND is_default AND deleted_at IS NULL`, mineID).Error; err != nil {
				return err
			}
		}
		row := tx.Raw(`
			INSERT INTO drw_frame (mine_id, code, name, paper_size, scale_denom, file_id,
				frame_config, title_block, is_default, created_by)
			VALUES (?, ?, ?, ?, ?, ?, ?::jsonb, ?::jsonb, ?, ?)
			ON CONFLICT (mine_id, code) WHERE deleted_at IS NULL DO NOTHING
			RETURNING id`,
			mineID, in.Code, in.Name, in.PaperSize, in.ScaleDenom, in.FileID,
			string(cfg), string(tb), in.IsDefault, userID).Row()
		if e := row.Scan(&id); e != nil {
			if e == gorm.ErrRecordNotFound || e.Error() == "no rows in result set" {
				return errs.New(errs.CodeBadParam, fmt.Sprintf(
					"图框编码 %q 已存在：同一矿山的图框编码必须唯一，请换一个", in.Code))
			}
			return e
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return r.GetFrame(ctx, mineID, id)
}

// ===== 图纸记录 =====

const drawingCols = `id, mine_id, project_id, frame_id, layer_map_id, code, name, level_id,
	elements, params, file_id, entity_stats, status, duration_ms, generated_at,
	created_at, created_by, version`

// InsertDraft 落一条 draft 图纸，返回 id。
func (r *Repo) InsertDraft(ctx context.Context, mineID, userID int64, d *Drawing) (int64, error) {
	var id int64
	err := r.db.WithContext(ctx).Raw(`
		INSERT INTO drw_drawing (mine_id, project_id, frame_id, layer_map_id, code, name,
			level_id, elements, params, entity_stats, status, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?::jsonb, ?::jsonb, ?::jsonb, 'draft', ?)
		RETURNING id`,
		mineID, d.ProjectID, d.FrameID, d.LayerMapID, d.Code, d.Name, d.LevelID,
		string(d.Elements), string(d.Params), string(d.EntityStats), userID).Row().Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

// GetDrawing 取一张图纸。
func (r *Repo) GetDrawing(ctx context.Context, mineID, id int64) (*Drawing, error) {
	var d Drawing
	if err := r.db.WithContext(ctx).Raw(`
		SELECT `+drawingCols+`
		FROM drw_drawing WHERE mine_id = ? AND id = ? AND deleted_at IS NULL`, mineID, id).Scan(&d).Error; err != nil {
		return nil, err
	}
	if d.ID == 0 {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"图纸 %d 不存在或不属于本矿山", id))
	}
	return &d, nil
}

// ListDrawings 最近图纸（PG-66 打开时给"接着看上次那张"）。
func (r *Repo) ListDrawings(ctx context.Context, mineID int64, limit int) ([]Drawing, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	out := make([]Drawing, 0, limit)
	err := r.db.WithContext(ctx).Raw(`
		SELECT `+drawingCols+`
		FROM drw_drawing WHERE mine_id = ? AND deleted_at IS NULL
		ORDER BY created_at DESC, id DESC LIMIT ?`, mineID, limit).Scan(&out).Error
	return out, err
}

// ClaimForExport 把图纸推进到 generating，返回是否抢到。
//
// 用"UPDATE ... AND status = ?"而不是先查后改：并发守卫必须在 UPDATE 的条件里，
// 否则两个标签页同时点导出，两次都会认为自己是第一个，最后一份 DXF 被另一份覆盖
// （文件内容不同、file_id 只有一个），现场表现为"导出的图不是我配的"。
//
// allowReady=true 表示允许覆盖已生成的图（请求里的 overwrite）。
func (r *Repo) ClaimForExport(ctx context.Context, mineID, id int64, allowReady bool) (bool, string, error) {
	var curStatus string
	// 用 Row().Scan 而不是 Scan(&string)：后者走 gorm 的反射映射，
	// 单列进 *string 时行为随版本变（有时静默给空串），而空串会让这里判成"图纸不存在"。
	row := r.db.WithContext(ctx).Raw(
		`SELECT status FROM drw_drawing WHERE mine_id = ? AND id = ? AND deleted_at IS NULL`,
		mineID, id).Row()
	if err := row.Scan(&curStatus); err != nil {
		if err == gorm.ErrRecordNotFound {
			return false, "", errs.New(errs.CodeBadParam, fmt.Sprintf("图纸 %d 不存在或不属于本矿山", id))
		}
		return false, "", err
	}
	if curStatus == "generating" {
		return false, curStatus, errs.New(errs.CodeStateConflict,
			"这张图正在生成中：请等当前任务结束（或到任务中心取消）再导出")
	}
	if curStatus == "ready" && !allowReady {
		return false, curStatus, errs.New(errs.CodeStateConflict,
			"同名图已生成过：如需重出请勾选「覆盖已有图纸」，否则先改图名另存")
	}
	res := r.db.WithContext(ctx).Exec(`
		UPDATE drw_drawing SET status = 'generating', version = version + 1
		WHERE mine_id = ? AND id = ? AND status = ? AND deleted_at IS NULL`,
		mineID, id, curStatus)
	if res.Error != nil {
		return false, curStatus, res.Error
	}
	if res.RowsAffected == 0 {
		return false, curStatus, errs.New(errs.CodeStateConflict,
			"图纸状态已被他人改变（可能另一个窗口刚点了导出）：请刷新后重试")
	}
	return true, curStatus, nil
}

// 注意：drw_drawing 表**没有 updated_at 列**（0007 建表时就没有，与其它表不一致）。
// 所有 UPDATE 都不要写它——写了就是 42703「字段不存在」，而且这条 SQL 在 psql 里
// 手工跑也不会通过，只有真跑一次导出才会暴露（本模块集成测试就是这么抓到的）。

// MarkReady 生成成功：状态、产物、统计、耗时一条 UPDATE 落。
func (r *Repo) MarkReady(ctx context.Context, mineID, id, fileID int64, stats []byte, durationMS int) error {
	return r.db.WithContext(ctx).Exec(`
		UPDATE drw_drawing SET status = 'ready', file_id = ?, entity_stats = ?::jsonb,
			duration_ms = ?, generated_at = now(), version = version + 1
		WHERE mine_id = ? AND id = ? AND status = 'generating' AND deleted_at IS NULL`,
		fileID, string(stats), durationMS, mineID, id).Error
}

// MarkFailed 生成失败：状态与耗时落库，file_id 保持原样（不清空：
// 上一次成功生成的图还在，清掉会让用户连旧图也拿不到）。
func (r *Repo) MarkFailed(ctx context.Context, mineID, id int64, durationMS int) error {
	return r.db.WithContext(ctx).Exec(`
		UPDATE drw_drawing SET status = 'failed', duration_ms = ?, version = version + 1
		WHERE mine_id = ? AND id = ? AND status = 'generating' AND deleted_at IS NULL`,
		durationMS, mineID, id).Error
}
