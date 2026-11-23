// repo.go 地质数据模块的数据访问层。
//
// 约定（与 platform/repo.go、project/repo.go 一致）：
//   - 所有方法必须显式带 mine_id 条件，禁止裸查业务表（设计 10.4.4）；
//   - 软删除表统一加 deleted_at IS NULL，不依赖 gorm 的软删插件（迁移是唯一事实来源）；
//   - 需要与业务数据同事务的方法额外收 tx 参数（nil 表示用默认连接）。
package geo

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// ErrNotFound 记录不存在（或不属于该矿山——不区分，避免探测其他矿山的 ID）。
var ErrNotFound = errors.New("geo: 记录不存在")

// isUniqueViolation 判断 PostgreSQL 唯一键冲突（SQLSTATE 23505）。
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "23505") || strings.Contains(s, "duplicate key value")
}

// isExclusionViolation 判断 PostgreSQL 排他约束冲突（SQLSTATE 23P01）。
//
// 样品区间重叠、岩性分层重叠都靠 EXCLUDE USING gist 强制，报的是 23P01 而不是 23505；
// 只用 isUniqueViolation 判断会让「区间重叠」被当成未知数据库错误抛出 500。
func isExclusionViolation(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "23P01") || strings.Contains(s, "conflicting key value violates exclusion constraint")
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

// ===== 数据集（F-B01）=====

// DatasetList 数据集列表（按矿山隔离）。
func (r *Repo) DatasetList(ctx context.Context, mineID int64) ([]Dataset, error) {
	var out []Dataset
	err := r.db.WithContext(ctx).
		Where("mine_id = ? AND deleted_at IS NULL", mineID).
		Order("id DESC").Find(&out).Error
	return out, err
}

// DatasetGet 取单个数据集。
func (r *Repo) DatasetGet(ctx context.Context, mineID, id int64) (*Dataset, error) {
	var d Dataset
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).First(&d).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// DatasetInsert 建数据集（F-B01：一矿一钻孔库）。
func (r *Repo) DatasetInsert(ctx context.Context, d *Dataset) error {
	return r.db.WithContext(ctx).Create(d).Error
}

// ===== 钻孔孔口（F-B02）=====

// HoleQuery 钻孔列表筛选。
type HoleQuery struct {
	DatasetID int64
	Keyword   string
	Page      int
	Size      int
}

// HoleList 钻孔分页列表（PG-20 钻孔库总览）。
func (r *Repo) HoleList(ctx context.Context, mineID int64, q HoleQuery) ([]Hole, int64, error) {
	db := r.db.WithContext(ctx).Model(&Hole{}).
		Where("mine_id = ? AND deleted_at IS NULL", mineID)
	if q.DatasetID > 0 {
		db = db.Where("dataset_id = ?", q.DatasetID)
	}
	if kw := strings.TrimSpace(q.Keyword); kw != "" {
		db = db.Where("hole_no ILIKE ?", "%"+kw+"%")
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
	var out []Hole
	err := db.Order("hole_no ASC").
		Offset((q.Page - 1) * q.Size).Limit(q.Size).Find(&out).Error
	return out, total, err
}

// HoleGet 取单孔。
func (r *Repo) HoleGet(ctx context.Context, mineID, id int64) (*Hole, error) {
	var h Hole
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).First(&h).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &h, nil
}

// HoleByNo 按孔号取孔（矿内唯一）。
func (r *Repo) HoleByNo(ctx context.Context, mineID int64, holeNo string) (*Hole, error) {
	var h Hole
	err := r.db.WithContext(ctx).
		Where("mine_id = ? AND hole_no = ? AND deleted_at IS NULL", mineID, holeNo).First(&h).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &h, nil
}

// HoleInsert 建孔（含孔口坐标，collar 由 geom.PointZ 自动序列化为 EWKB）。
func (r *Repo) HoleInsert(ctx context.Context, tx *gorm.DB, h *Hole) error {
	return r.pick(tx).WithContext(ctx).Create(h).Error
}

// HoleUpdateFields 乐观锁更新孔口字段。
func (r *Repo) HoleUpdateFields(ctx context.Context, h *Hole, expectVersion int) (bool, error) {
	res := r.db.WithContext(ctx).Model(&Hole{}).
		Where("id = ? AND mine_id = ? AND version = ? AND deleted_at IS NULL",
			h.ID, h.MineID, expectVersion).
		Updates(map[string]any{
			"hole_type":         h.HoleType,
			"collar":            h.Collar,
			"depth_max":         h.DepthMax,
			"azimuth":           h.Azimuth,
			"dip":               h.Dip,
			"trajectory_method": h.TrajectoryMethod,
			"drilled_at":        h.DrilledAt,
			"final_lith_code":   h.FinalLithCode,
			"level_id":          h.LevelID,
			"is_out_of_range":   h.IsOutOfRange,
			"out_of_range_note": h.OutOfRangeNote,
			"version":           gorm.Expr("version + 1"),
			"updated_at":        gorm.Expr("now()"),
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// HoleSetOpeningAngles 用测斜首点回填开孔方位/倾角与孔别。
//
// 为什么需要：现场「定位表」通常只有坐标、孔深与轨迹类型，没有开孔方位/倾角，
// 这两个值只在测斜表的 depth=0 行里。不回填的话孔别会被推断成直孔，
// 后续孔迹推算与样品空间定位都会偏，而且从页面上完全看不出来。
func (r *Repo) HoleSetOpeningAngles(ctx context.Context, tx *gorm.DB, id int64, azimuth, dip float64, holeType string) error {
	return r.pick(tx).WithContext(ctx).Model(&Hole{}).Where("id = ?", id).
		Updates(map[string]any{
			"azimuth":    azimuth,
			"dip":        dip,
			"hole_type":  holeType,
			"updated_at": gorm.Expr("now()"),
		}).Error
}

// HoleDelete 软删除孔（级联删测斜/样品由数据库 ON DELETE CASCADE 处理）。
func (r *Repo) HoleDelete(ctx context.Context, mineID, id int64) error {
	return r.db.WithContext(ctx).
		Model(&Hole{}).Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).
		Update("deleted_at", gorm.Expr("now()")).Error
}

// ===== 测斜（F-B03）=====

// SurveysByHole 取孔的测斜序列（按深度升序）。
func (r *Repo) SurveysByHole(ctx context.Context, holeID int64) ([]HoleSurvey, error) {
	var out []HoleSurvey
	err := r.db.WithContext(ctx).
		Where("hole_id = ?", holeID).
		Order("depth ASC").Find(&out).Error
	return out, err
}

// SurveysReplace 覆盖写测斜（先删后插，同事务）。
func (r *Repo) SurveysReplace(ctx context.Context, tx *gorm.DB, holeID int64, surveys []HoleSurvey) error {
	db := r.pick(tx)
	if err := db.WithContext(ctx).Where("hole_id = ?", holeID).Delete(&HoleSurvey{}).Error; err != nil {
		return err
	}
	if len(surveys) == 0 {
		return nil
	}
	return db.WithContext(ctx).Create(&surveys).Error
}

// SurveysInsertIgnore 批量插测斜，同 (hole_id, depth) 已存在则跳过（幂等）。
//
// 用于推算补斜：必须是"只插不改"——同深度上已有实测点时，实测优先，
// 任何"先删后插"的写法都会把实测点换成推算点。
func (r *Repo) SurveysInsertIgnore(ctx context.Context, tx *gorm.DB, surveys []HoleSurvey) (int64, error) {
	if len(surveys) == 0 {
		return 0, nil
	}
	res := r.pick(tx).WithContext(ctx).
		Clauses(clause.OnConflict{DoNothing: true}).
		Create(&surveys)
	return res.RowsAffected, res.Error
}

// HolesByDataset 取数据集全部有效孔（含孔口角度与孔深，推算补斜的输入）。
func (r *Repo) HolesByDataset(ctx context.Context, mineID, datasetID int64) ([]Hole, error) {
	var out []Hole
	err := r.db.WithContext(ctx).
		Where("mine_id = ? AND dataset_id = ? AND deleted_at IS NULL", mineID, datasetID).
		Order("hole_no ASC").Find(&out).Error
	return out, err
}

// SurveysByDataset 按孔分组取数据集全部测斜点（含来源），一次查完避免 N+1。
func (r *Repo) SurveysByDataset(ctx context.Context, mineID, datasetID int64) (map[int64][]HoleSurvey, error) {
	var rows []HoleSurvey
	err := r.db.WithContext(ctx).
		Table("geo_hole_survey sv").
		Select("sv.*").
		Joins("JOIN geo_hole h ON h.id = sv.hole_id AND h.deleted_at IS NULL").
		Where("sv.mine_id = ? AND h.dataset_id = ?", mineID, datasetID).
		Order("sv.hole_id ASC, sv.depth ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[int64][]HoleSurvey, len(rows))
	for _, r := range rows {
		out[r.HoleID] = append(out[r.HoleID], r)
	}
	return out, nil
}

// ===== 样品（F-B04）=====

// SamplesByHole 取孔的样品序列（按深度升序）。
func (r *Repo) SamplesByHole(ctx context.Context, holeID int64) ([]Sample, error) {
	var out []Sample
	err := r.db.WithContext(ctx).
		Where("hole_id = ? AND deleted_at IS NULL", holeID).
		Order("depth_from ASC").Find(&out).Error
	return out, err
}

// SampleInsert 插样品。
func (r *Repo) SampleInsert(ctx context.Context, tx *gorm.DB, s *Sample) error {
	return r.pick(tx).WithContext(ctx).Create(s).Error
}

// SampleByNo 按样品号取样品（矿内唯一）。
//
// 内外检表、体重表都是拿「样品号」引用样品的，而 geo_sample_check.sample_id 是
// NOT NULL 外键——没有这个方法，这两类表就只能靠样品 ID 导入，现场根本给不出。
func (r *Repo) SampleByNo(ctx context.Context, mineID int64, sampleNo string) (*Sample, error) {
	var s Sample
	err := r.db.WithContext(ctx).
		Where("mine_id = ? AND sample_no = ? AND deleted_at IS NULL", mineID, sampleNo).
		First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// GradeInsert 插样品品位（一元素一行）。
func (r *Repo) GradeInsert(ctx context.Context, tx *gorm.DB, g *SampleGrade) error {
	return r.pick(tx).WithContext(ctx).Create(g).Error
}

// DensityInsert 插体重记录。
func (r *Repo) DensityInsert(ctx context.Context, tx *gorm.DB, d *SampleDensity) error {
	return r.pick(tx).WithContext(ctx).Create(d).Error
}

// CheckInsert 插内外检记录。
func (r *Repo) CheckInsert(ctx context.Context, tx *gorm.DB, c *SampleCheck) error {
	return r.pick(tx).WithContext(ctx).Create(c).Error
}

// GradeBySample 取某样品的全部品位行。
func (r *Repo) GradeBySample(ctx context.Context, sampleID int64) ([]SampleGrade, error) {
	var out []SampleGrade
	err := r.db.WithContext(ctx).Where("sample_id = ?", sampleID).Find(&out).Error
	return out, err
}

// DensityBySample 取某样品的体重记录。
func (r *Repo) DensityBySample(ctx context.Context, sampleID int64) ([]SampleDensity, error) {
	var out []SampleDensity
	err := r.db.WithContext(ctx).Where("sample_id = ?", sampleID).Find(&out).Error
	return out, err
}

// ===== 岩性分层（表 43）=====

// LithologyByHole 取孔的岩性分层（按起始深度升序）。
func (r *Repo) LithologyByHole(ctx context.Context, holeID int64) ([]LithologyInterval, error) {
	var out []LithologyInterval
	err := r.db.WithContext(ctx).
		Where("hole_id = ?", holeID).
		Order("depth_from ASC").Find(&out).Error
	return out, err
}

// LithologyReplace 覆盖写某孔的岩性分层（先删后插，同事务）。
//
// 与测斜同口径：岩性柱是一个孔的「整列数据」，导入语义是替换而不是追加，
// 否则同一份文件重导第二次就会撞排他约束 ex_geo_lith_overlap。
func (r *Repo) LithologyReplace(ctx context.Context, tx *gorm.DB, holeID int64, rows []LithologyInterval) error {
	db := r.pick(tx)
	if err := db.WithContext(ctx).Where("hole_id = ?", holeID).Delete(&LithologyInterval{}).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	return db.WithContext(ctx).CreateInBatches(&rows, 200).Error
}

// ===== 岩性代号补全（数据清理，非导入）=====

// LithologyByDataset 取整个数据集的分层（按孔 + 起始深度升序）。
//
// 回填一次读全量，避免「每孔一次查询」的 N+1；625 样品 × 42 孔这种量级
// 全量拉回来只在几百 KB。
func (r *Repo) LithologyByDataset(ctx context.Context, datasetID int64) ([]LithologyInterval, error) {
	var out []LithologyInterval
	err := r.db.WithContext(ctx).
		Where("dataset_id = ?", datasetID).
		Order("hole_id ASC, depth_from ASC").Find(&out).Error
	return out, err
}

// SamplesForLithFill 取数据集内全部有效样品的回填所需字段。
//
// 不按"缺代号"过滤：报告要如实说出「已有代号 N 条、本次不覆盖」，
// 只查空值会让这个数字永远为 0，用户就分不清"没有要补的"和"跳过了"。
func (r *Repo) SamplesForLithFill(ctx context.Context, datasetID int64) ([]Sample, error) {
	var out []Sample
	err := r.db.WithContext(ctx).
		Select("id", "hole_id", "sample_no", "depth_from", "depth_to", "lith_code").
		Where("dataset_id = ? AND deleted_at IS NULL", datasetID).
		Order("hole_id ASC, depth_from ASC").Find(&out).Error
	return out, err
}

// HoleNosByDataset 孔 id → 孔号（回填明细要给人看孔号，不是 id）。
func (r *Repo) HoleNosByDataset(ctx context.Context, datasetID int64) (map[int64]string, error) {
	var rows []Hole
	if err := r.db.WithContext(ctx).
		Select("id", "hole_no").
		Where("dataset_id = ? AND deleted_at IS NULL", datasetID).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int64]string, len(rows))
	for _, h := range rows {
		out[h.ID] = h.HoleNo
	}
	return out, nil
}

// LithFillIntervalCodes 按代号批量补分层代号，返回实际影响行数。
//
// overwrite=false 时只补空值——这是幂等的关键：重复执行第二次影响 0 行，
// 不会把人工改过的代号冲掉。
func (r *Repo) LithFillIntervalCodes(ctx context.Context, tx *gorm.DB, byCode map[string][]int64, overwrite bool) (int64, error) {
	db := r.pick(tx).WithContext(ctx)
	now := time.Now()
	var total int64
	for code, ids := range byCode {
		if len(ids) == 0 {
			continue
		}
		q := db.Model(&LithologyInterval{}).Where("id IN ?", ids)
		if !overwrite {
			q = q.Where("lith_code IS NULL OR lith_code = ''")
		}
		res := q.Updates(map[string]any{"lith_code": code, "updated_at": now})
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
	}
	return total, nil
}

// LithFillSampleCodes 按代号批量补样品岩性，返回实际影响行数（幂等口径同上）。
func (r *Repo) LithFillSampleCodes(ctx context.Context, tx *gorm.DB, byCode map[string][]int64, overwrite bool) (int64, error) {
	db := r.pick(tx).WithContext(ctx)
	now := time.Now()
	var total int64
	for code, ids := range byCode {
		if len(ids) == 0 {
			continue
		}
		q := db.Model(&Sample{}).
			Where("id IN ? AND deleted_at IS NULL", ids)
		if !overwrite {
			q = q.Where("lith_code IS NULL OR lith_code = ''")
		}
		res := q.Updates(map[string]any{"lith_code": code, "updated_at": now})
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
	}
	return total, nil
}

// ===== 字段映射（F-B01）=====

// MappingList 字段映射方案列表。
func (r *Repo) MappingList(ctx context.Context, mineID int64) ([]FieldMapping, error) {
	var out []FieldMapping
	err := r.db.WithContext(ctx).
		Where("mine_id = ? AND deleted_at IS NULL", mineID).
		Order("id DESC").Find(&out).Error
	return out, err
}

// MappingInsert 建映射方案。
func (r *Repo) MappingInsert(ctx context.Context, m *FieldMapping) error {
	return r.db.WithContext(ctx).Create(m).Error
}

// MappingGet 取单个映射方案（矿内）。
func (r *Repo) MappingGet(ctx context.Context, mineID, id int64) (*FieldMapping, error) {
	var m FieldMapping
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// MappingUpdate 乐观锁更新映射方案。
//
// 返回 false 表示版本已变（他人先改），由服务层翻译成 10005；
// 用 map 而不是 Updates(struct)：dataset_id 置空（回到全矿通用）必须真的写 NULL，
// 而 gorm 的结构体更新会跳过零值字段。
func (r *Repo) MappingUpdate(ctx context.Context, m *FieldMapping, expectVersion int) (bool, error) {
	res := r.db.WithContext(ctx).Model(&FieldMapping{}).
		Where("id = ? AND mine_id = ? AND version = ? AND deleted_at IS NULL",
			m.ID, m.MineID, expectVersion).
		Updates(map[string]any{
			"dataset_id":  m.DatasetID,
			"code":        m.Code,
			"name":        m.Name,
			"table_type":  m.TableType,
			"mapping":     m.Mapping,
			"type_map":    m.TypeMap,
			"unit_map":    m.UnitMap,
			"is_reusable": m.IsReusable,
			"version":     gorm.Expr("version + 1"),
			"updated_at":  gorm.Expr("now()"),
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// ===== 统计刷新（F-B01 冗余计数）=====

// RefreshDatasetStats 重算数据集的 collar_count / sample_count / total_length。
func (r *Repo) RefreshDatasetStats(ctx context.Context, tx *gorm.DB, datasetID int64) error {
	db := r.pick(tx)
	var stats struct {
		CollarCount int64   `gorm:"column:collar_count"`
		SampleCount int64   `gorm:"column:sample_count"`
		TotalLength float64 `gorm:"column:total_length"`
	}
	err := db.WithContext(ctx).Raw(`
		SELECT
			(SELECT count(*) FROM geo_hole WHERE dataset_id = ? AND deleted_at IS NULL) AS collar_count,
			(SELECT count(*) FROM geo_sample WHERE dataset_id = ? AND deleted_at IS NULL) AS sample_count,
			(SELECT COALESCE(sum(depth_max), 0) FROM geo_hole WHERE dataset_id = ? AND deleted_at IS NULL) AS total_length
	`, datasetID, datasetID, datasetID).Scan(&stats).Error
	if err != nil {
		return err
	}
	return db.WithContext(ctx).Model(&Dataset{}).Where("id = ?", datasetID).
		Updates(map[string]any{
			"collar_count": stats.CollarCount,
			"sample_count": stats.SampleCount,
			"total_length": stats.TotalLength,
		}).Error
}

// ===== 导入批次（F-B07 / F-B15 / F-B16）=====

// ImportBatchInsert 建导入批次（状态 running）。
func (r *Repo) ImportBatchInsert(ctx context.Context, b *ImportBatch) error {
	return r.db.WithContext(ctx).Create(b).Error
}

// ImportBatchGet 取单个导入批次（按矿山隔离）。
func (r *Repo) ImportBatchGet(ctx context.Context, mineID, id int64) (*ImportBatch, error) {
	var b ImportBatch
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ?", id, mineID).First(&b).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// ImportBatchList 导入批次列表（可按数据集过滤）。
func (r *Repo) ImportBatchList(ctx context.Context, mineID, datasetID int64) ([]ImportBatch, error) {
	db := r.db.WithContext(ctx).Where("mine_id = ?", mineID)
	if datasetID > 0 {
		db = db.Where("dataset_id = ?", datasetID)
	}
	var out []ImportBatch
	err := db.Order("id DESC").Find(&out).Error
	return out, err
}

// ImportBatchUpdate 更新批次统计与状态。
func (r *Repo) ImportBatchUpdate(ctx context.Context, id int64, u ImportBatchUpdate) error {
	updates := map[string]any{}
	if u.Status != "" {
		updates["status"] = u.Status
	}
	if u.FinishedAt != nil {
		updates["finished_at"] = u.FinishedAt
	}
	// Stats 为真时连 0 一起写：导入 0 行（表头下全空）也必须把 total_rows 落成 0，
	// 否则批次详情会一直显示上一次的统计。ConfirmTransform 这类只改状态的调用不传 Stats。
	if u.Stats {
		updates["total_rows"] = u.TotalRows
		updates["ok_rows"] = u.OkRows
		updates["fail_rows"] = u.FailRows
		updates["skip_rows"] = u.SkipRows
	}
	// 逐行错误明细落库：界面显示"部分成功"时，用户必须能下钻看是哪几行、为什么
	if u.ErrorSummary != nil {
		updates["error_summary"] = u.ErrorSummary
	}
	if len(updates) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Model(&ImportBatch{}).Where("id = ?", id).Updates(updates).Error
}

// ImportBatchUpdateTransform 记录坐标转换确认（BR-06）。
func (r *Repo) ImportBatchUpdateTransform(ctx context.Context, id, userID int64, at *time.Time) error {
	return r.db.WithContext(ctx).Model(&ImportBatch{}).Where("id = ?", id).
		Updates(map[string]any{
			"confirmed_transform":    true,
			"transform_confirmed_by": userID,
			"transform_confirmed_at": at,
		}).Error
}

// ===== 主线3：版本（表 26）=====

// VersionCurrent 取数据集当前版本（无则返回 nil）。
func (r *Repo) VersionCurrent(ctx context.Context, datasetID int64) (*DatasetVersion, error) {
	var v DatasetVersion
	err := r.db.WithContext(ctx).
		Where("dataset_id = ?", datasetID).
		Order("version_no DESC").First(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// VersionInsert 插版本行。
func (r *Repo) VersionInsert(ctx context.Context, tx *gorm.DB, v *DatasetVersion) error {
	return r.pick(tx).WithContext(ctx).Create(v).Error
}

// VersionList 版本列表。
func (r *Repo) VersionList(ctx context.Context, datasetID int64) ([]DatasetVersion, error) {
	var out []DatasetVersion
	err := r.db.WithContext(ctx).
		Where("dataset_id = ?", datasetID).
		Order("version_no DESC").Find(&out).Error
	return out, err
}

// VersionGet 取指定版本（验证归属）。
func (r *Repo) VersionGet(ctx context.Context, mineID, id int64) (*DatasetVersion, error) {
	var v DatasetVersion
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ?", id, mineID).First(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// DatasetSetCurrentVersion 回写数据集的当前版本指针。
func (r *Repo) DatasetSetCurrentVersion(ctx context.Context, tx *gorm.DB, datasetID, versionID int64) error {
	return r.pick(tx).WithContext(ctx).Model(&Dataset{}).Where("id = ?", datasetID).
		Update("current_version_id", versionID).Error
}

// ===== 主线3：体检（表 39/40）=====

// CheckBatchInsert 建体检批次。
func (r *Repo) CheckBatchInsert(ctx context.Context, b *CheckBatch) error {
	return r.db.WithContext(ctx).Create(b).Error
}

// CheckBatchFinish 结束批次（写分级计数与状态）。
func (r *Repo) CheckBatchFinish(ctx context.Context, id int64, status string, errCnt, warnCnt, infoCnt int) error {
	now := time.Now()
	return r.db.WithContext(ctx).Model(&CheckBatch{}).Where("id = ?", id).
		Updates(map[string]any{
			"status":      status,
			"error_count": errCnt,
			"warn_count":  warnCnt,
			"info_count":  infoCnt,
			"finished_at": &now,
		}).Error
}

// CheckBatchList 体检批次列表。
func (r *Repo) CheckBatchList(ctx context.Context, mineID, datasetID int64, limit int) ([]CheckBatch, error) {
	db := r.db.WithContext(ctx).Where("mine_id = ?", mineID)
	if datasetID > 0 {
		db = db.Where("dataset_id = ?", datasetID)
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	var out []CheckBatch
	err := db.Order("id DESC").Limit(limit).Find(&out).Error
	return out, err
}

// CheckBatchGet 取批次。
func (r *Repo) CheckBatchGet(ctx context.Context, mineID, id int64) (*CheckBatch, error) {
	var b CheckBatch
	err := r.db.WithContext(ctx).Where("id = ? AND mine_id = ?", id, mineID).First(&b).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// CheckIssueBatchInsert 批量写问题（一次性插入，避免逐行往返）。
func (r *Repo) CheckIssueBatchInsert(ctx context.Context, issues []CheckIssue) error {
	if len(issues) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).CreateInBatches(&issues, 200).Error
}

// CheckIssueList 问题列表（可按级别过滤）。
func (r *Repo) CheckIssueList(ctx context.Context, batchID int64, level string) ([]CheckIssue, error) {
	db := r.db.WithContext(ctx).Where("check_batch_id = ?", batchID)
	if level != "" {
		db = db.Where("level = ?", level)
	}
	var out []CheckIssue
	err := db.Order("level ASC, id ASC").Find(&out).Error
	return out, err
}

// CheckIssueIgnore 忽略一条问题（理由必填，数据库约束兜底）。
func (r *Repo) CheckIssueIgnore(ctx context.Context, mineID, id, userID int64, reason string) (bool, error) {
	now := time.Now()
	res := r.db.WithContext(ctx).Model(&CheckIssue{}).
		Where("id = ? AND mine_id = ? AND is_ignored = false", id, mineID).
		Updates(map[string]any{
			"is_ignored":    true,
			"ignore_reason": reason,
			"ignored_by":    userID,
			"ignored_at":    &now,
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// CheckHasBlocking 判断数据集最近一次体检是否有未忽略的 error 级问题（BR-17 前置拦截）。
func (r *Repo) CheckHasBlocking(ctx context.Context, datasetID int64) (bool, int, error) {
	var row struct {
		BatchID int64 `gorm:"column:id"`
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT id FROM geo_check_batch
		WHERE dataset_id = ? AND status = 'succeeded'
		ORDER BY id DESC LIMIT 1`, datasetID).Scan(&row).Error
	if err != nil {
		return false, 0, err
	}
	if row.BatchID == 0 {
		return false, 0, nil
	}
	var cnt int64
	err = r.db.WithContext(ctx).Model(&CheckIssue{}).
		Where("check_batch_id = ? AND level = 'error' AND is_ignored = false", row.BatchID).
		Count(&cnt).Error
	return cnt > 0, int(cnt), err
}

// ===== 主线3：特高品位方案（表 36）=====

// TopgradeSchemeInsert 建方案。
func (r *Repo) TopgradeSchemeInsert(ctx context.Context, s *TopgradeScheme) error {
	return r.db.WithContext(ctx).Create(s).Error
}

// TopgradeSchemeList 方案列表。
func (r *Repo) TopgradeSchemeList(ctx context.Context, mineID, datasetID int64) ([]TopgradeScheme, error) {
	db := r.db.WithContext(ctx).Where("mine_id = ? AND deleted_at IS NULL", mineID)
	if datasetID > 0 {
		db = db.Where("dataset_id = ?", datasetID)
	}
	var out []TopgradeScheme
	err := db.Order("id DESC").Find(&out).Error
	return out, err
}

// TopgradeSchemeGet 取方案。
func (r *Repo) TopgradeSchemeGet(ctx context.Context, mineID, id int64) (*TopgradeScheme, error) {
	var s TopgradeScheme
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// TopgradeSchemeUpdateResult 回写方案的处理结果（影响数 + 前后统计 + 结果版本）。
func (r *Repo) TopgradeSchemeUpdateResult(ctx context.Context, id int64, affected int,
	threshold float64, before, after []byte, versionID int64) error {
	return r.db.WithContext(ctx).Model(&TopgradeScheme{}).Where("id = ?", id).
		Updates(map[string]any{
			"affected_count":    affected,
			"threshold_value":   threshold,
			"before_stats":      before,
			"after_stats":       after,
			"result_version_id": versionID,
		}).Error
}

// ===== 主线3：组合方案与组合样（表 34/35）=====

// CompositeSchemeInsert 建方案。
func (r *Repo) CompositeSchemeInsert(ctx context.Context, s *CompositeScheme) error {
	return r.db.WithContext(ctx).Create(s).Error
}

// CompositeSchemeList 方案列表。
func (r *Repo) CompositeSchemeList(ctx context.Context, mineID, datasetID int64) ([]CompositeScheme, error) {
	db := r.db.WithContext(ctx).Where("mine_id = ? AND deleted_at IS NULL", mineID)
	if datasetID > 0 {
		db = db.Where("dataset_id = ?", datasetID)
	}
	var out []CompositeScheme
	err := db.Order("id DESC").Find(&out).Error
	return out, err
}

// CompositeSchemeGet 取方案。
func (r *Repo) CompositeSchemeGet(ctx context.Context, mineID, id int64) (*CompositeScheme, error) {
	var s CompositeScheme
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// CompositeSampleReplace 覆盖写某方案的组合结果（同方案重算先清后写）。
func (r *Repo) CompositeSampleReplace(ctx context.Context, tx *gorm.DB, schemeID int64, rows []CompositeSample) error {
	db := r.pick(tx)
	if err := db.WithContext(ctx).Where("scheme_id = ?", schemeID).Delete(&CompositeSample{}).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	return db.WithContext(ctx).CreateInBatches(&rows, 200).Error
}

// CompositeSampleList 组合样列表。
func (r *Repo) CompositeSampleList(ctx context.Context, schemeID int64, holeID int64, limit int) ([]CompositeSample, error) {
	db := r.db.WithContext(ctx).Where("scheme_id = ?", schemeID)
	if holeID > 0 {
		db = db.Where("hole_id = ?", holeID)
	}
	if limit <= 0 || limit > 5000 {
		limit = 500
	}
	var out []CompositeSample
	err := db.Order("hole_id ASC, depth_from ASC").Limit(limit).Find(&out).Error
	return out, err
}

// CompositeSchemeSetResultVersion 回写结果版本。
func (r *Repo) CompositeSchemeSetResultVersion(ctx context.Context, id, versionID int64) error {
	return r.db.WithContext(ctx).Model(&CompositeScheme{}).Where("id = ?", id).
		Update("result_version_id", versionID).Error
}

// ===== 主线3：统计结果（表 42）=====

// StatResultReplace 覆盖写某版本某类型的统计结果。
func (r *Repo) StatResultReplace(ctx context.Context, tx *gorm.DB, versionID int64, statType string, rows []StatResult) error {
	db := r.pick(tx)
	if err := db.WithContext(ctx).Where("dataset_version_id = ? AND stat_type = ?", versionID, statType).
		Delete(&StatResult{}).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	return db.WithContext(ctx).CreateInBatches(&rows, 200).Error
}

// StatResultList 统计结果列表。
func (r *Repo) StatResultList(ctx context.Context, versionID int64, statType string) ([]StatResult, error) {
	db := r.db.WithContext(ctx).Where("dataset_version_id = ?", versionID)
	if statType != "" {
		db = db.Where("stat_type = ?", statType)
	}
	var out []StatResult
	err := db.Order("element_code ASC, zone_code ASC").Find(&out).Error
	return out, err
}

// ===== 主线3：质量报告（表 41）=====

// QualityReportInsert 建报告。
func (r *Repo) QualityReportInsert(ctx context.Context, q *QualityReport) error {
	return r.db.WithContext(ctx).Create(q).Error
}

// QualityReportList 报告列表。
func (r *Repo) QualityReportList(ctx context.Context, mineID, datasetID int64) ([]QualityReport, error) {
	db := r.db.WithContext(ctx).Where("mine_id = ?", mineID)
	if datasetID > 0 {
		db = db.Where("dataset_id = ?", datasetID)
	}
	var out []QualityReport
	err := db.Order("id DESC").Find(&out).Error
	return out, err
}

// QualityReportGet 取报告。
func (r *Repo) QualityReportGet(ctx context.Context, mineID, id int64) (*QualityReport, error) {
	var q QualityReport
	err := r.db.WithContext(ctx).Where("id = ? AND mine_id = ?", id, mineID).First(&q).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &q, nil
}

// QualityReportMarkStale 版本变更后把旧报告置过期。
func (r *Repo) QualityReportMarkStale(ctx context.Context, datasetID int64) error {
	return r.db.WithContext(ctx).Model(&QualityReport{}).
		Where("dataset_id = ? AND is_stale = false", datasetID).
		Update("is_stale", true).Error
}

// ===== 错误码包装 =====

// WrapUniqueViolation 把唯一键冲突包装成对应业务错误码。
// code: 40001（孔号重复）/ 40012（化验编号重复）/ 40002（区间重叠 23P01）。
//
// 为什么必须同时认 isExclusionViolation：
//
//	样品区间重叠、岩性分层重叠靠 EXCLUDE USING gist 强制，报的是 23P01（排他约束），
//	不是 23505（唯一约束）。只判 isUniqueViolation 会让「区间重叠」被当成未知数据库
//	错误抛出 500（A-11 验收 TC-M2-04 撞出来的真缺陷：单孔录入带重叠样品应回 40002，
//	实际 500/10999）。
func WrapUniqueViolation(err error, code int, msg string) error {
	if isUniqueViolation(err) || isExclusionViolation(err) {
		return errs.New(code, msg)
	}
	return fmt.Errorf("geo: %w", err)
}

// ===== 主线4：版本变更留痕（表 27）=====

// ChangeInsert 批量追加变更明细（append-only：本仓储刻意不提供 Update/Delete）。
func (r *Repo) ChangeInsert(ctx context.Context, tx *gorm.DB, rows []DatasetChange) error {
	if len(rows) == 0 {
		return nil
	}
	return r.pick(tx).WithContext(ctx).CreateInBatches(&rows, 200).Error
}

// ChangeMaxSeq 取数据集当前变更水位（change_seq 的上界；0 表示还没有任何变更）。
func (r *Repo) ChangeMaxSeq(ctx context.Context, datasetID int64) (int64, error) {
	var seq int64
	err := r.db.WithContext(ctx).Raw(
		`SELECT COALESCE(MAX(id), 0) FROM geo_dataset_change WHERE dataset_id = ?`,
		datasetID).Scan(&seq).Error
	return seq, err
}

// ChangeRange 取 (fromSeq, toSeq] 区间的变更，按 id 升序（重放顺序）。
//
// limit 用于防止病态数据把内存打爆；命中上限时由调用方标记 truncated。
func (r *Repo) ChangeRange(ctx context.Context, datasetID, fromSeq, toSeq int64, limit int) ([]DatasetChange, bool, error) {
	if limit <= 0 {
		limit = 5000
	}
	var out []DatasetChange
	err := r.db.WithContext(ctx).
		Where("dataset_id = ? AND id > ? AND id <= ?", datasetID, fromSeq, toSeq).
		Order("id ASC").Limit(limit).Find(&out).Error
	if err != nil {
		return nil, false, err
	}
	return out, len(out) >= limit, nil
}

// VersionSetStatus 改版本状态（回滚时把被取代的版本置 obsolete）。
func (r *Repo) VersionSetStatus(ctx context.Context, tx *gorm.DB, id int64, status string) error {
	return r.pick(tx).WithContext(ctx).Model(&DatasetVersion{}).
		Where("id = ?", id).Update("status", status).Error
}

// VersionObsoleteAfter 把某版本号之后的 committed 版本置为 obsolete（回滚语义：被取代）。
func (r *Repo) VersionObsoleteAfter(ctx context.Context, tx *gorm.DB, datasetID int64, versionNo int) (int64, error) {
	res := r.pick(tx).WithContext(ctx).Model(&DatasetVersion{}).
		Where("dataset_id = ? AND version_no > ? AND status = 'committed'", datasetID, versionNo).
		Update("status", "obsolete")
	return res.RowsAffected, res.Error
}

// VersionLock 锁定版本（锁定后禁止写入，也禁止作为回滚目标）。
func (r *Repo) VersionLock(ctx context.Context, id int64) error {
	return r.db.WithContext(ctx).Exec(
		`UPDATE geo_dataset_version SET status = 'locked', locked_at = now()
		 WHERE id = ? AND status IN ('committed','locked')`, id).Error
}

// VersionSetChangeSeq 回写版本的变更水位（版本创建后在同一事务内补齐到最新水位）。
//
// 为什么必须补：变更明细的 id 只有在写完之后才知道，而版本行的 change_seq 是
// "这一版改到第几条变更"的凭据；不补就会出现"新版本的水位比它自己产生的变更还小"，
// 用 change_seq 做区间重放时会把这段时间的 delta 全部漏掉。
func (r *Repo) VersionSetChangeSeq(ctx context.Context, tx *gorm.DB, id, seq int64) error {
	return r.pick(tx).WithContext(ctx).Model(&DatasetVersion{}).
		Where("id = ?", id).Update("change_seq", seq).Error
}

// VersionNextNo 分配下一个版本号。
//
// PostgreSQL 不允许 `SELECT MAX(...) ... FOR UPDATE`（聚合函数里不能加行锁），
// 所以先对**父行 geo_dataset** 加锁把同一数据集的建版串行化，再取 MAX。
// 直接 MAX+1 而不锁，并发提交会撞 uq_geo_dataset_version 并跳号失败。
func (r *Repo) VersionNextNo(ctx context.Context, tx *gorm.DB, datasetID int64) (int, error) {
	if err := r.pick(tx).WithContext(ctx).Raw(
		`SELECT id FROM geo_dataset WHERE id = ? FOR UPDATE`, datasetID).Scan(new(int64)).Error; err != nil {
		return 0, err
	}
	var maxNo int
	if err := r.pick(tx).WithContext(ctx).Raw(
		`SELECT COALESCE(MAX(version_no),0) FROM geo_dataset_version WHERE dataset_id = ?`,
		datasetID).Scan(&maxNo).Error; err != nil {
		return 0, err
	}
	return maxNo + 1, nil
}
