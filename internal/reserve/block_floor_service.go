// block_floor_service.go 块段底板高程回填（B-06）。
//
// 三维棱柱的竖向定位需要「底板高程」。原先唯一来源是 prj_level.elevation（中段标高），
// 而块段本来就允许不经中段、直接由矿段生成——实测 prj_level 全表 0 行，于是所有块段
// 都落进「未定位层」，三维里根本画不出来。
//
// 回填按三级优先，每一级都必须说得出「这个高程是怎么来的」：
//
//  1. manual   人工填的，默认永不自动覆盖
//  2. level    中段标高（设计资料，最权威）
//  3. segment  矿段推算：顶板 = 孔口 Z − 段起点深度，底板 = 顶板 − 垂直厚度
//
// 三级都给不出时**保持 NULL**，并逐块返回跳过原因。理由写在迁移 0021 的注释里：
// 宁可空着让三维报 issue，也不要用全场平均值把「猜的」和「算的」混成一样——
// 混完之后画面里是一片整齐的方块，谁也看不出哪一块是猜的。
//
// 一个刻意的设计：中段与矿段两级都有值时，按 level 取值，但两者差超过 20 m 就报警告。
// 这类偏差通常意味着「块段挂错了中段」或「矿段深度与中段不匹配」，是量级级的错误，
// 但它不会让任何计算失败——只有主动比一次才看得见。
package reserve

import (
	"context"
	"fmt"
	"math"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// 底板高程来源（与 ck_block_floor_source 的白名单逐字一致）。
const (
	FloorFromLevel   = "level"
	FloorFromSegment = "segment"
	FloorFromManual  = "manual"
)

// levelSegmentTolerance 中段标高与矿段推算底板的合理差（m）。
//
// 20 m 约等于一个中段高度的一半：小于它多半是矿体倾角造成的正常差异，
// 大于它基本就是挂错中段或深度搞错了。
const levelSegmentTolerance = 20.0

// FillFloorRequest 底板高程回填请求。
type FillFloorRequest struct {
	ProjectID int64 `json:"projectId"`
	// OverwriteManual 连人工填的一起重算。默认 false——人工值往往是因为自动推算不准才填的，
	// 一次「回填」把它抹掉，等于把唯一的可信值换成推算值。
	OverwriteManual bool `json:"overwriteManual"`
	// DryRun 只算不写，先看统计与逐块原因再决定要不要落库。
	DryRun bool `json:"dryRun"`
}

// FillFloorItem 一块的回填结果（跳过时 Reason 说明卡在哪一级）。
type FillFloorItem struct {
	BlockID        int64    `json:"blockId"`
	BlockNo        string   `json:"blockNo"`
	FloorElevation *float64 `json:"floorElevation"`
	Source         string   `json:"source,omitempty"`
	Skipped        bool     `json:"skipped"`
	Reason         string   `json:"reason,omitempty"`
}

// FillFloorResult 回填统计。
//
// 计数分得细是故意的：只报「成功 N 个」时，用户无法判断「剩下 3 个为什么没填」。
type FillFloorResult struct {
	ProjectID   int64           `json:"projectId"`
	Total       int             `json:"total"`
	Filled      int             `json:"filled"`
	FromLevel   int             `json:"fromLevel"`
	FromSegment int             `json:"fromSegment"`
	KeptManual  int             `json:"keptManual"`
	Skipped     int             `json:"skipped"`
	DryRun      bool            `json:"dryRun"`
	Items       []FillFloorItem `json:"items"`
	Warnings    []string        `json:"warnings"`
}

// FillBlockFloor 按三级优先回填块段底板高程（B-06）。
//
// 幂等：重复调用得到同样的结果，只有 manual 行（未要求覆盖时）保持不变。
// 因此可以放心在「中段调整后」「矿段重圈后」再跑一次。
func (s *Service) FillBlockFloor(ctx context.Context, mineID, userID int64, in FillFloorRequest) (*FillFloorResult, error) {
	if in.ProjectID <= 0 {
		return nil, errBadParam("必须指定储量项目（projectId）")
	}
	ok, err := s.repo.ProjectExists(ctx, mineID, in.ProjectID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errs.New(errs.CodeBadParam, "储量项目不存在或不属于该矿山")
	}

	rows, err := s.repo.BlockFloorRows(ctx, mineID, in.ProjectID)
	if err != nil {
		return nil, err
	}

	out := &FillFloorResult{
		ProjectID: in.ProjectID, Total: len(rows), DryRun: in.DryRun,
		Items: make([]FillFloorItem, 0, len(rows)), Warnings: []string{},
	}

	// 先全部算出来，再统一落库：dryRun 只看 Items，落库失败时 Items 也能告诉用户
	// 「本应写成什么」，排查时不用重跑一遍推算。
	type plan struct {
		blockID int64
		floor   float64
		source  string
	}
	plans := make([]plan, 0, len(rows))

	for _, row := range rows {
		item := FillFloorItem{BlockID: row.ID, BlockNo: row.BlockNo}

		// ① 人工值：默认保留
		if row.FloorSource != nil && *row.FloorSource == FloorFromManual && !in.OverwriteManual {
			out.KeptManual++
			item.FloorElevation = row.FloorElevation
			item.Source = FloorFromManual
			item.Reason = "人工填写的底板高程，未覆盖（需要覆盖请传 overwriteManual=true）"
			out.Items = append(out.Items, item)
			continue
		}

		// ② 矿段推算值先算出来（即使最终用中段，也留着做交叉比对）
		var segFloor *float64
		if row.CollarZ != nil && row.DepthFrom != nil && row.ThicknessVert != nil && *row.ThicknessVert > 0 {
			v := round3(*row.CollarZ - *row.DepthFrom - *row.ThicknessVert)
			segFloor = &v
		}

		// ③ 中段优先
		if row.LevelElevation != nil {
			floor := round3(*row.LevelElevation)
			item.FloorElevation = &floor
			item.Source = FloorFromLevel
			if segFloor != nil && math.Abs(floor-*segFloor) > levelSegmentTolerance {
				out.Warnings = append(out.Warnings, fmt.Sprintf(
					"块段 %s：中段标高 %.2f 与矿段推算底板 %.2f 相差 %.1f m（已采用中段标高），请核对是否挂错中段",
					row.BlockNo, floor, *segFloor, math.Abs(floor-*segFloor)))
			}
			plans = append(plans, plan{blockID: row.ID, floor: floor, source: FloorFromLevel})
			out.FromLevel++
			out.Items = append(out.Items, item)
			continue
		}

		// ④ 矿段推算
		if segFloor != nil {
			item.FloorElevation = segFloor
			item.Source = FloorFromSegment
			plans = append(plans, plan{blockID: row.ID, floor: *segFloor, source: FloorFromSegment})
			out.FromSegment++
			out.Items = append(out.Items, item)
			continue
		}

		// ⑤ 给不出：把卡点说清楚
		item.Skipped = true
		item.Reason = skipReason(row)
		out.Skipped++
		out.Items = append(out.Items, item)
	}

	out.Filled = len(plans)
	if in.DryRun || len(plans) == 0 {
		return out, nil
	}

	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, p := range plans {
			updated, err := s.repo.BlockFloorUpdate(ctx, tx, mineID, p.blockID, userID, p.floor, p.source)
			if err != nil {
				return err
			}
			if !updated {
				// 块段在取数与回填之间被删：不算错，记一条警告即可
				out.Warnings = append(out.Warnings, fmt.Sprintf(
					"块段 id=%d 在回填过程中已被删除，本次跳过", p.blockID))
				out.Filled--
				out.Skipped++
			}
		}
		return nil
	})
	if err != nil {
		return nil, errs.New(errs.CodeInternal, "回填底板高程失败").Wrap(err)
	}
	// 极端情况：一次都没写进去（全被并发删了）。这时返回 0 与警告，比回一个
	// "成功 0 个" 却不解释更清楚。
	if out.Filled == 0 && out.Total > 0 {
		out.Warnings = append(out.Warnings, "没有任何块段被回填，请检查块段是否仍存在")
	}
	return out, nil
}

// skipReason 说明这一块为什么算不出底板。
//
// 三种原因分开写，因为它们对应三种完全不同的处理动作：
// 挂中段、补孔口高程、先做块段计算。合成一句「无法推算」等于没说。
func skipReason(row BlockFloorRow) string {
	switch {
	case row.DepthFrom == nil && row.LevelElevation == nil:
		return "没有中段标高，也没有关联矿段（挂中段或补关联矿段后再回填）"
	case row.DepthFrom != nil && row.CollarZ == nil:
		return "关联矿段的钻孔缺少孔口高程（补孔口坐标后再回填）"
	case row.DepthFrom != nil && row.ThicknessVert == nil:
		return "块段还没有计算厚度（先做块段计算，得到垂直厚度后再回填）"
	case row.DepthFrom != nil && row.ThicknessVert != nil && *row.ThicknessVert <= 0:
		return fmt.Sprintf("块段垂直厚度为 %.3f m，不可用于推算（检查块段计算结果）", *row.ThicknessVert)
	default:
		return "缺少推算底板所需的输入"
	}
}
