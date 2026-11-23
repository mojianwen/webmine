// quality_service.go 数据质量报告（F-B14）。
//
// 六维评分全部用**一条聚合 SQL** 取数（不把样品表拉进内存），
// 评分逻辑在 pkg/calc/quality.go（纯函数，可单测）。
//
// 报告绑数据集版本：版本一变，旧报告置 is_stale（表 41 注释要求）。
package geo

import (
	"context"
	"encoding/json"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// QualityRunResult 生成质量报告的结果。
type QualityRunResult struct {
	ReportID   int64              `json:"reportId"`
	VersionID  int64              `json:"versionId"`
	Score      float64            `json:"score"`
	Dims       map[string]float64 `json:"dims"`
	Deductions []calc.Deduction   `json:"deductions"`
}

// QualityDetail 报告详情（dims/deductions 已反序列化）。
type QualityDetail struct {
	Report     *QualityReport     `json:"report"`
	Dims       map[string]float64 `json:"dims"`
	Deductions []calc.Deduction   `json:"deductions"`
}

// RunQualityReport 生成并落库一次质量报告。
func (s *Service) RunQualityReport(ctx context.Context, mineID, userID, datasetID int64) (*QualityRunResult, error) {
	if _, err := s.repo.DatasetGet(ctx, mineID, datasetID); err != nil {
		return nil, err
	}
	v, err := s.EnsureCurrentVersion(ctx, mineID, datasetID, userID)
	if err != nil {
		return nil, err
	}

	// 一条 SQL 取各维所需的全部分母与分子
	var agg struct {
		HoleCount         int     `gorm:"column:hole_count"`
		HoleWithDepth     int     `gorm:"column:hole_with_depth"`
		HoleWithSurvey    int     `gorm:"column:hole_with_survey"`
		HoleSurveyUsable  int     `gorm:"column:hole_survey_usable"`
		HoleWithLogging   int     `gorm:"column:hole_with_logging"`
		TotalDepth        float64 `gorm:"column:total_depth"`
		SampleCovBase     float64 `gorm:"column:sample_cov_base"`
		SampleTotalLen    float64 `gorm:"column:sample_total_len"`
		SampleCount       int     `gorm:"column:sample_count"`
		SampleWithGrade   int     `gorm:"column:sample_with_grade"`
		SampleGradeValid  int     `gorm:"column:sample_grade_valid"`
		SampleWithDensity int     `gorm:"column:sample_with_density"`
		SampleCompliant   int     `gorm:"column:sample_compliant"`
		InnerCheckCount   int     `gorm:"column:inner_check_count"`
		OuterCheckCount   int     `gorm:"column:outer_check_count"`
	}
	err = s.repo.DB().WithContext(ctx).Raw(`
		WITH h AS (
		    SELECT id, depth_max FROM geo_hole
		    WHERE mine_id = ? AND dataset_id = ? AND deleted_at IS NULL
		),
		sm AS (
		    SELECT s.id, s.hole_id, s.lith_code, s.depth_from, s.depth_to
		    FROM geo_sample s
		    WHERE s.mine_id = ? AND s.dataset_id = ? AND s.deleted_at IS NULL
		),
		sv AS (
		    SELECT sv.hole_id, count(*) AS cnt, min(sv.depth) AS first_depth,
		           count(*) FILTER (WHERE COALESCE(sv.source,'measured') = 'measured') AS measured_cnt
		    FROM geo_hole_survey sv
		    JOIN h ON h.id = sv.hole_id
		    GROUP BY sv.hole_id
		),
		-- 整元素全 0 的元素：这类"非空但无意义"的占位不算有效品位
		zero AS (
		    SELECT g.element_code
		    FROM geo_sample_grade g
		    WHERE g.mine_id = ? AND g.dataset_id = ?
		    GROUP BY g.element_code
		    HAVING count(*) > 0 AND count(*) FILTER (WHERE g.grade_value = 0) = count(*)
		)
		SELECT
		    (SELECT count(*) FROM h) AS hole_count,
		    (SELECT count(*) FROM h WHERE depth_max > 0) AS hole_with_depth,
		    -- 实测口径：真实测点 ≥2 且首点深度 0
		    (SELECT count(*) FROM h LEFT JOIN sv ON sv.hole_id = h.id
		      WHERE sv.measured_cnt >= 2 AND sv.first_depth <= 1e-6) AS hole_with_survey,
		    -- 可用口径：实测或推算，合计 ≥2 点
		    (SELECT count(*) FROM h LEFT JOIN sv ON sv.hole_id = h.id
		      WHERE sv.cnt >= 2 AND sv.first_depth <= 1e-6) AS hole_survey_usable,
		    (SELECT count(*) FROM h WHERE EXISTS (SELECT 1 FROM sm WHERE sm.hole_id = h.id)
		        OR EXISTS (SELECT 1 FROM geo_lithology_interval l
		                   WHERE l.hole_id = h.id AND l.mine_id = ? AND l.dataset_id = ?)) AS hole_with_logging,
		    (SELECT COALESCE(sum(depth_max),0) FROM h) AS total_depth,
		    -- 应采段 = 矿体段（ORE）岩性区间总长；无编录时为 0，评分层让该维退出
		    (SELECT COALESCE(sum(depth_to - depth_from),0) FROM geo_lithology_interval
		      WHERE mine_id = ? AND dataset_id = ? AND lith_code = 'ORE') AS sample_cov_base,
		    (SELECT COALESCE(sum(depth_to - depth_from),0) FROM sm) AS sample_total_len,
		    (SELECT count(*) FROM sm) AS sample_count,
		    (SELECT count(*) FROM sm WHERE EXISTS (
		        SELECT 1 FROM geo_sample_grade g WHERE g.sample_id = sm.id AND g.grade_value IS NOT NULL)) AS sample_with_grade,
		    -- 有效品位：有非空值，且该元素不是"全 0 占位"
		    (SELECT count(*) FROM sm WHERE EXISTS (
		        SELECT 1 FROM geo_sample_grade g
		        WHERE g.sample_id = sm.id AND g.grade_value IS NOT NULL
		          AND NOT EXISTS (SELECT 1 FROM zero z WHERE z.element_code = g.element_code))) AS sample_grade_valid,
		    -- 与 check.go 的 no_density 同口径：样品实测 / 岩性均值 / 全矿均值都算有体重
		    (SELECT count(*) FROM sm WHERE EXISTS (
		        SELECT 1 FROM geo_sample_density d
		        WHERE (d.sample_id = sm.id AND d.dataset_id = ?)
		          OR (d.dataset_id = ? AND d.value_mode = 'lith_avg'
		              AND d.lith_code IS NOT NULL AND d.lith_code = sm.lith_code)
		          OR (d.dataset_id = ? AND d.value_mode IN ('mine_avg','manual')))) AS sample_with_density,
		    (SELECT count(*) FROM sm JOIN h ON sm.hole_id = h.id
		      WHERE sm.depth_from < sm.depth_to AND sm.depth_from >= 0
		        AND sm.depth_to <= h.depth_max + 1e-6) AS sample_compliant,
		    (SELECT count(*) FROM geo_sample_check c
		      WHERE c.mine_id = ? AND c.dataset_id = ? AND c.check_type = 'internal') AS inner_check_count,
		    (SELECT count(*) FROM geo_sample_check c
		      WHERE c.mine_id = ? AND c.dataset_id = ? AND c.check_type = 'external') AS outer_check_count
	`, mineID, datasetID, // h
		mineID, datasetID, // sm
		mineID, datasetID, // zero
		mineID, datasetID, // hole_with_logging
		mineID, datasetID, // sample_cov_base
		datasetID, datasetID, datasetID, // sample_with_density
		mineID, datasetID, // inner_check
		mineID, datasetID).Scan(&agg).Error // outer_check
	if err != nil {
		return nil, err
	}

	score := calc.QualityScore(calc.QualityInput{
		HoleCount:         agg.HoleCount,
		HoleWithDepth:     agg.HoleWithDepth,
		HoleWithSurvey:    agg.HoleWithSurvey,
		HoleSurveyUsable:  agg.HoleSurveyUsable,
		HoleWithLogging:   agg.HoleWithLogging,
		TotalDepth:        agg.TotalDepth,
		SampleCovBase:     agg.SampleCovBase,
		SampleTotalLen:    agg.SampleTotalLen,
		SampleCount:       agg.SampleCount,
		SampleWithGrade:   agg.SampleWithGrade,
		SampleGradeValid:  agg.SampleGradeValid,
		SampleWithDensity: agg.SampleWithDensity,
		SampleCompliant:   agg.SampleCompliant,
		InnerCheckCount:   agg.InnerCheckCount,
		OuterCheckCount:   agg.OuterCheckCount,
		ExtraProvided:     true,
	})

	dimsJSON, _ := json.Marshal(score.Dims)
	dedJSON, _ := json.Marshal(score.Deductions)

	// 挂上最近一次体检批次（可空）
	var checkBatchID *int64
	if list, e := s.repo.CheckBatchList(ctx, mineID, datasetID, 1); e == nil && len(list) > 0 {
		checkBatchID = &list[0].ID
	}

	report := &QualityReport{
		MineID: mineID, DatasetID: datasetID, DatasetVersionID: v.ID,
		CheckBatchID: checkBatchID,
		Score:        score.Score,
		Dims:         dimsJSON,
		Deductions:   dedJSON,
		CreatedBy:    userID,
	}
	if err := s.repo.QualityReportInsert(ctx, report); err != nil {
		return nil, err
	}
	return &QualityRunResult{
		ReportID: report.ID, VersionID: v.ID,
		Score: score.Score, Dims: score.Dims, Deductions: score.Deductions,
	}, nil
}

// ListQualityReports 报告列表。
func (s *Service) ListQualityReports(ctx context.Context, mineID, datasetID int64) ([]QualityReport, error) {
	if _, err := s.repo.DatasetGet(ctx, mineID, datasetID); err != nil {
		return nil, err
	}
	return s.repo.QualityReportList(ctx, mineID, datasetID)
}

// GetQualityReport 报告详情。
func (s *Service) GetQualityReport(ctx context.Context, mineID, id int64) (*QualityDetail, error) {
	r, err := s.repo.QualityReportGet(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	var dims map[string]float64
	var deds []calc.Deduction
	if len(r.Dims) > 0 {
		if e := json.Unmarshal(r.Dims, &dims); e != nil {
			return nil, errs.New(errs.CodeInternal, "质量报告 dims 数据损坏")
		}
	}
	if len(r.Deductions) > 0 {
		_ = json.Unmarshal(r.Deductions, &deds)
	}
	return &QualityDetail{Report: r, Dims: dims, Deductions: deds}, nil
}
