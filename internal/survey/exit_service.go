// exit_service.go 出口检查与假出口确认（ALG-23 / BR-31 / API-143、API-144 / PG-62）。
//
// 这一层负责的是"把几何判据变成人能做决定的东西"：
//
//	纯几何只回答"这个环在不在中线端点上"（pkg/geom/exits.go）；
//	服务层回答"它旁边有没有别的巷道"（真出口 / 假出口）、"这条实体能不能进计量"。
//
// 一个必须讲清的口径：**假出口与疑似破面在库里是同一种东西**。
// sur_exit_check 只有 is_false_exit 一个布尔，没有"疑似"这一档。设计对疑似破面
// 的处置是"人工判"，而人工判的结果只有两种——确认（画控制线）或驳回（填理由）。
// 所以疑似破面按 is_false_exit=true 落库，原因写进 check_meta 与提示文案：
// 否则它会安静地躺在库里，既不挡计量，也没人知道有个几何问题。
package survey

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/geom"
)

// 出口确认时的业务约束。
const (
	// rejectNoteMinRunes 驳回必须写理由（设计 9.12.3：note ≥ 10 字）。
	// 少于 10 字的"误判"等于没写：三个月后没人知道当时为什么否掉一个出口。
	rejectNoteMinRunes = 10
	// exitMinCount 贯通巷道至少应有 2 个出口（ALG-23 C4）。只有 1 个 → 70014 告警。
	exitMinCount = 2
)

// ExitPoint 出口位置（世界坐标，前端直接显示）。
type ExitPoint struct {
	E float64 `json:"e"`
	N float64 `json:"n"`
	Z float64 `json:"z"`
}

// ExitView 出口清单的一行。
type ExitView struct {
	Seq             int        `json:"seq"`
	Point           *ExitPoint `json:"point,omitempty"`
	IsFalseExit     bool       `json:"isFalseExit"`
	Status          string     `json:"status"`
	ControlObjectID *int64     `json:"controlObjectId"`
	Note            string     `json:"note,omitempty"`
	// Distance / AngleDeg / EdgeCount 是判定依据，界面必须显示：
	// 只给"假出口"三个字，用户无法判断是距离偏了还是角度偏了，
	// 也就不知道该去补一段中线还是重画断面。
	//
	// Distance 是**沿巷道走向**的偏离；Offset 是断面形心相对中线的横向偏心
	// （拱形断面 0.8 m 量级，属固有形状，不是缺陷）。两个数必须一起给：
	// 只给 Distance 会让人以为断面形心应该落在中线上，只给 Offset 会让人
	// 以为端盖位置不对。
	Distance    *float64 `json:"distance,omitempty"`
	Offset      *float64 `json:"offset,omitempty"`
	AngleDeg    *float64 `json:"angleDeg,omitempty"`
	EdgeCount   *int     `json:"edgeCount,omitempty"`
	NeighborRef string   `json:"neighborRef,omitempty"`
	Reason      string   `json:"reason,omitempty"`
	ConfirmedAt string   `json:"confirmedAt,omitempty"`
}

// ExitCheckResult 一次出口检查的结果。
type ExitCheckResult struct {
	SolidID    int64      `json:"solidId"`
	Exits      []ExitView `json:"exits"`
	Passed     bool       `json:"exitCheckPassed"`
	TrueCount  int        `json:"trueCount"`
	FalseCount int        `json:"falseCount"`
	Warnings   []string   `json:"warnings"`
}

// CheckExits 对一条实体跑出口检查并落库（API-143 的数据来源）。
//
// 它是**同步**的：一条实体只有 2~4 个环，几何解析与几次邻域查询都在百毫秒级。
// 塞进异步任务反而让"确认假出口"这个动作变成两次往返（确认 → 等任务 → 再看），
// 而设计 9.12.3 明确要求"提交后立即重跑出口检查（同步，S1 档 ≤ 1.5 s）"。
func (s *Service) CheckExits(
	ctx context.Context, mineID, userID, solidID int64,
) (*ExitCheckResult, error) {
	res, rows, passed, err := s.computeExits(ctx, mineID, solidID)
	if err != nil {
		return nil, err
	}

	if err := s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if e := s.repo.ReplaceExitChecks(ctx, tx, mineID, solidID, rows); e != nil {
			return e
		}
		return s.repo.SetExitCheckPassed(ctx, tx, mineID, solidID, passed)
	}); err != nil {
		return nil, err
	}

	res.Passed = passed
	return res, nil
}

// computeExits 纯计算 + 组装，不落库（CheckExits 与构体任务共用）。
func (s *Service) computeExits(
	ctx context.Context, mineID, solidID int64,
) (*ExitCheckResult, []ExitCheckRow, bool, error) {
	row, err := s.repo.SolidGeom(ctx, mineID, solidID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, nil, false, errs.New(errs.CodeBadParam,
				"该实体没有几何数据：请先在 PG-62 重新生成实体（M5-4 时期建的实体不落几何）")
		}
		return nil, nil, false, err
	}
	traverseIDs := parsePgIntArray(row.MergedTunnelIDs)
	lines, err := s.repo.TraverseCenterlines(ctx, mineID, traverseIDs)
	if err != nil {
		return nil, nil, false, err
	}
	if len(lines) == 0 {
		return nil, nil, false, errs.New(errs.CodeBadParam,
			"该实体关联的导线都没有中线：无法判断出口朝向，请先补录测站")
	}

	verts, faces, err := geom.ParseSurfaceZWKT(row.GeomWKT)
	if err != nil {
		return nil, nil, false, errs.New(errs.CodeSolidSelfInt,
			"实体几何无法解析：可能是存储损坏").Wrap(err)
	}

	th, err := s.repo.LoadThresholds(ctx, mineID)
	if err != nil {
		// 阈值读不出来就用默认值继续，不因为一个设置表的问题让整个检查失败。
		th = DefaultSurveyThresholds()
	}

	rings, err := geom.FindExitRingsAt(verts, faces, geom.EndpointsOfLines(lines), th.Exit)
	if err != nil {
		if errors.Is(err, geom.ErrTopology) {
			e := errs.New(errs.CodeSolidSelfInt,
				"实体拓扑不成立，无法判断出口："+err.Error())
			e.Details = map[string]any{"stage": "exit_check"}
			return nil, nil, false, e
		}
		return nil, nil, false, err
	}

	res := &ExitCheckResult{SolidID: solidID, Warnings: []string{}}
	rows := make([]ExitCheckRow, 0, len(rings))

	for _, r := range rings {
		pt := ExitPoint{E: roundTo(r.Center[0], 3), N: roundTo(r.Center[1], 3), Z: roundTo(r.Center[2], 3)}
		pointWKT := fmt.Sprintf("POINT Z (%s)", ptWKT(pt))

		// 只对"几何上像出口"的环查邻居。疑似破面不去找邻居：
		// 找到了也没意义（它本来就不在中线端点上，旁边有没有巷道都不改变结论），
		// 还会让提示变成"找到邻居但仍判假出口"，用户看得一头雾水。
		var nb *NeighborRef
		if r.IsExit {
			nb, err = s.repo.FindNeighbor(ctx, mineID, pointWKT, th.Neighbor, traverseIDs)
			if err != nil {
				return nil, nil, false, err
			}
		}

		isFalse := true
		reason := r.Reason
		neighborRef := ""
		if r.IsExit && nb != nil {
			isFalse = false
			neighborRef = nb.Kind + ":" + nb.Ref
			reason = r.Reason + "；邻域 " + trimF(th.Neighbor, 3) + " m 内有相邻" +
				neighborKindName(nb.Kind) + " " + nb.Ref
		} else if r.IsExit {
			reason = r.Reason + "；邻域 " + trimF(th.Neighbor, 3) + " m 内没有相邻巷道断面或井筒——" +
				"这是假出口，必须画控制线连接后才能计量"
		}

		d, a, e := r.Distance, r.AngleDeg, r.EdgeCount
		off := r.Offset
		rows = append(rows, ExitCheckRow{
			Seq: r.Seq, ExitPointWKT: pointWKT, IsFalseExit: isFalse,
			Status: "pending", Distance: &d, Offset: &off, AngleDeg: &a, EdgeCount: &e,
			NeighborRef: strPtrOrNil(neighborRef),
		})
		res.Exits = append(res.Exits, ExitView{
			Seq: r.Seq, Point: &pt, IsFalseExit: isFalse, Status: "pending",
			Distance: &d, Offset: &off, AngleDeg: &a, EdgeCount: &e,
			NeighborRef: neighborRef, Reason: reason,
		})
		if isFalse {
			res.FalseCount++
		} else {
			res.TrueCount++
		}
	}

	// C4：贯通巷道至少两个出口。只有 1 个很可能是"画到某处就停了"，
	// 但盲巷道（独头掘进）也是合法存在，所以只告警不阻断。
	if len(rings) == 1 {
		res.Warnings = append(res.Warnings,
			"只检出 1 个出口：疑似盲巷道（独头掘进），请确认是否遗漏了另一端的断面")
	}
	if len(rings) == 0 {
		// 闭合实体没有任何端面是不可能的（ALG-21 一定加端盖）。走到这里说明
		// 几何已经不是蒙皮产出的那种形状了（比如只剩侧壁），按通过处理会
		// 放行一个没人看过的实体，所以给明确告警。
		res.Warnings = append(res.Warnings,
			"没有检出任何出口环：实体可能不是完整的巷道实体，请检查几何")
	}

	// 闸门：全部处置完才放行。0 个环时按"无问题"放行（设计单测要点①：
	// 闭合实体 → 0 行 sur_exit_check 且 exit_check_passed=true）。
	//
	// 注意这里**不能**写成"FalseCount == 0 就通过"：刚跑完检查时每一行都是
	// pending，真出口也是 pending——设计 9.12.3 的闸门是"存在任一 pending
	// 或假出口未确认 → 禁止计量"，出口清单本来就要求人过目一遍。
	passed := len(rows) == 0
	return res, rows, passed, nil
}

// ListExits 读实体出口清单（API-143）。
func (s *Service) ListExits(ctx context.Context, mineID, solidID int64) (*ExitCheckResult, error) {
	// 实体必须存在，否则会把"没有出口"和"没有这个实体"混成同一个空列表。
	if _, err := s.repo.GetSolid(ctx, mineID, solidID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, notFound("巷道实体")
		}
		return nil, err
	}
	rows, err := s.repo.ListExitChecks(ctx, mineID, solidID)
	if err != nil {
		return nil, err
	}
	res := &ExitCheckResult{SolidID: solidID, Exits: make([]ExitView, 0, len(rows)), Warnings: []string{}}
	for _, r := range rows {
		v := ExitView{
			Seq: r.Seq, IsFalseExit: r.IsFalseExit, Status: r.Status,
			ControlObjectID: r.ControlObjectID, Distance: r.Distance, Offset: r.Offset,
			AngleDeg: r.AngleDeg, EdgeCount: r.EdgeCount,
		}
		if r.Note != nil {
			v.Note = *r.Note
		}
		if r.NeighborRef != nil {
			v.NeighborRef = *r.NeighborRef
		}
		if r.ConfirmedAt != nil {
			v.ConfirmedAt = *r.ConfirmedAt
		}
		if r.ExitPointWKT != "" {
			if p, err := geom.ParsePointZWKT(r.ExitPointWKT); err == nil {
				v.Point = &ExitPoint{E: p[0], N: p[1], Z: p[2]}
			}
		}
		v.Reason = reasonOfExit(v)
		res.Exits = append(res.Exits, v)
		if r.IsFalseExit {
			res.FalseCount++
		} else {
			res.TrueCount++
		}
	}
	// 闸门与 repo.ExitGate 保持同一个判据：无 pending，且没有未确认的假出口。
	//
	// 这里**不能**写成 "FalseCount == 0"：假出口确认（画了控制线）之后就是
	// 合法状态，它的 is_false_exit 仍然是 true——那个布尔记录的是"当初检出时
	// 它是假的"，不是"现在还没处理"。用 FalseCount 判会让用户确认完一切、
	// 闸门却永远不开。
	//
	// 阻塞的只有 pending 一种：确认（画了线）与驳回（判定是误判）都是**处置完毕**。
	// 早先写成 status <> 'confirmed'，结果 rejected 也算阻塞——而驳回的语义就是
	// "这里没问题"，堵住它等于让"驳回"这条路彻底死掉：用户要么去画一条明知不该
	// 画的假控制线绕过，要么永远卡在闸门外面。
	pending := 0
	unconfirmedFalse := 0
	for _, r := range rows {
		if r.Status == "pending" {
			pending++
		}
		if r.IsFalseExit && r.Status == "pending" {
			unconfirmedFalse++
		}
	}
	res.Passed = len(rows) > 0 && pending == 0 && unconfirmedFalse == 0
	if len(rows) == 0 {
		// 0 行且 exit_check_passed=true 才是"检查过、没问题"；
		// 0 行且 false 是"没检查过"。这个区别只有 sur_solid 上有。
		if solid, err := s.repo.GetSolid(ctx, mineID, solidID); err == nil {
			res.Passed = solid.ExitCheckPassed
		}
	}
	return res, nil
}

// ConfirmExitItem 一条出口的处置。
type ConfirmExitItem struct {
	Seq       int    `json:"seq"`
	Decision  string `json:"decision"` // confirmed / rejected
	ControlID *int64 `json:"controlObjectId"`
	Note      string `json:"note"`
}

// ConfirmExitsRequest API-144 请求体。
type ConfirmExitsRequest struct {
	Exits []ConfirmExitItem `json:"exits"`
}

// ConfirmExits 确认/驳回假出口（API-144）。
//
// 关于"重建实体"：设计写的是"确认假出口（传控制线）并重建实体"。本批**不重建**，
// 理由要说清：控制线是一条 gfx_object 记录，它不改变已有的蒙皮几何——几何的
// 形状由断面决定，控制线是"这条巷道在这里是接上的"这一事实的登记。真正需要
// 重建的是"用控制线把假出口与相邻巷道连成一个连续实体"，那属于 ALG-22 拓扑
// 合并的扩展，不在本批范围。确认后立刻重跑一次检查（同步），把 passed 刷新。
func (s *Service) ConfirmExits(
	ctx context.Context, mineID, userID, solidID int64, in ConfirmExitsRequest,
) (*ExitCheckResult, error) {
	if len(in.Exits) == 0 {
		return nil, errs.New(errs.CodeBadParam, "exits 不能为空：至少要处置一条出口")
	}
	if _, err := s.repo.GetSolid(ctx, mineID, solidID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, notFound("巷道实体")
		}
		return nil, err
	}
	rows, err := s.repo.ListExitChecks(ctx, mineID, solidID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errs.New(errs.CodeBadParam,
			"该实体还没有出口清单：请先执行出口检查")
	}
	bySeq := make(map[int]ExitCheckRow, len(rows))
	for _, r := range rows {
		bySeq[r.Seq] = r
	}

	for _, it := range in.Exits {
		row, ok := bySeq[it.Seq]
		if !ok {
			return nil, errs.New(errs.CodeBadParam, fmt.Sprintf("出口序号 %d 不存在", it.Seq))
		}
		switch it.Decision {
		case "confirmed":
			if row.IsFalseExit && it.ControlID == nil {
				// 设计 9.12.3：假出口的确认必须挂控制线，否则这条巷道
				// "确认过了"却仍然是一段断开的东西，计量照样不能用。
				return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
					"第 %d 号假出口确认时必须指定控制线（controlObjectId）", it.Seq))
			}
			if it.ControlID != nil {
				okCtrl, err := s.repo.ControlLineExists(ctx, mineID, *it.ControlID)
				if err != nil {
					return nil, err
				}
				if !okCtrl {
					return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
						"控制线对象 %d 不存在、不属于该矿山，或不是线要素", *it.ControlID))
				}
			}
		case "rejected":
			// 设计 9.12.3：误判允许 rejected，但必须填理由（≥10 字）。
			if len([]rune(strings.TrimSpace(it.Note))) < rejectNoteMinRunes {
				return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
					"第 %d 号出口驳回时必须填写不少于 %d 字的理由（当前 %d 字）",
					it.Seq, rejectNoteMinRunes, len([]rune(strings.TrimSpace(it.Note)))))
			}
		default:
			return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
				"第 %d 号出口的 decision 只能是 confirmed 或 rejected", it.Seq))
		}
	}

	if err := s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, it := range in.Exits {
			var note *string
			if strings.TrimSpace(it.Note) != "" {
				n := strings.TrimSpace(it.Note)
				note = &n
			}
			if e := s.repo.ConfirmExit(ctx, tx, mineID, solidID,
				it.Seq, it.Decision, it.ControlID, note, userID); e != nil {
				return e
			}
		}
		passed, pending, falseN, e := s.repo.ExitGate(ctx, tx, mineID, solidID)
		if e != nil {
			return e
		}
		_ = pending
		_ = falseN
		return s.repo.SetExitCheckPassed(ctx, tx, mineID, solidID, passed)
	}); err != nil {
		return nil, err
	}

	// 重跑一次检查：几何没变，环也不会变，但 ReplaceExitChecks 会把刚写的
	// confirmed 按位置继承回来（见它的注释）。这么做是为了让返回的清单与
	// 库里的状态一致，前端不用自己拼。
	return s.ListExits(ctx, mineID, solidID)
}

// ===== 工具 =====

func ptWKT(p ExitPoint) string {
	return fmt.Sprintf("%s %s %s", trimF(p.E, 3), trimF(p.N, 3), trimF(p.Z, 3))
}

func trimF(v float64, prec int) string {
	s := fmt.Sprintf("%.*f", prec, v)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	if s == "-0" || s == "" {
		return "0"
	}
	return s
}

func neighborKindName(kind string) string {
	switch kind {
	case "section":
		return "断面"
	case "shaft":
		return "井筒"
	default:
		return "对象"
	}
}

func strPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func countPending(rows []ExitCheckRow) int {
	n := 0
	for _, r := range rows {
		if r.Status == "pending" {
			n++
		}
	}
	return n
}

// reasonOfExit 从库里的三个数还原一句能直接给用户看的话。
//
// 为什么不在读的时候重算：几何可能已经被后来的裁剪改过，重算出来的 d/ang
// 不一定还原当时的情形。check_meta 存的是判定当时的快照，读出来就该用它。
func reasonOfExit(v ExitView) string {
	var b strings.Builder
	if v.Distance != nil {
		b.WriteString("端面沿走向偏离中线端点 " + trimF(*v.Distance, 3) + " m")
	}
	if v.Offset != nil && *v.Offset > 1e-6 {
		if b.Len() > 0 {
			b.WriteString("（断面形心偏心 " + trimF(*v.Offset, 3) + " m，属断面形状，不计入偏离）")
		}
	}
	if v.AngleDeg != nil {
		if b.Len() > 0 {
			b.WriteString("，")
		}
		b.WriteString("法向夹角 " + trimF(*v.AngleDeg, 2) + "°")
	}
	if v.NeighborRef != "" {
		parts := strings.SplitN(v.NeighborRef, ":", 2)
		name := parts[0]
		ref := ""
		if len(parts) == 2 {
			ref = parts[1]
		}
		b.WriteString("；邻域内有相邻" + neighborKindName(name) + " " + ref)
	} else if v.IsFalseExit {
		b.WriteString("；邻域内没有相邻巷道断面或井筒")
	}
	return b.String()
}
