// block_service.go 块段划分、列表、合并与分解（F-C08/F-C09/F-C11，API-105/107）。
//
// 分工：本文件负责"块段从哪来、怎么改"；块段计算与报告在 block_calc_service.go。
//
// 本节最容易被低估的一件事：**块段必须互不重叠**。
// 重叠的块段会让同一块矿被算两遍——储量虚高，而报表上看不出任何异常
// （条数对、面积对、品位对，只是总数多了）。所以每次划分都在事务内做一次
// 两两交集检查，发现重叠就整批回滚并报出冲突的块段号。
//
// 一处刻意的留白：划块阶段只填 area_horizontal（由 PostGIS 的 ST_Area 现算），
// area_vertical / area_true 留空，等计算阶段按矿体倾角统一换算。
// 理由是面积换算只该有一处实现（pkg/calc 的 AreasFrom），散落两处必然有一天对不上。
package reserve

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// ===== 划分（API-105，F-C08/C09）=====

// BlockArea 单块面积。
type BlockArea struct {
	BlockID int64   `json:"blockId"`
	BlockNo string  `json:"blockNo"`
	Area    float64 `json:"area"`
}

// CoverageCheck 覆盖校验结果（EX-30：面积之和与矿段面积差 ≤ 0.1%）。
type CoverageCheck struct {
	TargetArea float64 `json:"targetArea"`
	SumArea    float64 `json:"sumArea"`
	BlockCount int     `json:"blockCount"`
	Diff       float64 `json:"diff"`
	DiffRate   float64 `json:"diffRate"`
	Tolerance  float64 `json:"tolerance"`
	Passed     bool    `json:"passed"`
}

// CoverageTolerance 覆盖校验容差（设计 EX-30：0.1%）。
const CoverageTolerance = 0.001

// DivideResult 划分结果。
type DivideResult struct {
	BlockIDs  []int64        `json:"blockIds"`
	BlockNos  []string       `json:"blockNos"`
	Created   int            `json:"created"`
	TotalArea float64        `json:"totalArea"`
	Areas     []BlockArea    `json:"areas"`
	Coverage  *CoverageCheck `json:"coverage,omitempty"`
	Warnings  []string       `json:"warnings"`
}

// Divide 手工划分块段（API-105）。
//
// 设计流程是「生成边界 → 剖分 → 校验覆盖」。当前实现覆盖手工划块一条路：
// 三角网块段（tin）与按勘探线自动划分（auto_line）需要曲面/剖分能力，
// 由 ValidateBlockDivide 明确拒绝并给出替代做法，不做一个"看起来能用但算不准"的假实现。
func (s *Service) Divide(ctx context.Context, mineID, userID int64, in BlockDivideInput) (*DivideResult, error) {
	if e := ValidateBlockDivide(in); e != nil {
		return nil, e
	}
	if ok, err := s.repo.ProjectExists(ctx, mineID, in.ProjectID); err != nil {
		return nil, err
	} else if !ok {
		return nil, errs.New(errs.CodeBadParam, "项目不存在或不属于该矿山")
	}

	res := &DivideResult{
		BlockIDs: make([]int64, 0, len(in.Blocks)),
		BlockNos: make([]string, 0, len(in.Blocks)),
		Areas:    make([]BlockArea, 0, len(in.Blocks)),
		Warnings: make([]string, 0),
	}

	// ① 先做几何合法性（要连库问 ST_IsValid），全部通过再进事务。
	//    逐个先算好 WKT，避免事务里再拼一次字符串。
	wkts := make([]string, len(in.Blocks))
	for i := range in.Blocks {
		b := &in.Blocks[i]
		wkt, err := WKTFromCoords(b.Coordinates)
		if err != nil {
			return nil, errs.New(errs.CodeSegOpen, fmt.Sprintf("块段 %s：%v", b.BlockNo, err))
		}
		ok, points, err := s.repo.BlockGeomValid(ctx, wkt)
		if err != nil {
			return nil, err
		}
		if !ok {
			// ST_NPoints 少于 4 与"自交"都给 50001：处置动作都是"改边界"。
			return nil, errs.New(errs.CodeSegOpen, fmt.Sprintf(
				"块段 %s 的边界不是合法多边形（顶点数 %d）：可能自交、未闭合或顶点重合，请调整边界后重试",
				b.BlockNo, points))
		}
		wkts[i] = wkt
	}

	// ② 块段号避让：项目内已占用的号不重复用（uq_res_block_no 兜底，这里先礼后兵）。
	taken, err := s.repo.BlockNoSet(ctx, mineID, in.ProjectID)
	if err != nil {
		return nil, err
	}

	category := strings.TrimSpace(in.ReserveCategory)
	var newIDs []int64

	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		newIDs = make([]int64, 0, len(in.Blocks))
		for i := range in.Blocks {
			b := &in.Blocks[i]
			cat := strings.TrimSpace(b.ReserveCategory)
			if cat == "" {
				cat = category
			}
			row := &Block{
				MineID:          mineID,
				ProjectID:       in.ProjectID,
				BlockNo:         UniqueBlockNo(b.BlockNo, taken),
				BlockName:       strPtrOrNil(strings.TrimSpace(b.BlockName)),
				Boundary:        wkts[i],
				ReserveCategory: cat,
				SourceMode:      BlockSourceManual,
				ExploreLine:     strPtrOrNil(strings.TrimSpace(b.ExploreLine)),
				HoleCount:       b.HoleCount,
				IsExtrapolated:  b.IsExtrapolated,
				CalcStatus:      BlockCalcPending,
				CreatedBy:       userID,
				UpdatedBy:       userID,
				Remark:          strPtrOrNil(strings.TrimSpace(b.Remark)),
			}
			if b.SegmentID > 0 {
				sid := b.SegmentID
				row.SegmentID = &sid
			}
			if b.LevelID > 0 {
				lid := b.LevelID
				row.LevelID = &lid
			}
			if err := s.repo.BlockInsert(ctx, tx, row); err != nil {
				if isUniqueViolation(err) {
					return errs.New(errs.CodeCodeDup, fmt.Sprintf("块段号 %s 在项目内已存在", row.BlockNo))
				}
				return err
			}
			newIDs = append(newIDs, row.ID)
			res.BlockNos = append(res.BlockNos, row.BlockNo)
			res.Areas = append(res.Areas, BlockArea{
				BlockID: row.ID, BlockNo: row.BlockNo, Area: deref(row.AreaHorizontal),
			})
		}

		// ③ 集合内重叠自检：块段互不重叠是硬约束（重叠 = 同一块矿算两遍）。
		overlaps, err := s.repo.BlockOverlapWithin(ctx, tx, newIDs)
		if err != nil {
			return err
		}
		if len(overlaps) > 0 {
			pairs := make([]string, 0, len(overlaps))
			for _, p := range overlaps {
				pairs = append(pairs, p[0]+" 与 "+p[1])
			}
			return errs.New(errs.CodeBlockGap,
				"块段边界互相重叠："+strings.Join(pairs, "；")+"。重叠会让同一块矿被算两遍，请调整边界后重试")
		}

		// ④ 与项目内已有块段的重叠（新块补在旧块旁边时最容易撞）。
		for i := range newIDs {
			others, err := s.repo.BlockOverlapWith(ctx, tx, mineID, in.ProjectID, newIDs[i], wkts[i])
			if err != nil {
				return err
			}
			if len(others) > 0 {
				return errs.New(errs.CodeBlockGap, fmt.Sprintf(
					"块段 %s 与已有块段 %s 重叠，请调整边界或先删掉旧块段",
					res.BlockNos[i], strings.Join(others, "、")))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	res.BlockIDs = newIDs
	res.Created = len(newIDs)
	for _, a := range res.Areas {
		res.TotalArea += a.Area
	}

	// ⑤ 覆盖校验（EX-30）：只有用户给了目标面积才做。
	//    没给就不校验——手工划块时没人一上手就知道矿段投影面积是多少，
	//    强制校验会让"先画块、后核对"这个正常流程走不通。
	if in.TargetArea > 0 {
		cov, cerr := s.CheckCoverage(ctx, mineID, in.ProjectID, in.TargetArea)
		if cerr != nil {
			return nil, cerr
		}
		res.Coverage = cov
		if !cov.Passed {
			res.Warnings = append(res.Warnings, fmt.Sprintf(
				"块段面积之和 %.2f m² 与目标面积 %.2f m² 相差 %.2f%%，超过 %.1f%% 容差，请补块或调整边界",
				cov.SumArea, cov.TargetArea, cov.DiffRate*100, CoverageTolerance*100))
		}
	}
	if res.Created > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"已划 %d 个块段，状态为「待计算」，请到块段计算页选择厚度口径后计算", res.Created))
	}
	return res, nil
}

// CheckCoverage 覆盖校验：块段面积之和 vs 目标面积（EX-30，容差 0.1%）。
func (s *Service) CheckCoverage(ctx context.Context, mineID, projectID int64, targetArea float64) (*CoverageCheck, error) {
	if targetArea <= 0 {
		return nil, errBadParam("目标面积必须大于 0")
	}
	sum, cnt, err := s.repo.BlockAreaSum(ctx, mineID, projectID)
	if err != nil {
		return nil, err
	}
	diff := sum - targetArea
	rate := diff / targetArea
	return &CoverageCheck{
		TargetArea: targetArea,
		SumArea:    sum,
		BlockCount: cnt,
		Diff:       diff,
		DiffRate:   rate,
		Tolerance:  CoverageTolerance,
		Passed:     absF64(rate) <= CoverageTolerance,
	}, nil
}

// ===== 列表（API-107）=====

// ListBlocks 块段列表（含 calcStatus，前端据此标"需重算"）。
func (s *Service) ListBlocks(ctx context.Context, mineID int64, q BlockQuery) (*Page[BlockView], error) {
	rows, total, err := s.repo.BlockList(ctx, mineID, q)
	if err != nil {
		return nil, err
	}
	return &Page[BlockView]{Items: nonNil(rows), Total: total, Page: q.Page, Size: q.Size}, nil
}

// GetBlock 单个块段。
func (s *Service) GetBlock(ctx context.Context, mineID, id int64) (*Block, error) {
	b, err := s.repo.BlockGet(ctx, mineID, id)
	if err != nil {
		return nil, notFoundOr(err, "块段不存在或不属于该矿山")
	}
	return b, nil
}

// ===== 合并（F-C11）=====

// MergeBlocksInput 合并请求。
type MergeBlocksInput struct {
	BlockIDs []int64 `json:"blockIds"`
	Reason   string  `json:"reason"`
	// KeepNo 可选：合并后沿用哪个块段号（不填则用主块段号，撞号自动加后缀）。
	KeepNo string `json:"keepNo"`
}

// MergeBlocks 合并相邻块段（F-C11）。
//
// 三条硬规则：
//   - 必须相邻：union 出来仍是单一 Polygon，否则中间是空的，面积等于两块之和 = 储量虚高；
//   - 类别取最低（BR-24：不能因为混了探明块就把推断块升成探明）；
//   - 合并后状态回到 pending，必须重算——否则新块段带着旧面积出现在上次的计算结果里。
func (s *Service) MergeBlocks(ctx context.Context, mineID, userID int64, in MergeBlocksInput) (*Block, error) {
	if len(in.BlockIDs) < 2 {
		return nil, errBadParam("合并至少需要 2 个块段")
	}
	if len([]rune(strings.TrimSpace(in.Reason))) < 2 {
		return nil, errBadParam("合并必须填写理由（至少 2 个字），审核时要能说清为什么合并")
	}

	blocks := make([]*Block, 0, len(in.BlockIDs))
	for _, id := range in.BlockIDs {
		b, err := s.repo.BlockGet(ctx, mineID, id)
		if err != nil {
			return nil, notFoundOr(err, fmt.Sprintf("块段 %d 不存在或不属于该矿山", id))
		}
		if len(blocks) > 0 && b.ProjectID != blocks[0].ProjectID {
			return nil, errBadParam("只能合并同一项目内的块段")
		}
		blocks = append(blocks, b)
	}

	// 逐对 union：任一步出来不是单一 Polygon 就说明选的块段没有全部相邻。
	wkt := blocks[0].Boundary
	for i := 1; i < len(blocks); i++ {
		merged, single, err := s.repo.BlockUnionGeom(ctx, wkt, blocks[i].Boundary)
		if err != nil {
			return nil, err
		}
		if !single {
			return nil, errs.New(errs.CodeGeomBad, fmt.Sprintf(
				"块段 %s 与 %s 不相邻：合并后边界分成多片，中间是空的。请只合并共边相接的块段",
				blocks[i-1].BlockNo, blocks[i].BlockNo))
		}
		wkt = merged
	}

	taken, err := s.repo.BlockNoSet(ctx, mineID, blocks[0].ProjectID)
	if err != nil {
		return nil, err
	}
	baseNo := strings.TrimSpace(in.KeepNo)
	if baseNo == "" {
		baseNo = blocks[0].BlockNo
	}
	newNo := UniqueBlockNo(baseNo, taken)

	reason := strings.TrimSpace(in.Reason)
	remark := fmt.Sprintf("合并自 %s：%s", blockNosOf(blocks), reason)

	var newID int64
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row := &Block{
			MineID:          mineID,
			ProjectID:       blocks[0].ProjectID,
			SegmentID:       blocks[0].SegmentID,
			BlockNo:         newNo,
			BlockName:       blocks[0].BlockName,
			Boundary:        wkt,
			ReserveCategory: lowestCategory(blocks),
			SourceMode:      blocks[0].SourceMode,
			LevelID:         blocks[0].LevelID,
			ExploreLine:     blocks[0].ExploreLine,
			HoleCount:       sumHoleCount(blocks),
			IsExtrapolated:  anyExtrapolated(blocks),
			CalcStatus:      BlockCalcPending,
			CreatedBy:       userID,
			UpdatedBy:       userID,
			Remark:          &remark,
		}
		if err := s.repo.BlockInsert(ctx, tx, row); err != nil {
			if isUniqueViolation(err) {
				return errs.New(errs.CodeCodeDup, fmt.Sprintf("块段号 %s 在项目内已存在", row.BlockNo))
			}
			return err
		}
		newID = row.ID
		for _, b := range blocks {
			if err := s.repo.BlockSoftDelete(ctx, tx, b.ID, userID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.GetBlock(ctx, mineID, newID)
}

// ===== 分解（F-C11）=====

// SplitBlockInput 分解请求。
type SplitBlockInput struct {
	// Blade 切割线的两个端点 [[e1,n1],[e2,n2]]，线必须穿过块段边界两次。
	Blade  [][2]float64 `json:"blade"`
	Reason string       `json:"reason"`
}

// SplitBlock 用一条切割线把块段分成两块（F-C11）。
//
// 与合并对称：原块段软删，插入两块新块段（类别继承、状态 pending）。
// 切割线必须真正把它切成两块——切不动或切成三块以上都报错，避免用户以为拆成功
// 而实际只生成了一块（那会让同一区域的两份储量结果同时"有效"）。
func (s *Service) SplitBlock(ctx context.Context, mineID, userID, id int64, in SplitBlockInput) ([]Block, error) {
	if len([]rune(strings.TrimSpace(in.Reason))) < 2 {
		return nil, errBadParam("分解必须填写理由（至少 2 个字）")
	}
	if len(in.Blade) != 2 {
		return nil, errBadParam("切割线必须是两个端点（[[东1,北1],[东2,北2]]）")
	}
	bladeWKT, err := WKTLineFromCoords(in.Blade)
	if err != nil {
		return nil, errBadParam(err.Error())
	}

	block, err := s.repo.BlockGet(ctx, mineID, id)
	if err != nil {
		return nil, notFoundOr(err, "块段不存在或不属于该矿山")
	}

	parts, err := s.repo.BlockSplitGeom(ctx, block.Boundary, bladeWKT)
	if err != nil {
		return nil, err
	}
	if len(parts) != 2 {
		return nil, errs.New(errs.CodeGeomBad, fmt.Sprintf(
			"切割线把块段切成了 %d 块；必须正好切成 2 块。请让切割线完整穿过块段边界两次", len(parts)))
	}

	taken, err := s.repo.BlockNoSet(ctx, mineID, block.ProjectID)
	if err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(in.Reason)

	out := make([]Block, 0, 2)
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for i, wkt := range parts {
			no := UniqueBlockNo(fmt.Sprintf("%s-%d", block.BlockNo, i+1), taken)
			remark := fmt.Sprintf("由块段 %s 分解而来：%s", block.BlockNo, reason)
			row := &Block{
				MineID:          mineID,
				ProjectID:       block.ProjectID,
				SegmentID:       block.SegmentID,
				BlockNo:         no,
				BlockName:       block.BlockName,
				Boundary:        wkt,
				ReserveCategory: block.ReserveCategory,
				SourceMode:      block.SourceMode,
				LevelID:         block.LevelID,
				ExploreLine:     block.ExploreLine,
				HoleCount:       block.HoleCount,
				IsExtrapolated:  block.IsExtrapolated,
				CalcStatus:      BlockCalcPending,
				CreatedBy:       userID,
				UpdatedBy:       userID,
				Remark:          &remark,
			}
			if err := s.repo.BlockInsert(ctx, tx, row); err != nil {
				if isUniqueViolation(err) {
					return errs.New(errs.CodeCodeDup, fmt.Sprintf("块段号 %s 在项目内已存在", row.BlockNo))
				}
				return err
			}
			out = append(out, *row)
		}
		return s.repo.BlockSoftDelete(ctx, tx, block.ID, userID)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ===== 小工具 =====

// WKTLineFromCoords 两个端点 → LINESTRING WKT（切割线）。
func WKTLineFromCoords(pts [][2]float64) (string, error) {
	if len(pts) != 2 {
		return "", fmt.Errorf("切割线必须是两个端点")
	}
	for _, p := range pts {
		if !isFinite64(p[0]) || !isFinite64(p[1]) {
			return "", fmt.Errorf("切割线端点坐标不是有限数值")
		}
	}
	if samePoint(pts[0], pts[1]) {
		return "", fmt.Errorf("切割线两个端点不能重合")
	}
	return fmt.Sprintf("LINESTRING(%.6f %.6f, %.6f %.6f)",
		pts[0][0], pts[0][1], pts[1][0], pts[1][1]), nil
}

// lowestCategory 合并时取最低储量类别（measured > indicated > inferred）。
//
// BR-24：不能因为混进一个探明块就把整块升成探明——可靠度由最薄弱的部分决定。
func lowestCategory(blocks []*Block) string {
	rank := func(c string) int {
		switch c {
		case CategoryMeasured:
			return 3
		case CategoryIndicated:
			return 2
		case CategoryInferred:
			return 1
		}
		return 0
	}
	lowest := blocks[0].ReserveCategory
	for _, b := range blocks[1:] {
		if rank(b.ReserveCategory) < rank(lowest) {
			lowest = b.ReserveCategory
		}
	}
	return lowest
}

func blockNosOf(blocks []*Block) string {
	nos := make([]string, 0, len(blocks))
	for _, b := range blocks {
		nos = append(nos, b.BlockNo)
	}
	return strings.Join(nos, "、")
}

func sumHoleCount(blocks []*Block) int {
	n := 0
	for _, b := range blocks {
		n += b.HoleCount
	}
	return n
}

func anyExtrapolated(blocks []*Block) bool {
	for _, b := range blocks {
		if b.IsExtrapolated {
			return true
		}
	}
	return false
}

// absF64 绝对值（避免为一行引入 math 的语义歧义）。
func absF64(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
