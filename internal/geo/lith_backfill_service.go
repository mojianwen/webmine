// lith_backfill_service.go 岩性代号补全（数据完善）：岩性段 → 样品。
//
// 为什么需要（真实事故链）：
//
//	3DMine 的岩性页签只有「从/至/描述」，化验页签没有岩性列 → 导入后
//	geo_lithology_interval.lith_code 与 geo_sample.lith_code 全空 →
//	体检第 ⑦ 条（体重缺失）里的 `d2.lith_code = s.lith_code` 遇 NULL 永不成立，
//	于是每个样品都报「样品无体重记录，岩性也无均值」，500 条刷屏且看不出第一因。
//
// 两件事，且都不覆盖人工成果：
//  1. 岩性段按描述归一到岩性字典代号（矿体→ORE、岩石→WASTE…）；
//  2. 样品按「与岩性段重叠最长」取代号（跨段取长边，并列取浅段并标复核）。
//
// 两个入口共用同一内核 applyLithBackfill：
//   - ImportWorkbook：整簿导入末尾自动补全（岩性页签排在样品之后，必须等全部导完）；
//   - BackfillLith：手动/脚本入口，默认 dryRun=true，用于历史数据修复。
//
// 落库在单事务内完成，overwrite=false 时只填空值，重复执行影响 0 行。
package geo

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// maxLithBackfillSamples 结果里最多回传多少条样品明细（前端表格展示用）。
const maxLithBackfillSamples = 50

// LithBackfillRequest 补全岩性代号的请求。
type LithBackfillRequest struct {
	// DryRun 默认 true：只统计不落库。执行必须显式传 false。
	DryRun *bool `json:"dryRun"`
	// DescToCode 覆盖/补充内置的描述→代号映射；值为空串表示"该描述暂不映射"。
	DescToCode map[string]string `json:"descToCode"`
	// Overwrite 是否覆盖已有代号（默认 false，只补空值）。
	Overwrite bool `json:"overwrite"`
}

// lithBackfillOpts 内核参数（导入流程与手动入口的公共形状）。
type lithBackfillOpts struct {
	dryRun     bool
	overwrite  bool
	descToCode map[string]string
}

// LithBackfillSample 单个样品的处理明细。
type LithBackfillSample struct {
	SampleNo  string  `json:"sampleNo"`
	HoleNo    string  `json:"holeNo"`
	DepthFrom float64 `json:"depthFrom"`
	DepthTo   float64 `json:"depthTo"`
	Code      string  `json:"code"`
	Straddle  bool    `json:"straddle"` // 跨岩性界面，按重叠最长取值
	Tie       bool    `json:"tie"`      // 并列最长且代号不同，建议人工复核
	Action    string  `json:"action"`   // fill / skip / no_segment
}

// LithBackfillResult 补全结果（dryRun 时为"将发生"的统计）。
type LithBackfillResult struct {
	DryRun    bool  `json:"dryRun"`
	DatasetID int64 `json:"datasetId"`

	// Skipped/SkipReason：数据集没有岩性分层时的"跳过"标记。
	// 整簿导入会调这个内核——工作簿里没有岩性页签是正常情况，不能因此让导入失败。
	Skipped    bool   `json:"skipped"`
	SkipReason string `json:"skipReason,omitempty"`

	IntervalTotal   int            `json:"intervalTotal"`
	IntervalMissing int            `json:"intervalMissing"` // 执行前缺代号的段数
	IntervalFilled  int            `json:"intervalFilled"`  // 补上（或将补上）的段数
	UnmappedDesc    map[string]int `json:"unmappedDesc"`    // 映射不出代号的描述及段数

	SampleTotal     int `json:"sampleTotal"`     // 参与判断的样品数
	SampleFilled    int `json:"sampleFilled"`    // 回填（或将回填）的样品数
	SampleSkipped   int `json:"sampleSkipped"`   // 已有代号、未覆盖
	SampleNoSegment int `json:"sampleNoSegment"` // 没有任何可用岩性段覆盖
	SampleStraddle  int `json:"sampleStraddle"`  // 跨段样品数
	SampleTie       int `json:"sampleTie"`       // 并列冲突数（需复核）

	Samples   []LithBackfillSample `json:"samples"`
	Truncated bool                 `json:"truncated"`
}

// BackfillLith 手动入口：补全某数据集的岩性代号（岩性段 + 样品）。
//
// 默认干跑；没有岩性分层时给 40006 并引导先导岩性表（与内核的 Skipped 区分开，
// 手动点按钮却什么也没发生时，必须说清为什么）。
func (s *Service) BackfillLith(ctx context.Context, mineID, datasetID int64, in LithBackfillRequest) (*LithBackfillResult, error) {
	dryRun := true
	if in.DryRun != nil {
		dryRun = *in.DryRun
	}
	res, err := s.applyLithBackfill(ctx, mineID, datasetID, lithBackfillOpts{
		dryRun:     dryRun,
		overwrite:  in.Overwrite,
		descToCode: in.DescToCode,
	})
	if err != nil {
		return nil, err
	}
	if res.Skipped {
		return nil, errs.New(errs.CodeImportUnsup, res.SkipReason)
	}
	return res, nil
}

// applyLithBackfill 补全内核：解析段代号 → 按区间回填样品 → 单事务落库。
//
// 没有岩性分层时返回 Skipped 而不是错误：整簿导入的工作簿可能本来就没有岩性页签，
// 那是数据形态问题，不是导入失败。需要报错的场景由调用方（BackfillLith）翻译。
func (s *Service) applyLithBackfill(ctx context.Context, mineID, datasetID int64, opts lithBackfillOpts) (*LithBackfillResult, error) {
	ds, err := s.repo.DatasetGet(ctx, mineID, datasetID)
	if err != nil {
		return nil, err
	}
	if ds.DatasetType != "drillhole" {
		return nil, errBadParam("只有钻孔库（drillhole）需要补全岩性代号")
	}

	intervals, err := s.repo.LithologyByDataset(ctx, ds.ID)
	if err != nil {
		return nil, err
	}
	if len(intervals) == 0 {
		return &LithBackfillResult{
			DryRun: opts.dryRun, DatasetID: ds.ID,
			Skipped: true,
			SkipReason: "该数据集还没有岩性分层数据，无法据此回填样品岩性；" +
				"请先导入「岩性表」页签",
		}, nil
	}

	res := &LithBackfillResult{
		DryRun: opts.dryRun, DatasetID: ds.ID,
		IntervalTotal: len(intervals),
		UnmappedDesc:  map[string]int{},
	}

	// ① 段的代号：内存解析出"有效代号"，同时攒待更新清单（按代号分组批量写）。
	segByHole := make(map[int64][]LithSegment, len(intervals))
	pendingInterval := map[string][]int64{}
	for i := range intervals {
		it := &intervals[i]
		existing := ""
		if it.LithCode != nil {
			existing = cleanCell(*it.LithCode)
		}
		if existing == "" {
			res.IntervalMissing++
		}
		code := existing
		// overwrite 时即使有代号也重新推导；推导失败则保留原值，绝不写空。
		if code == "" || opts.overwrite {
			desc := ""
			if it.LithDesc != nil {
				desc = cleanCell(*it.LithDesc)
			}
			if c, ok := ResolveLithCode(desc, opts.descToCode); ok {
				code = c
				if c != existing {
					pendingInterval[c] = append(pendingInterval[c], it.ID)
				}
			} else if desc != "" {
				res.UnmappedDesc[desc]++
			}
		}
		segByHole[it.HoleID] = append(segByHole[it.HoleID], LithSegment{
			ID: it.ID, From: it.DepthFrom, To: it.DepthTo, Code: code,
		})
	}
	res.IntervalFilled = countIDs(pendingInterval)

	// ② 样品：按重叠最长取所在岩性段的代号。
	samples, err := s.repo.SamplesForLithFill(ctx, ds.ID)
	if err != nil {
		return nil, err
	}
	holeNos, err := s.repo.HoleNosByDataset(ctx, ds.ID)
	if err != nil {
		return nil, err
	}
	pendingSample := map[string][]int64{}
	res.SampleTotal = len(samples)
	for i := range samples {
		sm := &samples[i]
		existing := ""
		if sm.LithCode != nil {
			existing = cleanCell(*sm.LithCode)
		}
		if existing != "" && !opts.overwrite {
			res.SampleSkipped++
			res.addSample(holeNos, *sm, existing, false, false, "skip")
			continue
		}
		pick := PickLithSegment(sm.DepthFrom, sm.DepthTo, segByHole[sm.HoleID])
		if !pick.OK {
			res.SampleNoSegment++
			res.addSample(holeNos, *sm, "", pick.Straddle, pick.Tie, "no_segment")
			continue
		}
		pendingSample[pick.Code] = append(pendingSample[pick.Code], sm.ID)
		res.SampleFilled++
		if pick.Straddle {
			res.SampleStraddle++
		}
		if pick.Tie {
			res.SampleTie++
		}
		res.addSample(holeNos, *sm, pick.Code, pick.Straddle, pick.Tie, "fill")
	}

	if opts.dryRun || (res.IntervalFilled == 0 && res.SampleFilled == 0) {
		return res, nil
	}

	// ③ 落库：段与样品同一事务，任一步失败整体回滚。
	txErr := s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		n, err := s.repo.LithFillIntervalCodes(ctx, tx, pendingInterval, opts.overwrite)
		if err != nil {
			return err
		}
		res.IntervalFilled = int(n)
		m, err := s.repo.LithFillSampleCodes(ctx, tx, pendingSample, opts.overwrite)
		if err != nil {
			return err
		}
		res.SampleFilled = int(m)
		return nil
	})
	if txErr != nil {
		return nil, errs.New(errs.CodeImportUnsup, fmt.Sprintf("补全岩性代号失败，已回滚：%v", txErr))
	}
	return res, nil
}

// addSample 记一条明细（超过上限就只置 Truncated，不再增长切片）。
func (r *LithBackfillResult) addSample(holeNos map[int64]string, sm Sample, code string, straddle, tie bool, action string) {
	if len(r.Samples) >= maxLithBackfillSamples {
		r.Truncated = true
		return
	}
	r.Samples = append(r.Samples, LithBackfillSample{
		SampleNo:  sm.SampleNo,
		HoleNo:    holeNos[sm.HoleID],
		DepthFrom: sm.DepthFrom,
		DepthTo:   sm.DepthTo,
		Code:      code,
		Straddle:  straddle,
		Tie:       tie,
		Action:    action,
	})
}

// countIDs 统计分组里的 id 总数。
func countIDs(byCode map[string][]int64) int {
	n := 0
	for _, ids := range byCode {
		n += len(ids)
	}
	return n
}
