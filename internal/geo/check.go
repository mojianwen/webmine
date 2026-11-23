// check.go 数据体检与清理（F-B09 / BR-17）。
//
// 检查项全部用**聚合 SQL 下推**（不在应用层全表捞出再过滤），
// 每类问题限制返回条数，防止病态数据把内存打爆；总数仍由 SQL count 得出。
//
// 分级约定（BR-17：error 级阻断算量/出图/入库）：
//
//	error 样品区间重叠 / 超孔深 / 深度倒挂 / 品位为负 / 孔深缺失
//	warn  体重缺失 / 测斜缺失 / 品位缺失
//	info  化验编号重复（数据质量提示，不阻断）
package geo

import (
	"context"
	"fmt"
	"time"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// 体检问题类型常量（与 geo_check_issue.issue_type 注释一致）。
const (
	IssueSampleOverlap  = "overlap"
	IssueOverDepth      = "over_depth"
	IssueDepthReverse   = "depth_reverse"
	IssueGradeRange     = "grade_range"
	IssueNoDepth        = "no_depth"
	IssueNoDensity      = "no_density"
	IssueSurveyMissing  = "survey_missing"
	IssueGradeMissing   = "grade_missing"
	IssueAssayDuplicate = "assay_dup"
	// 下面四项是 2026-11 南坪库复验时补的：原来的检查项全都"看不到缺资料"，
	// 体检给 0 问题、质量报告给高分，但库里有 10 个孔连一段编录都没有。
	IssueNoLogging      = "no_logging"      // 有孔深但既无样品也无岩性（整孔空编录）
	IssueAssayMissing   = "assay_missing"   // 样品缺化验编号（可追溯性）
	IssueGradeZeroElem  = "grade_zero_elem" // 某元素全部为 0，疑似未化验占位
	IssueSurveyInferred = "survey_inferred" // 轨迹含推算点（非实测）
)

// maxIssuePerType 每类问题最多落库的条数（超出的只计数，避免十万行数据刷爆表）。
const maxIssuePerType = 500

// CheckRun 体检入参。
type CheckRun struct {
	DatasetID     int64  `json:"datasetId"`
	TriggerAction string `json:"triggerAction"` // manual/import/calc/drawing/export
	VersionID     *int64 `json:"versionId"`
	Items         []byte `json:"items"` // 检查项开关，nil 表示全开
}

// CheckResult 体检结果。
type CheckResult struct {
	BatchID    int64        `json:"batchId"`
	Status     string       `json:"status"`
	ErrorCount int          `json:"errorCount"`
	WarnCount  int          `json:"warnCount"`
	InfoCount  int          `json:"infoCount"`
	Issues     []CheckIssue `json:"issues"`
	Truncated  bool         `json:"truncated"`
}

// RunCheck 执行一次体检。
func (s *Service) RunCheck(ctx context.Context, mineID, userID int64, in CheckRun) (*CheckResult, error) {
	if _, err := s.repo.DatasetGet(ctx, mineID, in.DatasetID); err != nil {
		return nil, err
	}
	if in.TriggerAction == "" {
		in.TriggerAction = "manual"
	}
	switch in.TriggerAction {
	case "manual", "import", "calc", "drawing", "export":
	default:
		return nil, errs.New(errs.CodeBadParam, "触发动作必须是 manual/import/calc/drawing/export")
	}

	// 体检绑定版本：有版本则挂上，便于"这次检查的是哪一版数据"可追溯
	var versionID *int64
	if in.VersionID != nil {
		v, err := s.GetVersion(ctx, mineID, *in.VersionID)
		if err != nil {
			return nil, err
		}
		versionID = &v.ID
	} else if v, err := s.EnsureCurrentVersion(ctx, mineID, in.DatasetID, userID); err == nil {
		versionID = &v.ID
	}

	items := in.Items
	if len(items) == 0 {
		items = []byte(`{"all":true}`)
	}

	batch := &CheckBatch{
		MineID:           mineID,
		DatasetID:        in.DatasetID,
		DatasetVersionID: versionID,
		TriggerAction:    in.TriggerAction,
		Items:            items,
		Status:           "running",
		CreatedBy:        userID,
	}
	if err := s.repo.CheckBatchInsert(ctx, batch); err != nil {
		return nil, err
	}

	issues, truncated, err := s.collectIssues(ctx, mineID, in.DatasetID, batch.ID)
	if err != nil {
		s.repo.CheckBatchFinish(ctx, batch.ID, "failed", 0, 0, 0)
		return nil, err
	}

	if err := s.repo.CheckIssueBatchInsert(ctx, issues); err != nil {
		s.repo.CheckBatchFinish(ctx, batch.ID, "failed", 0, 0, 0)
		return nil, fmt.Errorf("写体检问题失败：%w", err)
	}

	res := &CheckResult{BatchID: batch.ID, Status: "succeeded", Issues: issues, Truncated: truncated}
	for _, is := range issues {
		switch is.Level {
		case "error":
			res.ErrorCount++
		case "warn":
			res.WarnCount++
		case "info":
			res.InfoCount++
		}
	}
	if err := s.repo.CheckBatchFinish(ctx, batch.ID, "succeeded", res.ErrorCount, res.WarnCount, res.InfoCount); err != nil {
		return nil, err
	}
	return res, nil
}

// issueRow 通用问题行（各检查 SQL 的公共投影）。
type issueRow struct {
	ObjectID string  `gorm:"column:object_id"`
	Location *string `gorm:"column:location"`
	Detail   *string `gorm:"column:detail"`
}

// collectIssues 跑全部检查项，返回问题清单。
func (s *Service) collectIssues(ctx context.Context, mineID, datasetID, batchID int64) ([]CheckIssue, bool, error) {
	var out []CheckIssue
	truncated := false

	appendIssues := func(issueType, level, objectType string, rows []issueRow, detail, suggest string) {
		for _, r := range rows {
			d, sg := detail, suggest
			is := CheckIssue{
				MineID: mineID, CheckBatchID: batchID,
				IssueType: issueType, Level: level,
				ObjectType: objectType, ObjectID: r.ObjectID,
				Location: r.Location,
			}
			if r.Detail != nil && *r.Detail != "" {
				is.Detail = r.Detail
			} else if d != "" {
				is.Detail = &d
			}
			if sg != "" {
				is.Suggest = &sg
			}
			out = append(out, is)
		}
	}

	// ① 样品区间重叠（EXCLUDE 约束已防新增，这里抓历史/软删残留）
	rows, cut, err := s.queryIssues(ctx, `
		SELECT a.sample_no || ' 与 ' || b.sample_no AS object_id,
		       a.sample_no AS location,
		       '区间 ' || to_char(a.depth_from,'FM999999.000') || '~' || to_char(a.depth_to,'FM999999.000')
		       || ' 与 ' || b.sample_no || ' 的 '
		       || to_char(b.depth_from,'FM999999.000') || '~' || to_char(b.depth_to,'FM999999.000')
		       || ' 重叠' AS detail
		FROM geo_sample a
		JOIN geo_sample b ON a.hole_id = b.hole_id AND a.id < b.id
		WHERE a.mine_id = ? AND a.dataset_id = ? AND a.deleted_at IS NULL AND b.deleted_at IS NULL
		  AND a.depth_from < b.depth_to AND b.depth_from < a.depth_to
		LIMIT ?`, maxIssuePerType, mineID, datasetID, maxIssuePerType)
	if err != nil {
		return nil, false, err
	}
	truncated = truncated || cut
	appendIssues(IssueSampleOverlap, "error", "geo_sample", rows, "", "调整受影响样品的起止深度，使其互不重叠")

	// ② 样品超孔深
	rows, cut, err = s.queryIssues(ctx, `
		SELECT s.sample_no AS object_id,
		       h.hole_no AS location,
		       '样品终深 ' || to_char(s.depth_to,'FM999999.000') || ' 超过孔深 '
		       || to_char(h.depth_max,'FM999999.000') AS detail
		FROM geo_sample s JOIN geo_hole h ON s.hole_id = h.id
		WHERE s.mine_id = ? AND s.dataset_id = ? AND s.deleted_at IS NULL AND h.deleted_at IS NULL
		  AND s.depth_to > h.depth_max + 1e-6
		LIMIT ?`, maxIssuePerType, mineID, datasetID, maxIssuePerType)
	if err != nil {
		return nil, false, err
	}
	truncated = truncated || cut
	appendIssues(IssueOverDepth, "error", "geo_sample", rows, "", "核对样品终深与孔深，二者必须一致或样品更浅")

	// ③ 深度倒挂（depth_from >= depth_to）
	rows, cut, err = s.queryIssues(ctx, `
		SELECT s.sample_no AS object_id, h.hole_no AS location,
		       '自深 ' || to_char(s.depth_from,'FM999999.000') || ' ≥ 至深 '
		       || to_char(s.depth_to,'FM999999.000') AS detail
		FROM geo_sample s JOIN geo_hole h ON s.hole_id = h.id
		WHERE s.mine_id = ? AND s.dataset_id = ? AND s.deleted_at IS NULL
		  AND s.depth_from >= s.depth_to
		LIMIT ?`, maxIssuePerType, mineID, datasetID, maxIssuePerType)
	if err != nil {
		return nil, false, err
	}
	truncated = truncated || cut
	appendIssues(IssueDepthReverse, "error", "geo_sample", rows, "", "把起止深度对调或修正录入错误")

	// ④ 品位为负 / 百分比超 100
	rows, cut, err = s.queryIssues(ctx, `
		SELECT s.sample_no || '/' || g.element_code AS object_id, h.hole_no AS location,
		       '品位 ' || to_char(g.grade_raw,'FM999999.9999') || ' ' || g.grade_unit AS detail
		FROM geo_sample_grade g
		JOIN geo_sample s ON g.sample_id = s.id
		JOIN geo_hole h ON s.hole_id = h.id
		WHERE g.mine_id = ? AND g.dataset_id = ? AND s.deleted_at IS NULL
		  AND (g.grade_raw < 0 OR (g.grade_unit = '%' AND g.grade_raw > 100))
		LIMIT ?`, maxIssuePerType, mineID, datasetID, maxIssuePerType)
	if err != nil {
		return nil, false, err
	}
	truncated = truncated || cut
	appendIssues(IssueGradeRange, "error", "geo_sample_grade", rows, "", "核对化验单；负值多为录入错、超 100% 多为单位错")

	// ⑤ 孔深缺失
	rows, cut, err = s.queryIssues(ctx, `
		SELECT h.hole_no AS object_id, h.hole_no AS location,
		       '孔深为 ' || to_char(h.depth_max,'FM999999.000') AS detail
		FROM geo_hole h
		WHERE h.mine_id = ? AND h.dataset_id = ? AND h.deleted_at IS NULL AND h.depth_max <= 0
		LIMIT ?`, maxIssuePerType, mineID, datasetID, maxIssuePerType)
	if err != nil {
		return nil, false, err
	}
	truncated = truncated || cut
	appendIssues(IssueNoDepth, "error", "geo_hole", rows, "", "补录孔深，否则轨迹与样品空间定位无法计算")

	// ⑥ 测斜缺失（孔无测斜点，或测斜首点深度不为 0）
	rows, cut, err = s.queryIssues(ctx, `
		SELECT h.hole_no AS object_id, h.hole_no AS location,
		       CASE WHEN count(sv.id) = 0 THEN '该孔没有任何测斜点'
		            ELSE '首测点深度为 ' || to_char(min(sv.depth),'FM999999.000') || '，应为 0'
		       END AS detail
		FROM geo_hole h LEFT JOIN geo_hole_survey sv ON sv.hole_id = h.id
		WHERE h.mine_id = ? AND h.dataset_id = ? AND h.deleted_at IS NULL
		GROUP BY h.id, h.hole_no
		HAVING count(sv.id) = 0 OR min(sv.depth) > 1e-6
		LIMIT ?`, maxIssuePerType, mineID, datasetID, maxIssuePerType)
	if err != nil {
		return nil, false, err
	}
	truncated = truncated || cut
	appendIssues(IssueSurveyMissing, "warn", "geo_hole", rows, "", "补测斜数据（首点深度 0，孔底一点），或确认采用直线轨迹")

	// ⑦ 体重缺失（样品无体重记录，且其岩性也没有岩性均值）
	rows, cut, err = s.queryIssues(ctx, `
		SELECT s.sample_no AS object_id, h.hole_no || ' ' || COALESCE(s.lith_code,'(无岩性)') AS location,
		       '样品无体重记录，岩性也无均值' AS detail
		FROM geo_sample s JOIN geo_hole h ON s.hole_id = h.id
		WHERE s.mine_id = ? AND s.dataset_id = ? AND s.deleted_at IS NULL
		  AND NOT EXISTS (SELECT 1 FROM geo_sample_density d WHERE d.sample_id = s.id)
		  AND NOT EXISTS (
		      SELECT 1 FROM geo_sample_density d2
		      WHERE d2.dataset_id = s.dataset_id AND d2.value_mode = 'lith_avg'
		        AND d2.lith_code IS NOT NULL AND d2.lith_code = s.lith_code)
		LIMIT ?`, maxIssuePerType, mineID, datasetID, maxIssuePerType)
	if err != nil {
		return nil, false, err
	}
	truncated = truncated || cut
	appendIssues(IssueNoDensity, "warn", "geo_sample", rows, "", "补体重实测值或岩性均值，否则吨位无法计算")

	// ⑧ 品位缺失（样品无任何品位行）
	rows, cut, err = s.queryIssues(ctx, `
		SELECT s.sample_no AS object_id, h.hole_no AS location, '样品没有任何品位记录' AS detail
		FROM geo_sample s JOIN geo_hole h ON s.hole_id = h.id
		WHERE s.mine_id = ? AND s.dataset_id = ? AND s.deleted_at IS NULL
		  AND NOT EXISTS (SELECT 1 FROM geo_sample_grade g WHERE g.sample_id = s.id)
		LIMIT ?`, maxIssuePerType, mineID, datasetID, maxIssuePerType)
	if err != nil {
		return nil, false, err
	}
	truncated = truncated || cut
	appendIssues(IssueGradeMissing, "warn", "geo_sample", rows, "", "补化验品位，否则该段无法参与圈矿与储量计算")

	// ⑨ 化验编号重复（提示级：可能是同一批化验被重复导入）
	rows, cut, err = s.queryIssues(ctx, `
		SELECT s.assay_no AS object_id, s.assay_no AS location,
		       count(*) || ' 个样品共用该化验编号' AS detail
		FROM geo_sample s
		WHERE s.mine_id = ? AND s.dataset_id = ? AND s.deleted_at IS NULL
		  AND s.assay_no IS NOT NULL AND s.assay_no <> ''
		GROUP BY s.assay_no HAVING count(*) > 1
		LIMIT ?`, maxIssuePerType, mineID, datasetID, maxIssuePerType)
	if err != nil {
		return nil, false, err
	}
	truncated = truncated || cut
	appendIssues(IssueAssayDuplicate, "info", "geo_sample", rows, "", "确认是否为同批化验的多次送检，非必改")

	// ⑩ 整孔无编录（既无样品也无岩性）——最容易被"体检 0 问题"掩盖的缺资料
	rows, cut, err = s.queryIssues(ctx, `
		SELECT h.hole_no AS object_id, h.hole_no AS location,
		       '孔深 ' || to_char(h.depth_max,'FM999999.000') || ' m，但无样品也无岩性分层' AS detail
		FROM geo_hole h
		WHERE h.mine_id = ? AND h.dataset_id = ? AND h.deleted_at IS NULL
		  AND NOT EXISTS (SELECT 1 FROM geo_sample s WHERE s.hole_id = h.id AND s.deleted_at IS NULL)
		  AND NOT EXISTS (SELECT 1 FROM geo_lithology_interval l WHERE l.hole_id = h.id)
		LIMIT ?`, maxIssuePerType, mineID, datasetID, maxIssuePerType)
	if err != nil {
		return nil, false, err
	}
	truncated = truncated || cut
	appendIssues(IssueNoLogging, "warn", "geo_hole", rows, "",
		"核对原始编录：原表缺失则书面记录；未编录孔不参与圈矿，边界外推须人工判断")

	// ⑪ 样品缺化验编号（可追溯性，不阻断计算）
	rows, cut, err = s.queryIssues(ctx, `
		SELECT s.sample_no AS object_id, h.hole_no AS location,
		       '样品无化验编号（' || to_char(s.depth_from,'FM999999.000') || '~' ||
		       to_char(s.depth_to,'FM999999.000') || ' m）' AS detail
		FROM geo_sample s JOIN geo_hole h ON s.hole_id = h.id
		WHERE s.mine_id = ? AND s.dataset_id = ? AND s.deleted_at IS NULL
		  AND (s.assay_no IS NULL OR btrim(s.assay_no) = '')
		LIMIT ?`, maxIssuePerType, mineID, datasetID, maxIssuePerType)
	if err != nil {
		return nil, false, err
	}
	truncated = truncated || cut
	appendIssues(IssueAssayMissing, "info", "geo_sample", rows, "",
		"化验编号是回溯化验单的唯一线索；拿不到时至少保留送样批次号")

	// ⑫ 某元素全部为 0（疑似未化验占位）— 这类"非空但无意义"的品位会让统计与圈矿全错
	rows, cut, err = s.queryIssues(ctx, `
		SELECT g.element_code AS object_id, g.element_code AS location,
		       count(*) || ' 条记录全部为 0，疑似未化验占位' AS detail
		FROM geo_sample_grade g
		WHERE g.mine_id = ? AND g.dataset_id = ?
		GROUP BY g.element_code
		HAVING count(*) > 0 AND count(*) FILTER (WHERE g.grade_value = 0) = count(*)
		LIMIT ?`, maxIssuePerType, mineID, datasetID, maxIssuePerType)
	if err != nil {
		return nil, false, err
	}
	truncated = truncated || cut
	appendIssues(IssueGradeZeroElem, "warn", "geo_sample_grade", rows, "",
		"确认该元素是否化验过：未化验就删掉，不要让 0 占位参与统计与圈矿")

	// ⑬ 轨迹含推算点（非实测）——不报出来，用户会把推算轨迹当成测斜成果
	rows, cut, err = s.queryIssues(ctx, `
		SELECT h.hole_no AS object_id, h.hole_no AS location,
		       '轨迹含 ' || count(*) || ' 个推算点（source=estimated）' AS detail
		FROM geo_hole h JOIN geo_hole_survey sv ON sv.hole_id = h.id
		WHERE h.mine_id = ? AND h.dataset_id = ? AND h.deleted_at IS NULL
		  AND sv.source = 'estimated'
		GROUP BY h.id, h.hole_no
		LIMIT ?`, maxIssuePerType, mineID, datasetID, maxIssuePerType)
	if err != nil {
		return nil, false, err
	}
	truncated = truncated || cut
	appendIssues(IssueSurveyInferred, "info", "geo_hole", rows, "",
		"推算点仅用于展示与完整性检查；储量报告与评审材料必须标注「轨迹为推算」")

	return out, truncated, nil
}

// queryIssues 跑一条检查 SQL，limit+1 判断是否被截断。
func (s *Service) queryIssues(ctx context.Context, sql string, limit int, args ...any) ([]issueRow, bool, error) {
	var rows []issueRow
	if err := s.repo.DB().WithContext(ctx).Raw(sql, args...).Scan(&rows).Error; err != nil {
		return nil, false, err
	}
	return rows, len(rows) >= limit, nil
}

// ===== 体检结果查询与清理 =====

// ListCheckBatches 体检批次列表。
func (s *Service) ListCheckBatches(ctx context.Context, mineID, datasetID int64) ([]CheckBatch, error) {
	return s.repo.CheckBatchList(ctx, mineID, datasetID, 20)
}

// CheckBatchDetail 批次详情（含问题清单）。
type CheckBatchDetail struct {
	Batch  *CheckBatch  `json:"batch"`
	Issues []CheckIssue `json:"issues"`
}

// GetCheckBatch 取批次详情。
func (s *Service) GetCheckBatch(ctx context.Context, mineID, id int64, level string) (*CheckBatchDetail, error) {
	b, err := s.repo.CheckBatchGet(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	issues, err := s.repo.CheckIssueList(ctx, id, level)
	if err != nil {
		return nil, err
	}
	return &CheckBatchDetail{Batch: b, Issues: issues}, nil
}

// IgnoreIssue 忽略一条问题（理由必填——忽略不是删除，要能追溯为什么不管它）。
func (s *Service) IgnoreIssue(ctx context.Context, mineID, userID, issueID int64, reason string) error {
	if len(reason) == 0 {
		return errs.New(errs.CodeBadParam, "忽略理由必填：忽略后该问题不再阻断算量，必须留下判断依据")
	}
	if len(reason) > 500 {
		return errs.New(errs.CodeBadParam, "忽略理由不超过 500 字")
	}
	ok, err := s.repo.CheckIssueIgnore(ctx, mineID, issueID, userID, reason)
	if err != nil {
		return err
	}
	if !ok {
		return errs.New(errs.CodeBadParam, "问题不存在、不属于该矿山，或已被忽略")
	}
	return nil
}

// HasBlockingIssue 判断数据集是否有未忽略的 error 级问题（供算量/出图前置拦截，BR-17）。
func (s *Service) HasBlockingIssue(ctx context.Context, datasetID int64) (bool, int, error) {
	return s.repo.CheckHasBlocking(ctx, datasetID)
}

var _ = time.Now
