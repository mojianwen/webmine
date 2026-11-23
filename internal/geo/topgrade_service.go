// topgrade_service.go 特高品位处理（F-B10 / ALG-07）。
//
// 三件事：① 方案 CRUD；② 预演（只算不写，给用户看前后对照）；③ 应用（写新版本）。
//
// 应用时必须遵守（ALG-07）：
//   - grade_raw 永久保留原值，只改 grade_value / topgrade_mode / is_processed / process_note；
//   - separate / exclude 的 grade_value **不清空**（报告要能打印原值）；
//   - 处理结果落在**新数据集版本**上（C5：一个版本只能有一套生效方案）；
//   - 处理必须早于组合样（C4），应用后提示用户重跑组合。
package geo

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// TopgradeSchemeCreate 建方案入参。
type TopgradeSchemeCreate struct {
	DatasetID      int64    `json:"datasetId"`
	Code           string   `json:"code"`
	Name           string   `json:"name"`
	ElementCode    string   `json:"elementCode"`
	Method         string   `json:"method"`
	Percentile     *float64 `json:"percentile"`
	Multiple       *float64 `json:"multiple"`
	ThresholdValue *float64 `json:"thresholdValue"`
	ProcessMode    string   `json:"processMode"`
}

// CreateTopgradeScheme 建特高品位方案。
func (s *Service) CreateTopgradeScheme(ctx context.Context, mineID, userID int64, in TopgradeSchemeCreate) (*TopgradeScheme, error) {
	if _, err := s.repo.DatasetGet(ctx, mineID, in.DatasetID); err != nil {
		return nil, err
	}
	if e := ValidateTopgradeScheme(in.Method, in.ProcessMode, in.Code, in.Name, in.ElementCode,
		in.Multiple, in.Percentile, in.ThresholdValue); e != nil {
		return nil, e
	}
	threshold := 0.0
	if in.ThresholdValue != nil {
		threshold = *in.ThresholdValue
	}
	scheme := &TopgradeScheme{
		MineID:         mineID,
		DatasetID:      in.DatasetID,
		Code:           in.Code,
		Name:           in.Name,
		ElementCode:    in.ElementCode,
		Method:         in.Method,
		Percentile:     in.Percentile,
		Multiple:       in.Multiple,
		ThresholdValue: threshold,
		ProcessMode:    in.ProcessMode,
		CreatedBy:      userID,
	}
	if err := s.repo.TopgradeSchemeInsert(ctx, scheme); err != nil {
		return nil, WrapUniqueViolation(err, errs.CodeCodeDup, "方案编码在数据集内已存在")
	}
	return scheme, nil
}

// ListTopgradeSchemes 方案列表。
func (s *Service) ListTopgradeSchemes(ctx context.Context, mineID, datasetID int64) ([]TopgradeScheme, error) {
	return s.repo.TopgradeSchemeList(ctx, mineID, datasetID)
}

// topgradeInputs 一次取数的全部上下文（含留痕所需的"处理前"快照）。
type topgradeInputs struct {
	scheme     *TopgradeScheme
	items      []calc.TopgradeItem
	gradeIDs   []int64
	sampleNos  []string
	beforeVal  []*float64
	beforeMode []*string
}

// topgradeLoad 读取方案 + 该元素的样品数据（按孔、深度排序）。
//
// 顺带把 grade_value / topgrade_mode 的"处理前值"一并取出：变更留痕要求 before 是
// 真实旧值，而不是用 grade_raw 猜——被处理过两次时二者并不相等。
func (s *Service) topgradeLoad(ctx context.Context, mineID, schemeID int64) (*topgradeInputs, error) {
	scheme, err := s.repo.TopgradeSchemeGet(ctx, mineID, schemeID)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		GradeID    int64    `gorm:"column:grade_id"`
		SampleNo   string   `gorm:"column:sample_no"`
		Length     float64  `gorm:"column:length"`
		GradeRaw   *float64 `gorm:"column:grade_raw"`
		GradeValue *float64 `gorm:"column:grade_value"`
		Mode       *string  `gorm:"column:topgrade_mode"`
	}
	err = s.repo.DB().WithContext(ctx).Raw(`
		SELECT g.id AS grade_id,
		       s.sample_no,
		       (s.depth_to - s.depth_from) AS length,
		       g.grade_raw, g.grade_value, g.topgrade_mode
		FROM geo_sample_grade g
		JOIN geo_sample s ON g.sample_id = s.id
		WHERE g.mine_id = ? AND g.dataset_id = ? AND g.element_code = ?
		  AND s.deleted_at IS NULL
		ORDER BY s.hole_id, s.depth_from`, mineID, scheme.DatasetID, scheme.ElementCode).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	in := &topgradeInputs{
		scheme:     scheme,
		items:      make([]calc.TopgradeItem, 0, len(rows)),
		gradeIDs:   make([]int64, 0, len(rows)),
		sampleNos:  make([]string, 0, len(rows)),
		beforeVal:  make([]*float64, 0, len(rows)),
		beforeMode: make([]*string, 0, len(rows)),
	}
	for _, r := range rows {
		in.items = append(in.items, calc.TopgradeItem{SampleID: r.GradeID, Length: r.Length, GradeRaw: r.GradeRaw})
		in.gradeIDs = append(in.gradeIDs, r.GradeID)
		in.sampleNos = append(in.sampleNos, r.SampleNo)
		in.beforeVal = append(in.beforeVal, r.GradeValue)
		in.beforeMode = append(in.beforeMode, r.Mode)
	}
	return in, nil
}

// TopgradePreview 预演：只算不写，返回前后统计对照。
func (s *Service) TopgradePreview(ctx context.Context, mineID, schemeID int64) (*calc.TopgradeResult, error) {
	in, err := s.topgradeLoad(ctx, mineID, schemeID)
	if err != nil {
		return nil, err
	}
	if len(in.items) == 0 {
		return nil, errs.New(errs.CodeTopgradeNone,
			fmt.Sprintf("元素 %s 在该数据集中没有任何品位数据，无法处理", in.scheme.ElementCode))
	}
	return s.runTopgrade(in.scheme, in.items)
}

// ApplyTopgrade 应用处理：写新版本 + 回写 grade_value/topgrade_mode + 记录前后统计。
func (s *Service) ApplyTopgrade(ctx context.Context, mineID, userID, schemeID int64) (*TopgradeApplyResult, error) {
	in, err := s.topgradeLoad(ctx, mineID, schemeID)
	if err != nil {
		return nil, err
	}
	if len(in.items) == 0 {
		return nil, errs.New(errs.CodeTopgradeNone,
			fmt.Sprintf("元素 %s 在该数据集中没有任何品位数据，无法处理", in.scheme.ElementCode))
	}
	scheme := in.scheme
	res, err := s.runTopgrade(scheme, in.items)
	if err != nil {
		// 算例异常码：比例超限 → 40032；均值未降 → 40036
		msg := err.Error()
		if strings.Contains(msg, "超过 10%") {
			return nil, errs.New(errs.CodeTopgradeRatio, msg).Wrap(err)
		}
		return nil, errs.New(errs.CodeTopgradeNone, msg).Wrap(err)
	}

	// 新版本 + 批量写 + 回写方案，同一事务
	var newVersionID int64
	beforeJSON, _ := json.Marshal(res.BeforeStats)
	afterJSON, _ := json.Marshal(res.AfterStats)

	txErr := s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		maxNo, e := s.repo.VersionNextNo(ctx, tx, scheme.DatasetID)
		if e != nil {
			return e
		}
		nv := &DatasetVersion{
			MineID:      mineID,
			DatasetID:   scheme.DatasetID,
			VersionNo:   maxNo,
			Summary:     []byte(fmt.Sprintf(`{"topgrade":{"schemeId":%d,"element":%q,"affected":%d}}`, scheme.ID, scheme.ElementCode, res.AffectedCount)),
			Note:        fmt.Sprintf("特高品位处理：%s（%s，影响 %d 个样品）", scheme.Name, scheme.ProcessMode, res.AffectedCount),
			Status:      "committed",
			CommittedBy: userID,
		}
		if e := s.repo.VersionInsert(ctx, tx, nv); e != nil {
			return e
		}
		newVersionID = nv.ID

		if e := s.bulkUpdateGrades(ctx, tx, res.Items, in.gradeIDs); e != nil {
			return e
		}
		// 留痕：只记真正被处理的样品（未触发的样品没有变化，记进去只会污染 diff）
		cs := newChangeSet(mineID, scheme.DatasetID, nv.ID, userID)
		for i, r := range res.Items {
			if i >= len(in.sampleNos) || !r.IsProcessed {
				continue
			}
			before := map[string]any{
				"grade_value":   ptrNum6(in.beforeVal[i]),
				"topgrade_mode": strOrNil(in.beforeMode[i]),
				"is_processed":  false,
			}
			after := map[string]any{
				"grade_value":   ptrNum6(r.GradeValue),
				"topgrade_mode": strOrNil(r.TopgradeMode),
				"is_processed":  true,
			}
			cs.recordUpdate(TblGrade, compoundKey(in.sampleNos[i], scheme.ElementCode), before, after)
		}
		if e := s.flushChanges(ctx, tx, cs); e != nil {
			return e
		}
		// 水位补齐：新版本必须"改到它自己产生的最后一条变更"，否则区间重放会漏
		var maxSeq int64
		if e := tx.WithContext(ctx).Raw(
			`SELECT COALESCE(MAX(id),0) FROM geo_dataset_change WHERE dataset_id = ?`,
			scheme.DatasetID).Scan(&maxSeq).Error; e != nil {
			return e
		}
		nv.ChangeSeq = maxSeq
		if e := s.repo.VersionSetChangeSeq(ctx, tx, nv.ID, maxSeq); e != nil {
			return e
		}
		if e := s.repo.DatasetSetCurrentVersion(ctx, tx, scheme.DatasetID, nv.ID); e != nil {
			return e
		}
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}

	if err := s.repo.TopgradeSchemeUpdateResult(ctx, scheme.ID, res.AffectedCount,
		res.GCap, beforeJSON, afterJSON, newVersionID); err != nil {
		return nil, err
	}
	// 版本变更 → 旧质量报告置过期
	_ = s.repo.QualityReportMarkStale(ctx, scheme.DatasetID)

	return &TopgradeApplyResult{
		SchemeID:      scheme.ID,
		VersionID:     newVersionID,
		AffectedCount: res.AffectedCount,
		GCap:          res.GCap,
		BeforeStats:   res.BeforeStats,
		AfterStats:    res.AfterStats,
	}, nil
}

// TopgradeApplyResult 应用结果。
type TopgradeApplyResult struct {
	SchemeID      int64           `json:"schemeId"`
	VersionID     int64           `json:"versionId"`
	AffectedCount int             `json:"affectedCount"`
	GCap          float64         `json:"gCap"`
	BeforeStats   calc.GradeStats `json:"beforeStats"`
	AfterStats    calc.GradeStats `json:"afterStats"`
}

// runTopgrade 把 DB 方案转成算法入参并执行。
func (s *Service) runTopgrade(scheme *TopgradeScheme, items []calc.TopgradeItem) (*calc.TopgradeResult, error) {
	p := calc.TopgradeScheme{
		Method:      scheme.Method,
		ProcessMode: scheme.ProcessMode,
	}
	if scheme.Multiple != nil {
		p.Multiple = *scheme.Multiple
	}
	if scheme.Percentile != nil {
		p.Percentile = *scheme.Percentile
	}
	if scheme.ThresholdValue > 0 {
		p.ThresholdValue = scheme.ThresholdValue
	}
	return calc.Topgrade(p, items)
}

// bulkUpdateGrades 批量回写品位处理结果（VALUES 分片，避免逐行往返）。
//
// 只改 4 列，grade_raw 一律不动（ALG-07 C1：原值永久保留可回溯）。
func (s *Service) bulkUpdateGrades(ctx context.Context, tx *gorm.DB, results []calc.TopgradeItemResult, gradeIDs []int64) error {
	const chunk = 500
	for start := 0; start < len(results); start += chunk {
		end := start + chunk
		if end > len(results) {
			end = len(results)
		}
		part := results[start:end]

		var sb strings.Builder
		sb.WriteString(`UPDATE geo_sample_grade AS g SET
			grade_value = v.val, topgrade_mode = v.mode,
			is_processed = v.processed, process_note = v.note
			FROM (VALUES `)
		args := make([]any, 0, len(part)*5)
		for i, r := range part {
			if i > 0 {
				sb.WriteString(",")
			}
			base := i*5 + 1
			sb.WriteString(fmt.Sprintf("($%d::bigint,$%d::numeric,$%d::varchar,$%d::boolean,$%d::text)",
				base, base+1, base+2, base+3, base+4))

			var val any
			if r.GradeValue != nil {
				val = *r.GradeValue
			}
			var mode any
			if r.TopgradeMode != nil {
				mode = *r.TopgradeMode
			}
			var note any
			if r.ProcessNote != "" {
				note = r.ProcessNote
			}
			args = append(args, r.SampleID, val, mode, r.IsProcessed, note)
		}
		sb.WriteString(`) AS v(id, val, mode, processed, note) WHERE g.id = v.id`)

		if err := tx.WithContext(ctx).Exec(sb.String(), args...).Error; err != nil {
			return fmt.Errorf("批量回写品位失败（第 %d~%d 条）：%w", start+1, end, err)
		}
	}
	return nil
}

// ===== 方案校验（纯函数，见 validate.go 的约定）=====

// ValidateTopgradeScheme 校验特高品位方案参数（ALG-07 输入校验表）。
func ValidateTopgradeScheme(method, processMode, code, name, element string,
	multiple, percentile, threshold *float64) *errs.Error {
	if strings.TrimSpace(code) == "" || len(code) > 32 {
		return errBadParam("方案编码必填且不超过 32 位")
	}
	if strings.TrimSpace(name) == "" || len(name) > 128 {
		return errBadParam("方案名称必填且不超过 128 位")
	}
	if !elementCodePattern.MatchString(element) {
		return errBadParam("目标元素代号不合法（字母开头，字母数字，≤16 位）")
	}
	switch method {
	case "multiple":
		if multiple == nil {
			return errBadParam("均值倍数法必须填 multiple")
		}
		if *multiple < 2 || *multiple > 20 {
			return errs.New(errs.CodeTopgradeRatio,
				fmt.Sprintf("均值倍数必须在 2~20 之间（当前 %.2f）", *multiple))
		}
	case "percentile":
		if percentile == nil {
			return errBadParam("分位数法必须填 percentile")
		}
		if *percentile < 90 || *percentile > 99.9 {
			return errs.New(errs.CodeTopgradeRatio,
				fmt.Sprintf("分位数阈值必须在 90~99.9 之间（当前 %.2f）", *percentile))
		}
	case "fixed":
		if threshold == nil || *threshold <= 0 {
			return errBadParam("固定阈值法必须填大于 0 的 thresholdValue")
		}
	default:
		return errBadParam("识别方法必须是 multiple / percentile / fixed")
	}
	switch processMode {
	case "none", "truncate", "replace_neighbor", "distance_weighted", "separate", "exclude":
	default:
		return errBadParam("处理手法必须是 none/truncate/replace_neighbor/distance_weighted/separate/exclude")
	}
	return nil
}
