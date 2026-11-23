// repo.go 圈矿与储量模块的数据访问层。
//
// 约定（与 platform/project/geo 的 repo 一致）：
//   - 所有方法必须显式带 mine_id 条件，禁止裸查业务表（设计 10.4.4）；
//   - 软删除表统一加 deleted_at IS NULL，不依赖 gorm 的软删插件（迁移是唯一事实来源）；
//   - 需要与业务数据同事务的方法额外收 tx 参数（nil 表示用默认连接）。
//
// 跨模块边界（重要）：
//
//	reserve 需要读 geo_hole / geo_sample / geo_sample_grade / geo_dataset_version，
//	但架构校验规定「业务模块不得直接依赖另一个业务模块」（internal/arch），
//	所以这里用原生 SQL 只读这几张表，**绝不写入**。
//	写 geo_* 表的永远是 M2 的 geo 模块；reserve 只做消费者。
//	需要 geo 侧能力（如 manifest 哈希）时通过 Service 的注入端口拿，不 import geo 包。
package reserve

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// ErrNotFound 记录不存在（或不属于该矿山——不区分，避免探测其他矿山的 ID）。
var ErrNotFound = errors.New("reserve: 记录不存在")

// errVersionConflict 乐观锁冲突（并发改同一条矿段）。
var errVersionConflict = errors.New("reserve: 版本号已变，请刷新后重试")

// isUniqueViolation 判断 PostgreSQL 唯一键冲突（SQLSTATE 23505）。
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "23505") || strings.Contains(s, "duplicate key value")
}

// isExclusionViolation 判断 PostgreSQL 排他约束冲突（SQLSTATE 23P01）。
// res_segment 的 ex_res_segment_overlap 用它拦「同方案同孔矿段重叠」（50023）。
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

// ===== 跨模块只读：项目与数据集版本 =====

// VersionInfo 数据集版本的最小信息（圈矿要锁版本，BR-01）。
type VersionInfo struct {
	VersionID   int64
	DatasetID   int64
	DatasetCode string
	VersionNo   int
	Status      string
}

// VersionInfoGet 按版本 ID 取数据集与版本号（只读 geo_dataset_version）。
func (r *Repo) VersionInfoGet(ctx context.Context, mineID, versionID int64) (*VersionInfo, error) {
	var rows []struct {
		VersionID   int64  `gorm:"column:id"`
		DatasetID   int64  `gorm:"column:dataset_id"`
		DatasetCode string `gorm:"column:dataset_code"`
		VersionNo   int    `gorm:"column:version_no"`
		Status      string `gorm:"column:status"`
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT v.id, v.dataset_id, d.code AS dataset_code, v.version_no, v.status
		FROM geo_dataset_version v
		JOIN geo_dataset d ON d.id = v.dataset_id AND d.deleted_at IS NULL
		WHERE v.id = ? AND v.mine_id = ?`, versionID, mineID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	x := rows[0]
	return &VersionInfo{
		VersionID: x.VersionID, DatasetID: x.DatasetID,
		DatasetCode: x.DatasetCode, VersionNo: x.VersionNo, Status: x.Status,
	}, nil
}

// ProjectExists 校验项目属于该矿山且未软删。
func (r *Repo) ProjectExists(ctx context.Context, mineID, projectID int64) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Raw(
		`SELECT count(*) FROM prj_project WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`,
		projectID, mineID).Scan(&n).Error
	return n > 0, err
}

// HoleInfo 钻孔的最小信息（圈矿算厚度要用孔倾角）。
type HoleInfo struct {
	ID       int64
	HoleNo   string
	DepthMax float64
	Dip      float64 // 孔倾角（度，向下为负）
}

// HolesOfDataset 取某数据集的全部有效钻孔（未指定 holeIds 时用）。
func (r *Repo) HolesOfDataset(ctx context.Context, mineID, datasetID int64, holeIDs []int64) ([]HoleInfo, error) {
	q := `SELECT id, hole_no, depth_max, dip FROM geo_hole
	      WHERE mine_id = ? AND dataset_id = ? AND deleted_at IS NULL`
	args := []any{mineID, datasetID}
	// 参数化元素清单：表名/列名只来自代码常量，值一律走占位符
	if len(holeIDs) > 0 {
		q += ` AND id = ANY(?::bigint[])`
		args = append(args, Int64Slice(holeIDs))
	}
	q += ` ORDER BY hole_no`
	var rows []struct {
		ID       int64   `gorm:"column:id"`
		HoleNo   string  `gorm:"column:hole_no"`
		DepthMax float64 `gorm:"column:depth_max"`
		Dip      float64 `gorm:"column:dip"`
	}
	if err := r.db.WithContext(ctx).Raw(q, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]HoleInfo, 0, len(rows))
	for _, x := range rows {
		out = append(out, HoleInfo{ID: x.ID, HoleNo: x.HoleNo, DepthMax: x.DepthMax, Dip: x.Dip})
	}
	return out, nil
}

// HoleNoGet 取孔号（矿段详情展示用）。
//
// 不能复用 HolesOfDataset：那里按 dataset_id 过滤，而矿段行只存 hole_id，
// 传 dataset_id=0 会一条都查不到（详情页孔号因此是空的）。
func (r *Repo) HoleNoGet(ctx context.Context, mineID, holeID int64) (string, error) {
	var rows []struct {
		HoleNo string `gorm:"column:hole_no"`
	}
	err := r.db.WithContext(ctx).Raw(
		`SELECT hole_no FROM geo_hole WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`,
		holeID, mineID).Scan(&rows).Error
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", ErrNotFound
	}
	return rows[0].HoleNo, nil
}

// HoleSample 圈矿用的样品行（样品 + 指定元素的品位）。
type HoleSample struct {
	HoleID       int64    `gorm:"column:hole_id"`
	HoleNo       string   `gorm:"column:hole_no"`
	SampleNo     string   `gorm:"column:sample_no"`
	DepthFrom    float64  `gorm:"column:depth_from"`
	DepthTo      float64  `gorm:"column:depth_to"`
	LithCode     *string  `gorm:"column:lith_code"`
	GradeValue   *float64 `gorm:"column:grade_value"`
	GradeRaw     *float64 `gorm:"column:grade_raw"`
	TopgradeMode *string  `gorm:"column:topgrade_mode"`
}

// SamplesForDelineate 按孔顺序取样品与品位（只读 geo_sample / geo_sample_grade）。
//
// 排序必须走 (hole_id, depth_from)：圈矿是"沿孔顺序扫描"，乱序会把段长算错。
// elementCode 为空时只取样品（岩性圈定不需要品位）。
func (r *Repo) SamplesForDelineate(ctx context.Context, mineID, datasetID int64, elementCode string) ([]HoleSample, error) {
	var rows []HoleSample
	err := r.db.WithContext(ctx).Raw(`
		SELECT s.hole_id, h.hole_no, s.sample_no, s.depth_from, s.depth_to, s.lith_code,
		       g.grade_value, g.grade_raw, g.topgrade_mode
		FROM geo_sample s
		JOIN geo_hole h ON h.id = s.hole_id AND h.deleted_at IS NULL
		LEFT JOIN geo_sample_grade g
		       ON g.sample_id = s.id AND g.mine_id = s.mine_id AND g.element_code = ?
		WHERE s.mine_id = ? AND s.dataset_id = ? AND s.deleted_at IS NULL
		ORDER BY s.hole_id, s.depth_from`, elementCode, mineID, datasetID).Scan(&rows).Error
	return nonNil(rows), err
}

// ===== 圈矿方案 res_cutoff_scheme =====

// CutoffSchemeList 方案列表。
func (r *Repo) CutoffSchemeList(ctx context.Context, mineID, projectID int64) ([]CutoffScheme, error) {
	var out []CutoffScheme
	q := r.db.WithContext(ctx).Where("mine_id = ? AND deleted_at IS NULL", mineID)
	if projectID > 0 {
		q = q.Where("project_id = ?", projectID)
	}
	err := q.Order("is_current DESC, id DESC").Find(&out).Error
	return nonNil(out), err
}

// CutoffSchemeGet 取单个方案（带 mine_id 隔离）。
func (r *Repo) CutoffSchemeGet(ctx context.Context, mineID, id int64) (*CutoffScheme, error) {
	var out []CutoffScheme
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).
		Limit(1).Find(&out).Error
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	return &out[0], nil
}

// CutoffSchemeInsert 新建方案。
func (r *Repo) CutoffSchemeInsert(ctx context.Context, tx *gorm.DB, s *CutoffScheme) error {
	return r.pick(tx).WithContext(ctx).Create(s).Error
}

// CutoffSchemeUpdatePreview 回写预演结果（preview 是 jsonb 快照，不参与业务计算）。
func (r *Repo) CutoffSchemeUpdatePreview(ctx context.Context, id int64, preview []byte) error {
	return r.db.WithContext(ctx).Exec(
		`UPDATE res_cutoff_scheme SET preview = ?, updated_at = now() WHERE id = ?`,
		string(preview), id).Error
}

// CutoffSchemeSetCurrent 把某方案设为项目当前方案（每项目唯一，先清后置）。
func (r *Repo) CutoffSchemeSetCurrent(ctx context.Context, tx *gorm.DB, mineID, projectID, id int64) error {
	db := r.pick(tx).WithContext(ctx)
	if err := db.Exec(
		`UPDATE res_cutoff_scheme SET is_current = false, updated_at = now()
		 WHERE mine_id = ? AND project_id = ? AND is_current AND deleted_at IS NULL`,
		mineID, projectID).Error; err != nil {
		return err
	}
	return db.Exec(
		`UPDATE res_cutoff_scheme SET is_current = true, updated_at = now() WHERE id = ?`, id).Error
}

// CutoffItemInsertBatch 批量写分区分项。
func (r *Repo) CutoffItemInsertBatch(ctx context.Context, tx *gorm.DB, items []CutoffItem) error {
	if len(items) == 0 {
		return nil
	}
	return r.pick(tx).WithContext(ctx).CreateInBatches(&items, 100).Error
}

// CutoffItemList 取某方案的分区分项。
func (r *Repo) CutoffItemList(ctx context.Context, schemeID int64) ([]CutoffItem, error) {
	var out []CutoffItem
	err := r.db.WithContext(ctx).
		Where("cutoff_scheme_id = ?", schemeID).
		Order("zone_dim, zone_code").Find(&out).Error
	return nonNil(out), err
}

// ===== 矿段 res_segment =====

// SegmentInsertBatch 批量插入矿段并回填自增 ID（PG identity → RETURNING）。
func (r *Repo) SegmentInsertBatch(ctx context.Context, tx *gorm.DB, segs []*Segment) error {
	if len(segs) == 0 {
		return nil
	}
	return r.pick(tx).WithContext(ctx).CreateInBatches(&segs, 200).Error
}

// EvidenceInsertBatch 批量写理由链。
func (r *Repo) EvidenceInsertBatch(ctx context.Context, tx *gorm.DB, rows []SegmentEvidenceRow) error {
	if len(rows) == 0 {
		return nil
	}
	return r.pick(tx).WithContext(ctx).CreateInBatches(&rows, 200).Error
}

// SegmentSupersede 把同方案同版本的旧矿段置为 superseded（覆盖策略 supersede）。
// 返回被取代的行数。
func (r *Repo) SegmentSupersede(ctx context.Context, tx *gorm.DB, mineID, projectID, schemeID int64) (int64, error) {
	res := r.pick(tx).WithContext(ctx).Exec(`
		UPDATE res_segment SET status = 'superseded', updated_at = now(), version = version + 1
		WHERE mine_id = ? AND project_id = ? AND cutoff_scheme_id = ?
		  AND status = 'valid' AND deleted_at IS NULL`, mineID, projectID, schemeID)
	return res.RowsAffected, res.Error
}

// SegmentNoSet 取项目下已存在的矿段编号集合。
//
// 编号跨历史唯一：uq_res_segment_no 是 (project_id, segment_no) 的部分唯一索引，
// 只排除软删行、不看 status，所以 superseded 的历史段仍占着它的编号。
func (r *Repo) SegmentNoSet(ctx context.Context, mineID, projectID int64) (map[string]bool, error) {
	var rows []struct {
		SegmentNo string `gorm:"column:segment_no"`
	}
	err := r.db.WithContext(ctx).Raw(
		`SELECT segment_no FROM res_segment WHERE mine_id = ? AND project_id = ? AND deleted_at IS NULL`,
		mineID, projectID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(rows))
	for _, x := range rows {
		out[x.SegmentNo] = true
	}
	return out, nil
}

// SegmentCountByScheme 统计某方案下的有效矿段数（overwritePolicy=reject 时用）。
func (r *Repo) SegmentCountByScheme(ctx context.Context, mineID, projectID, schemeID int64) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Raw(`
		SELECT count(*) FROM res_segment
		WHERE mine_id = ? AND project_id = ? AND cutoff_scheme_id = ?
		  AND status = 'valid' AND deleted_at IS NULL`, mineID, projectID, schemeID).Scan(&n).Error
	return n, err
}

// SegmentQuery 矿段列表查询条件（API-101）。
type SegmentQuery struct {
	ProjectID       int64
	HoleID          int64
	CutoffSchemeID  int64
	ReserveCategory string
	Status          string
	Page            int
	Size            int
}

// SegmentView 列表行（含孔号，前端表格直接渲染）。
type SegmentView struct {
	Segment
	HoleNo string `gorm:"column:hole_no" json:"holeNo"`
}

// SegmentList 矿段列表（默认只看 valid，历史需显式指定 status）。
func (r *Repo) SegmentList(ctx context.Context, mineID int64, q SegmentQuery) ([]SegmentView, int64, error) {
	where := `sg.mine_id = ? AND sg.deleted_at IS NULL`
	args := []any{mineID}
	if q.ProjectID > 0 {
		where += ` AND sg.project_id = ?`
		args = append(args, q.ProjectID)
	}
	if q.HoleID > 0 {
		where += ` AND sg.hole_id = ?`
		args = append(args, q.HoleID)
	}
	if q.CutoffSchemeID > 0 {
		where += ` AND sg.cutoff_scheme_id = ?`
		args = append(args, q.CutoffSchemeID)
	}
	if q.ReserveCategory != "" {
		where += ` AND sg.reserve_category = ?`
		args = append(args, q.ReserveCategory)
	}
	status := q.Status
	if status == "" {
		status = SegmentValid
	}
	where += ` AND sg.status = ?`
	args = append(args, status)

	var total int64
	if err := r.db.WithContext(ctx).Raw(
		`SELECT count(*) FROM res_segment sg WHERE `+where, args...).Scan(&total).Error; err != nil {
		return nil, 0, err
	}

	if q.Page <= 0 {
		q.Page = 1
	}
	if q.Size <= 0 || q.Size > 500 {
		q.Size = 50
	}
	var rows []SegmentView
	err := r.db.WithContext(ctx).Raw(`
		SELECT sg.*, COALESCE(h.hole_no, '') AS hole_no
		FROM res_segment sg
		LEFT JOIN geo_hole h ON h.id = sg.hole_id
		WHERE `+where+`
		ORDER BY sg.hole_id, sg.depth_from
		LIMIT ? OFFSET ?`, append(args, q.Size, (q.Page-1)*q.Size)...).Scan(&rows).Error
	return nonNil(rows), total, err
}

// SegmentGet 取单个矿段。
func (r *Repo) SegmentGet(ctx context.Context, mineID, id int64) (*Segment, error) {
	var out []Segment
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).
		Limit(1).Find(&out).Error
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	return &out[0], nil
}

// SegmentUpdateBounds 手工改边界（乐观锁：version 不一致则不更新）。
//
// 用明文列名而不是别名：PG 的 SET 子句不接受表别名前缀（SET sg.depth_from 报 42703）。
func (r *Repo) SegmentUpdateBounds(ctx context.Context, tx *gorm.DB, s *Segment) error {
	res := r.pick(tx).WithContext(ctx).Exec(`
		UPDATE res_segment SET
			depth_from = ?, depth_to = ?, grades = ?, waste_length = ?,
			is_manual = true, manual_reason = ?, delineate_mode = 'manual',
			updated_at = now(), updated_by = ?, version = version + 1
		WHERE id = ? AND mine_id = ? AND version = ? AND deleted_at IS NULL`,
		s.DepthFrom, s.DepthTo, string(s.Grades), s.WasteLength,
		s.ManualReason, s.UpdatedBy, s.ID, s.MineID, s.Version)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errVersionConflict
	}
	return nil
}

// SegmentStatusSet 改状态（合并/拆分时把原段置 superseded）。
func (r *Repo) SegmentStatusSet(ctx context.Context, tx *gorm.DB, id int64, status string, by int64) error {
	return r.pick(tx).WithContext(ctx).Exec(`
		UPDATE res_segment SET status = ?, updated_at = now(), updated_by = ?, version = version + 1
		WHERE id = ?`, status, by, id).Error
}

// EvidenceList 取某矿段的理由链。
func (r *Repo) EvidenceList(ctx context.Context, segmentID int64) ([]SegmentEvidenceRow, error) {
	var out []SegmentEvidenceRow
	err := r.db.WithContext(ctx).
		Where("segment_id = ?", segmentID).Order("seq").Find(&out).Error
	return nonNil(out), err
}

// ===== 小工具 =====

// Int64Slice 映射 PG 的 bigint[]（GORM 无法直接序列化 []int64 到数组参数）。
//
// 用法固定为 `id = ANY(?::bigint[])`：直接把 []int64 传给 ANY 会让 PG 收到
// 无法解析的数组常量（22P02），必须转成 PG 数组文本 {1,2,3}。
type Int64Slice []int64

// Value 序列化为 PG 数组文本格式 {1,2,3}。
func (s Int64Slice) Value() (driver.Value, error) {
	if len(s) == 0 {
		return "{}", nil
	}
	parts := make([]string, len(s))
	for i, v := range s {
		parts[i] = fmt.Sprintf("%d", v)
	}
	return "{" + strings.Join(parts, ",") + "}", nil
}
