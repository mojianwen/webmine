// solid_service.go 巷道实体生成（ALG-21 蒙皮 + ALG-22 交叉巷道并集 / API-142 / PG-62）。
//
// 与设计文档的一处**有意偏离**，必须先说清：
//
//	文档的 API-142 入参叫 tunnelIds（对应 sur_tunnel 巷道表），但 M5 至今没有
//	sur_tunnel 的任何写入路径——断面是挂在 sur_traverse（导线）上的。为了不在
//	这一批里凭空长出一整层巷道 CRUD，本接口收 traverseIds，一条导线 = 一段巷道。
//	sur_solid.tunnel_id 留空，参与合并的 id 写进 merged_tunnel_ids（字段名沿用
//	文档，值语义是 traverse_id）。等真正需要"多条导线属于同一巷道"时再补映射层。
//
// 服务端顺序不可调（设计 7.3.30）：
//
//	点数统一（重采样）→ 相邻断面连面 → 交叉判别 → 布尔并集 → 自交校验 → 落库。
//	少任何一步，实体要么是破的，要么交叠体积被算两遍。
package survey

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform/task"
	"github.com/daoyuntech/webmine/pkg/geom"
)

// TypeSolidBuild 实体生成的任务类型。
const TypeSolidBuild = "survey.solid.build"

const (
	// maxBuildTraverses 一次最多几条巷道。再多就该分批：SFCGAL 的布尔在 5 万面级
	// 要 10~40 s，十条一起提交只会让一次任务跑几分钟，中途失败全部白跑。
	maxBuildTraverses = 10
	// solidMinSections BR-33：断面数不足 3 无法构网（70005）。
	solidMinSections = 3
	// overlapMinVolume 交叠体积阈值（m³）。小于它视为"两个面贴在一起"，不算交叠。
	// 取自设计 ALG-22 的 sys_setting.key='survey.overlapMinVolume' 默认值。
	overlapMinVolume = 0.001
	// booleanTolerance ALG-22 C1：|V_u − (V_A + V_B − V_ov)| ≤ 0.1% × V_u
	booleanTolerance = 0.001
	// prismMeshTolerance 棱柱公式与三角面有向体积的容差（ALG-21 C3 给 0.5%）。
	prismMeshTolerance = 0.005
)

// BuildSolidRequest API-142 请求体。
type BuildSolidRequest struct {
	ProjectID int64 `json:"projectId"`
	// TraverseIDs 蒙皮单元（见文件头：文档叫 tunnelIds）。
	TraverseIDs []int64 `json:"traverseIds"`
	// ResampleCount 相邻断面点数统一的点数；0 表示取各断面最大点数。
	ResampleCount int `json:"resampleCount"`
	// MergeCrossing 是否做交叉巷道布尔并集（BR-30），默认 true。
	MergeCrossing *bool `json:"mergeCrossing"`
	// CheckExits 是否做出口检查（BR-31），默认 true。
	//
	// M5-4 时这一项只返回告警；M5-5 起真正执行（ALG-23）。默认 true 而不是 false：
	// 出口检查是计量的前置闸门，关掉它等于让实体"看起来可用但永远不能出量"，
	// 而这种状态最难排查——用户在 PG-63 点裁剪，得到的是一句 70004。
	CheckExits *bool `json:"checkExits"`
}

// SkippedTraverse 被跳过的巷道及原因。
type SkippedTraverse struct {
	TraverseID   int64  `json:"traverseId"`
	TraverseCode string `json:"traverseCode"`
	Reason       string `json:"reason"`
	// code 是这一条被跳过时对应的业务错误码，**不序列化**。
	// 用途：整批一条都建不了时，要把"最具体的那条原因"作为 HTTP 错误码回给前端。
	// 否则不管什么原因都回 70005（断面不足），而实际可能是桩号非单调（70002）或
	// 断面未闭合（70001）——前端按 70005 给的提示会把用户引到完全错误的方向。
	code int
}

// BuildSolidStart API-142 的 202 响应。
type BuildSolidStart struct {
	TaskID   int64             `json:"taskId"`
	SolidIDs []int64           `json:"solidIds"`
	Skipped  []SkippedTraverse `json:"skipped"`
	Warnings []string          `json:"warnings"`
}

// SolidView 实体视图（PG-62 列表与详情共用）。
type SolidView struct {
	ID                int64    `json:"id"`
	Code              string   `json:"code"`
	TraverseID        *int64   `json:"traverseId"`
	TraverseCode      string   `json:"traverseCode"`
	TunnelName        string   `json:"tunnelName"`
	FaceCount         int64    `json:"faceCount"`
	VertexCount       int64    `json:"vertexCount"`
	Volume            *float64 `json:"volume"`
	VolumeBeforeMerge *float64 `json:"volumeBeforeMerge"`
	// VirtualVolume 未合并时会多算的体积（V_A+V_B−V_u），也就是"不合并会虚增多少"。
	// 单独算给前端展示，是因为这个数是 BR-30 存在的唯一理由：
	// 用户看到 6.5 m³ / 6.72% 才知道为什么非要合并。
	VirtualVolume     *float64        `json:"virtualVolume"`
	IsClosed          bool            `json:"isClosed"`
	IsSelfIntersect   bool            `json:"isSelfIntersect"`
	ExitCheckPassed   bool            `json:"exitCheckPassed"`
	Status            string          `json:"status"`
	MergedTraverseIDs []int64         `json:"mergedTraverseIds"`
	MergeRecord       json.RawMessage `json:"mergeRecord,omitempty"`
	BBox              string          `json:"bbox,omitempty"`
	ValidatedAt       string          `json:"validatedAt,omitempty"`
	CreatedAt         string          `json:"createdAt,omitempty"`
	Version           int             `json:"version"`
}

// solidBuildItem 任务参数里的一条巷道（包级类型：匿名结构体无法和切片参数互传）。
type solidBuildItem struct {
	TraverseID   int64  `json:"traverseId"`
	SolidID      int64  `json:"solidId"`
	TraverseCode string `json:"traverseCode"`
}

type solidTaskParams struct {
	ProjectID     int64            `json:"projectId"`
	ResampleCount int              `json:"resampleCount"`
	MergeCrossing bool             `json:"mergeCrossing"`
	CheckExits    bool             `json:"checkExits"`
	Items         []solidBuildItem `json:"items"`
}

// SolidBuildResult 任务结果。
type SolidBuildResult struct {
	SolidIDs []int64  `json:"solidIds"`
	Merged   bool     `json:"merged"`
	Warnings []string `json:"warnings"`
}

// BuildSolid 提交实体生成（API-142，异步 202）。
func (s *Service) BuildSolid(ctx context.Context, mineID, userID int64, in BuildSolidRequest) (*BuildSolidStart, error) {
	ids := dedupeIDs(in.TraverseIDs)
	if len(ids) == 0 {
		return nil, errs.New(errs.CodeBadParam, "traverseIds 不能为空")
	}
	if len(ids) > maxBuildTraverses {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"一次最多提交 %d 条巷道，本次 %d 条", maxBuildTraverses, len(ids)))
	}
	if in.ResampleCount < 0 || in.ResampleCount > geom.SkinMaxRingPoints {
		return nil, errs.New(errs.CodeSectionParam, fmt.Sprintf(
			"重采样点数 %d 超出 [0, %d]（0 表示取各断面最大点数）",
			in.ResampleCount, geom.SkinMaxRingPoints))
	}

	out := &BuildSolidStart{Skipped: []SkippedTraverse{}, Warnings: []string{}}

	items := make([]solidBuildItem, 0, len(ids))
	var projectID int64

	// 提交前把能同步判掉的全判掉：断面数不足、桩号非单调、缺中线。
	// 放进任务里判的代价是用户要等一次异步往返才知道"这条巷道根本建不了"。
	for _, id := range ids {
		tv, err := s.repo.GetTraverse(ctx, mineID, id)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				// 不存在就整批失败，不"跳过"：
				// 前端传上来的 id 是它自己列表里的，查不到只可能是列表过期或跨矿山。
				// 若当跳过处理，用户提交 3 条、实际只建了 2 条，回执里一句
				// "导线不存在"很容易被划过去——而少建的那条从此没有实体，
				// 后面算量直接漏一段巷道，账面看不出来。
				return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
					"导线 %d 不存在或不属于该矿山", id))
			}
			return nil, err
		}
		rings, err := s.repo.SectionRings(ctx, mineID, id)
		if err != nil {
			return nil, err
		}
		if len(rings) < solidMinSections {
			out.Skipped = append(out.Skipped, SkippedTraverse{
				TraverseID: id, TraverseCode: tv.Code, code: errs.CodeSectionFew,
				Reason: fmt.Sprintf("断面数 %d，至少需要 %d 个（BR-33 / 70005）",
					len(rings), solidMinSections)})
			continue
		}
		if msg := checkStationMonotonic(rings); msg != "" {
			out.Skipped = append(out.Skipped, SkippedTraverse{
				TraverseID: id, TraverseCode: tv.Code, code: errs.CodeStepNonMono,
				Reason: msg})
			continue
		}
		if msg := checkSectionsClosed(rings); msg != "" {
			out.Skipped = append(out.Skipped, SkippedTraverse{
				TraverseID: id, TraverseCode: tv.Code, code: errs.CodeSectionOpen2,
				Reason: msg})
			continue
		}
		if !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(tv.GeomText)), "LINESTRING") {
			out.Skipped = append(out.Skipped, SkippedTraverse{
				TraverseID: id, TraverseCode: tv.Code, code: errs.CodeBadParam,
				Reason: "该导线没有中线（缺 geom）：无法判断断面朝向，请先补录测站"})
			continue
		}
		if projectID == 0 && tv.ProjectID != nil {
			projectID = *tv.ProjectID
		}
		items = append(items, solidBuildItem{TraverseID: id, TraverseCode: tv.Code})
	}

	if len(items) == 0 {
		// 全部被跳过：不能回 202 让用户去等一个空任务（70005 的处置是"跳过并计入
		// 汇总"，但汇总里一条不剩时，正确的回答是当场告诉他每条为什么不行）。
		//
		// 错误码取**第一条被跳过的具体原因**，不统一回 70005：桩号非单调（70002）
		// 与断面未闭合（70001）的处置办法完全不同，一律 70005 会把用户引到
		// "去多录几个断面"这条完全错误的路上。
		code := errs.CodeSectionFew
		if len(out.Skipped) > 0 && out.Skipped[0].code != 0 {
			code = out.Skipped[0].code
		}
		return nil, errs.New(code, skippedSummary(out.Skipped))
	}

	// 预建实体行：202 要给出 solidIds，前端才挂得上进度。
	err := s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 先把这些导线的"当前实体"整体让位（含它们参与过的合并实体）。
		// 必须在同一个事务里：分两次走的话，中途失败会留下"旧的已删、新的没建"，
		// 这条巷道就从当前实体清单里彻底消失了，而接口早就回了 202。
		ids := make([]int64, 0, len(items))
		for i := range items {
			ids = append(ids, items[i].TraverseID)
		}
		if e := s.repo.SupersedeByTraverse(ctx, tx, mineID, ids); e != nil {
			return e
		}
		for i := range items {
			id, e := s.repo.PrepareSolid(ctx, tx, &TunnelSolid{
				MineID: mineID, Code: solidCodeOf(&items[i], len(items) > 1),
				Status: "building", CreatedBy: userID,
				// 建行时就记下归属，后续按导线去重与"这条实体是哪条巷道的"都靠它。
				MergedTunnelIDs: []int64{items[i].TraverseID},
			})
			if e != nil {
				return e
			}
			items[i].SolidID = id
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	mergeCrossing := in.MergeCrossing == nil || *in.MergeCrossing
	// 这里直接把结构体交给框架，**不要自己 json.Marshal 成 []byte 再传**：
	// task.Submit.Params 是 any，框架内部还会 json.Marshal 一次，[]byte 会被编码成
	// base64 字符串，worker 拿到的是 "eyJ..." 而不是对象，报
	// "cannot unmarshal string into Go value of type survey.solidTaskParams"，
	// 任务重试三次后进死信。这类错提交时完全看不出来（202 照常返回）。
	params := solidTaskParams{
		ProjectID:     projectID,
		ResampleCount: in.ResampleCount,
		MergeCrossing: mergeCrossing,
		CheckExits:    in.CheckExits == nil || *in.CheckExits,
		Items:         items,
	}
	// 幂等键带导线 id 列表：同一批巷道重复点提交不会留下两套实体。
	idem := make([]string, 0, len(items))
	for _, it := range items {
		idem = append(idem, fmt.Sprintf("%d", it.TraverseID))
	}
	taskID, _, err := s.tasks.Submit(ctx, task.Submit{
		Type:      TypeSolidBuild,
		Title:     fmt.Sprintf("巷道实体生成（%d 条）", len(items)),
		Params:    params,
		ProjectID: ptrInt64OrNil(projectID),
		IdemExtra: "trav:" + strings.Join(idem, ","),
	})
	if err != nil {
		return nil, err
	}
	out.TaskID = taskID
	out.SolidIDs = make([]int64, 0, len(items))
	for _, it := range items {
		out.SolidIDs = append(out.SolidIDs, it.SolidID)
	}
	return out, nil
}

// ExecuteSolidBuild 真正的蒙皮 + 合并（任务与单测共用同一条代码路径）。
func (s *Service) ExecuteSolidBuild(
	ctx context.Context, mineID, userID int64, p solidTaskParams,
	report func(percent int, stage string),
) (*SolidBuildResult, error) {
	if report == nil {
		report = func(int, string) {}
	}
	res := &SolidBuildResult{SolidIDs: []int64{}, Warnings: []string{}}
	built := make([]builtSolid, 0, len(p.Items))

	total := len(p.Items)
	for i, it := range p.Items {
		report(5+i*70/total, fmt.Sprintf("蒙皮 %d/%d", i+1, total))
		b, err := s.buildOne(ctx, mineID, userID, it, p.ResampleCount)
		if err != nil {
			// 单条失败不整批失败：其余巷道的实体是有效成果，不能让一条坏数据
			// 把它们一起废掉（EX-53 的处置思路）。
			s.markSolidInvalid(ctx, mineID, it.SolidID, err)
			res.Warnings = append(res.Warnings, fmt.Sprintf("巷道 %s 构体失败：%v", it.TraverseCode, err))
			continue
		}
		built = append(built, *b)
		res.SolidIDs = append(res.SolidIDs, b.solidID)
		res.Warnings = append(res.Warnings, b.skin.Warnings...)
	}

	if p.MergeCrossing && len(built) >= 2 {
		report(80, "交叉巷道布尔并集")
		if err := s.mergeCrossing(ctx, mineID, userID, built, res); err != nil {
			var e *errs.Error
			if errors.As(err, &e) && e.Code == errs.CodeSolidBooleanFail {
				return nil, err
			}
			res.Warnings = append(res.Warnings, "布尔并集跳过："+err.Error())
		}
	}

	// 出口检查放在合并之后：合并会软删原实体，对已删的实体算出口是白算，
	// 而且合并后的端盖数量与位置都变了（一条巷道的端盖可能被另一条吃掉）。
	// 这是设计"服务端顺序不可调"里的倒数第二步，顺序错了检查的是不存在的几何。
	if p.CheckExits {
		report(90, "出口检查")
		for _, id := range res.SolidIDs {
			r, err := s.CheckExits(ctx, mineID, userID, id)
			if err != nil {
				// 单条失败不废整批：实体本身是有效成果，只是"还没通过出口检查"，
				// 闸门会拦住计量。用户可以在 PG-62 单独重跑这条。
				res.Warnings = append(res.Warnings, fmt.Sprintf(
					"实体 %d 出口检查失败：%v", id, err))
				continue
			}
			res.Warnings = append(res.Warnings, r.Warnings...)
			if r.FalseCount > 0 {
				res.Warnings = append(res.Warnings, fmt.Sprintf(
					"实体 %d 检出 %d 处假出口/疑似破面：请在 PG-62 出口清单里确认后才能进入计量",
					id, r.FalseCount))
			}
		}
	}

	report(100, "完成")
	return res, nil
}

// builtSolid 一条已蒙皮完成的实体（内存态，几何还带着，供合并用）。
type builtSolid struct {
	solidID    int64
	traverseID int64
	wkt        string
	volume     float64
	skin       *geom.SkinResult
}

// buildOne 单条巷道的蒙皮与落库。
func (s *Service) buildOne(
	ctx context.Context, mineID, userID int64, it solidBuildItem, resampleN int,
) (*builtSolid, error) {
	rings, err := s.repo.SectionRings(ctx, mineID, it.TraverseID)
	if err != nil {
		return nil, err
	}
	if len(rings) < solidMinSections {
		return nil, errs.New(errs.CodeSectionFew, fmt.Sprintf(
			"断面数 %d，至少需要 %d 个（BR-33）", len(rings), solidMinSections))
	}

	secs := make([]geom.SkinSection, 0, len(rings))
	for _, r := range rings {
		if r.Station == nil {
			return nil, errs.New(errs.CodeSectionParam, fmt.Sprintf(
				"断面 %s 没有桩号：无法确定它在巷道上的位置", r.SectionNo))
		}
		pts, perr := geom.ParsePolygonZWKT(r.GeomWKT)
		if perr != nil {
			return nil, errs.New(errs.CodeSectionParam, fmt.Sprintf(
				"断面 %s 的轮廓解析失败：%v", r.SectionNo, perr))
		}
		secs = append(secs, geom.SkinSection{Station: *r.Station, Ring: pts})
	}

	// 断面简化（2026-12-05）：删掉"可由相邻断面线性插值代替"的中间断面。
	//
	// 只影响这次构体用的几何，不动断面表里的任何一条数据——等截面直段的中间
	// 断面本来就落在首末顶点的连线上，删掉后体积一点不差，面数却从 650 降到 20。
	// 为什么不用"共面合并"：CGAL 用精确有理数校验"面内所有点严格共面"，
	// 浮点算出来的斜顶板必然差 1e-6，合并出来的大体直接被判非法（见 simplify.go）。
	secs, removed := geom.SimplifySections(secs, geom.SectSimplifyTolM)

	skin, err := geom.Skin(geom.SkinInput{Sections: secs, ResampleN: resampleN})
	if err != nil {
		return nil, wrapSolidErr(err)
	}

	// 流形判据：开口/非流形必须在送进 SFCGAL 之前拦掉。
	// CG_MakeSolid 对破面不会报错，它会安静地给出一个"看起来像体积"的数。
	if m := geom.CheckManifold(skin.Faces); !m.IsClosed {
		e := errs.New(errs.CodeSolidSelfInt, fmt.Sprintf(
			"实体不闭合：开口边 %d 条、非流形边 %d 条"+
				"（通常是相邻断面点数没统一，或断面偏移方向相反）",
			m.OpenEdges, m.NonManifold))
		e.Details = map[string]any{"openEdges": m.OpenEdges, "nonManifoldEdges": m.NonManifold}
		return nil, e
	}

	// 棱柱公式与三角面有向体积互校：两者算的是同一个量，差太多说明
	// 断面形状在相邻两站之间变化剧烈（现场常见于断面录错），要先回去看数据。
	if skin.VolumePrism > 0 {
		if d := math.Abs(skin.VolumeMesh-skin.VolumePrism) / skin.VolumePrism; d > prismMeshTolerance {
			skin.Warnings = append(skin.Warnings, fmt.Sprintf(
				"棱柱公式 %.3f m³ 与三角面体积 %.3f m³ 相差 %.2f%%（容差 %.1f%%）："+
					"相邻断面形状变化过大，建议检查断面是否录错",
				skin.VolumePrism, skin.VolumeMesh, d*100, prismMeshTolerance*100))
		}
	}

	// 重采样切角会让断面面积略缩（弧长等分点之间连的是弦）。对首尾断面
	// 面积做一次对照，差得明显就提醒用户抬高重采样点数，而不是让体积悄悄偏小。
	for i, r := range rings {
		if r.Area == nil || *r.Area <= 0 || i >= len(skin.SectionAreas) {
			continue
		}
		if d := math.Abs(skin.SectionAreas[i]-*r.Area) / *r.Area; d > prismMeshTolerance {
			skin.Warnings = append(skin.Warnings, fmt.Sprintf(
				"断面 %s 重采样后面积 %.4f m² 与原面积 %.4f m² 相差 %.2f%%："+
					"断面顶点偏少，建议提高重采样点数", r.SectionNo,
				skin.SectionAreas[i], *r.Area, d*100))
			break
		}
	}

	wkt := geom.PolyhedralWKT(skin.Vertices, skin.Faces)

	// 体积用棱柱公式（ALG-21 的规定口径），**不再调 SFCGAL 的 CG_Volume**。
	//
	// 为什么改：实测 CG_Volume(CG_MakeSolid(...)) 对这条 60 m / 13 断面 / 650 面
	// 的拱巷实体要 **4 分 38 秒**（同一实例上 98 面的矩形实体 1.5 s，随面数超线性
	// 恶化），一条 400 m 主巷约 4 分钟，100 条就是 5.7 小时——月度验收窗口放不下。
	// 而它换来的精度是 0：本算例 CG_Volume = 499.452403、棱柱公式 = 499.452，
	// 差 0.4 毫米级。CGAL 用的是精确有理数内核，坐标位数（几千到几万米、带小数）
	// 直接决定运算规模，降到 3 位小数也没变快（实测 5 分 08 秒）。
	//
	// 几何有效性不因此失守：闭合性与非流形边在 CheckManifold 里已经拦过，
	// 三角面体积（散度定理）与棱柱公式的互校仍在下面做——两者差 >0.5% 说明
	// 断面形态变化过大或绕向有问题，会带告警落库。
	vol := skin.VolumePrism
	if vol <= 0 {
		return nil, errs.New(errs.CodeSolidSelfInt, fmt.Sprintf(
			"棱柱公式体积 = %.6f m³（非正数）：断面面积或桩号异常", vol))
	}

	if err := s.repo.UpdateSolidResult(ctx, nil, &TunnelSolid{
		ID: it.SolidID, MineID: mineID,
		FaceCount: int64(skin.FaceCount), VertexCount: int64(skin.VertexCount),
		Volume: ptrFloat(roundTo(vol, 3)),
		// 单条实体的 before 就是它自己：真正的"合并前"要等 mergeCrossing 才知道。
		VolumeBeforeMerge: ptrFloat(roundTo(vol, 3)),
		BBoxWKT:           bboxWKT(skin.Vertices),
		// 几何必须落库：ALG-23 的出口检查与 ALG-24 的布尔裁剪都从这一列读。
		// 只落体积不落几何的实体，事后既查不了出口，也裁不了岔口。
		GeomWKT:  wkt,
		IsClosed: true, IsSelfIntersect: false, ExitCheckPassed: false,
		MergedTunnelIDs: []int64{it.TraverseID},
		MergeRecordJSON: mustJSON(map[string]any{
			"op": "skin", "by": userID, "at": time.Now().Format(time.RFC3339),
			"resampleN": skin.ResampleN, "sections": len(rings),
			"sectionsRaw": len(rings), "sectionsSlim": len(secs),
			"sectRemoved": removed,
			"volumePrism": roundTo(skin.VolumePrism, 3),
			"volumeMesh":  roundTo(skin.VolumeMesh, 3),
			"flipped":     skin.Flipped,
		}),
		Status: "ready",
	}); err != nil {
		return nil, err
	}
	return &builtSolid{
		solidID: it.SolidID, traverseID: it.TraverseID,
		wkt: wkt, volume: vol, skin: skin,
	}, nil
}

// mergeCrossing 交叉巷道布尔并集（ALG-22）。
//
// M5-4 只做两两合并：三条以上互相穿插的巷道（真正的十字路口 + 联络道群）
// 需要链式 union，而每一步 union 都会把几何重新三角化、WKT 膨胀一次，
// 在这一批里做它只会让链路更难验证。三条以上时给告警，让实施先按两条处理。
func (s *Service) mergeCrossing(
	ctx context.Context, mineID, userID int64, built []builtSolid, res *SolidBuildResult,
) error {
	if len(built) > 2 {
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"本次提交 %d 条巷道：布尔并集只支持两两合并，其余实体保持独立", len(built)))
	}
	a, b := built[0], built[1]

	overlap, hit, err := s.repo.SolidOverlap(ctx, a.wkt, b.wkt)
	if err != nil {
		return errs.New(errs.CodeSolidBooleanFail, "SFCGAL 交叠判定失败").Wrap(err)
	}
	if !hit || overlap < overlapMinVolume {
		// 不相交是正常情况，不是错误：两条平行巷道本来就各算各的。
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"两条巷道无交叠（交叠 %.6f m³ < 阈值 %.3f m³），各自独立计量",
			overlap, overlapMinVolume))
		return nil
	}

	unionVol, unionWKT, err := s.repo.SolidUnion(ctx, a.wkt, b.wkt)
	if err != nil {
		return errs.New(errs.CodeSolidBooleanFail, "SFCGAL 布尔并集失败").Wrap(err)
	}
	// C1：合并前后体积必须自洽。CGAL 在退化输入下会静默给错，
	// 所以这一条不是"锦上添花的校验"，是判断布尔结果能不能用的唯一依据。
	want := a.volume + b.volume - overlap
	if d := math.Abs(unionVol - want); d > booleanTolerance*unionVol {
		e := errs.New(errs.CodeSolidBooleanFail, fmt.Sprintf(
			"布尔并集体积 %.6f m³ 与 %.6f − %.6f = %.6f m³ 相差 %.3f%%，超过 %.1f%% 容差："+
				"合并结果不可信，原实体保留",
			unionVol, a.volume+b.volume, overlap, want,
			d/unionVol*100, booleanTolerance*100))
		e.Details = map[string]any{
			"unionVolume": unionVol, "expected": want, "overlapVolume": overlap,
		}
		return e
	}

	newID, err := s.repo.PrepareSolid(ctx, nil, &TunnelSolid{
		MineID: mineID, Code: fmt.Sprintf("S-%d+%d", a.traverseID, b.traverseID),
		Status: "building", CreatedBy: userID,
		// 合并实体同样在建行时就写归属：它涉及两条导线，后续任何一条重建时
		// 都必须能通过 SupersedeByTraverse 找到它并让它让位。
		MergedTunnelIDs: []int64{a.traverseID, b.traverseID},
	})
	if err != nil {
		return err
	}
	if err := s.repo.UpdateSolidResult(ctx, nil, &TunnelSolid{
		ID: newID, MineID: mineID,
		FaceCount:   int64(a.skin.FaceCount + b.skin.FaceCount),
		VertexCount: int64(a.skin.VertexCount + b.skin.VertexCount),
		Volume:      ptrFloat(roundTo(unionVol, 3)),
		// volume_before_merge 记的是"不合并会算多少"，虚增量 = before − volume。
		VolumeBeforeMerge: ptrFloat(roundTo(a.volume+b.volume, 3)),
		BBoxWKT:           unionBBox(a.skin.Vertices, b.skin.Vertices),
		GeomWKT:           unionWKT,
		IsClosed:          true, IsSelfIntersect: false, ExitCheckPassed: false,
		MergedTunnelIDs: []int64{a.traverseID, b.traverseID},
		MergeRecordJSON: mustJSON(map[string]any{
			"op": "3DUnion", "by": userID, "at": time.Now().Format(time.RFC3339),
			"inputs": []map[string]any{
				{"traverseId": a.traverseID, "solidId": a.solidID, "volume": roundTo(a.volume, 3)},
				{"traverseId": b.traverseID, "solidId": b.solidID, "volume": roundTo(b.volume, 3)},
			},
			"vOverlap":       roundTo(overlap, 3),
			"vUnion":         roundTo(unionVol, 3),
			"sourceSolidIds": []int64{a.solidID, b.solidID},
		}),
		Status: "ready",
	}); err != nil {
		return err
	}

	// 原实体软删：列表里只留合并后的一条"当前实体"。
	// 设计说"7 天后按 deleted_at 软删"，这里是立即软删——留着两份当前实体会让
	// 后续算量不知道取哪个，而追溯靠新行的 merge_record.sourceSolidIds。
	if err := s.repo.DB().WithContext(ctx).Exec(
		`UPDATE sur_solid SET deleted_at = now(), updated_at = now()
		 WHERE mine_id = ? AND id IN (?, ?)`, mineID, a.solidID, b.solidID).Error; err != nil {
		return err
	}

	res.SolidIDs = []int64{newID}
	res.Merged = true
	return nil
}

// ===== 查询 =====

// ListSolids 实体列表。
func (s *Service) ListSolids(ctx context.Context, mineID int64, status string, limit, offset int) ([]SolidView, int, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > maxSectionPageSize {
		return nil, 0, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"limit %d 超出上限 %d", limit, maxSectionPageSize))
	}
	if offset < 0 {
		offset = 0
	}
	if st := strings.TrimSpace(status); st != "" && st != "building" && st != "ready" && st != "invalid" {
		return nil, 0, errs.New(errs.CodeBadParam, "status 只能是 building / ready / invalid")
	}
	rows, total, err := s.repo.ListSolids(ctx, mineID, status, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	out := make([]SolidView, 0, len(rows))
	for i := range rows {
		out = append(out, viewOfSolid(&rows[i]))
	}
	return out, total, nil
}

// GetSolid 实体详情。
func (s *Service) GetSolid(ctx context.Context, mineID, id int64) (*SolidView, error) {
	row, err := s.repo.GetSolid(ctx, mineID, id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, notFound("巷道实体")
		}
		return nil, err
	}
	v := viewOfSolid(row)
	return &v, nil
}

// markSolidInvalid 把实体标成无效并留下原因，避免前端看到永久"生成中"。
func (s *Service) markSolidInvalid(ctx context.Context, mineID, solidID int64, cause error) {
	msg := cause.Error()
	if len([]rune(msg)) > 500 {
		msg = string([]rune(msg)[:500])
	}
	_ = s.repo.DB().WithContext(ctx).Exec(
		`UPDATE sur_solid SET status = 'invalid', is_closed = false,
			merge_record = ?::jsonb, validated_at = now(), updated_at = now()
		 WHERE mine_id = ? AND id = ? AND deleted_at IS NULL`,
		toJSONString(map[string]any{"op": "skin", "error": msg}), mineID, solidID)
}

// ===== 视图与工具 =====

func viewOfSolid(r *SolidRow) SolidView {
	v := SolidView{
		ID: r.ID, Code: r.Code, TraverseID: r.TraverseID,
		TraverseCode: r.TraverseCode, TunnelName: r.TunnelName,
		FaceCount: r.FaceCount, VertexCount: r.VertexCount,
		Volume: r.Volume, VolumeBeforeMerge: r.VolumeBeforeMerge,
		IsClosed: r.IsClosed, IsSelfIntersect: r.IsSelfIntersect,
		ExitCheckPassed: r.ExitCheckPassed, Status: r.Status,
		BBox: r.BBoxWKT, CreatedAt: r.CreatedAt, Version: r.Version,
		MergedTraverseIDs: parsePgIntArray(r.MergedTunnelIDs),
	}
	if r.ValidatedAt != nil {
		v.ValidatedAt = *r.ValidatedAt
	}
	if r.MergeRecord != nil && *r.MergeRecord != "" {
		v.MergeRecord = json.RawMessage(*r.MergeRecord)
	}
	// 虚增量：只有合并过的实体才有（单条实体 before 就是它自己）。
	if r.Volume != nil && r.VolumeBeforeMerge != nil && len(v.MergedTraverseIDs) >= 2 {
		d := roundTo(*r.VolumeBeforeMerge-*r.Volume, 3)
		v.VirtualVolume = &d
	}
	return v
}

// parsePgIntArray 解析 "{1,2}" 形式的 pg 数组文本。
func parsePgIntArray(s string) []int64 {
	t := strings.TrimSpace(s)
	t = strings.TrimPrefix(t, "{")
	t = strings.TrimSuffix(t, "}")
	if t == "" {
		return []int64{}
	}
	out := make([]int64, 0, 4)
	for _, p := range strings.Split(t, ",") {
		var v int64
		if _, err := fmt.Sscanf(strings.TrimSpace(p), "%d", &v); err == nil {
			out = append(out, v)
		}
	}
	return out
}

// checkStationMonotonic 桩号必须严格递增（70002）。
func checkStationMonotonic(rings []SectionRingRow) string {
	for i := 1; i < len(rings); i++ {
		a, b := rings[i-1], rings[i]
		if a.Station == nil || b.Station == nil {
			continue
		}
		if !(*b.Station > *a.Station) {
			return fmt.Sprintf("桩号非单调：第 %d 个断面 %.3f 未大于前一个 %.3f（70002）",
				i+1, *b.Station, *a.Station)
		}
	}
	return ""
}

// checkSectionsClosed 断面必须闭合（70001）。
func checkSectionsClosed(rings []SectionRingRow) string {
	for _, r := range rings {
		if !r.IsClosed {
			return fmt.Sprintf("断面 %s 未闭合（70001）", r.SectionNo)
		}
	}
	return ""
}

// solidCodeOf 生成实体编号。
//
// 用导线 id 打头：实体是"巷道的一段"，编号里带上可追溯的标识，
// 现场看编号就知道是哪条巷。多巷道同批时加 -id 后缀避免唯一索引冲突。
func solidCodeOf(it *solidBuildItem, multi bool) string {
	if multi {
		return fmt.Sprintf("S-%d-%d", it.TraverseID, time.Now().UnixNano()%100000)
	}
	return fmt.Sprintf("S-%d", it.TraverseID)
}

func dedupeIDs(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func skippedSummary(skipped []SkippedTraverse) string {
	parts := make([]string, 0, len(skipped))
	for _, s := range skipped {
		name := s.TraverseCode
		if name == "" {
			name = fmt.Sprintf("#%d", s.TraverseID)
		}
		parts = append(parts, name+"："+s.Reason)
	}
	return "没有任何巷道可以构体。" + strings.Join(parts, "；")
}

// bboxWKT 顶点集的二维包围盒（sur_solid.bbox 是 geometry(Polygon,0)）。
func bboxWKT(verts [][3]float64) string {
	if len(verts) == 0 {
		return ""
	}
	minX, minY := verts[0][0], verts[0][1]
	maxX, maxY := minX, minY
	for _, v := range verts {
		if v[0] < minX {
			minX = v[0]
		}
		if v[0] > maxX {
			maxX = v[0]
		}
		if v[1] < minY {
			minY = v[1]
		}
		if v[1] > maxY {
			maxY = v[1]
		}
	}
	return geom.Polygon2DWKT(minX, minY, maxX, maxY)
}

func unionBBox(a, b [][3]float64) string {
	all := make([][3]float64, 0, len(a)+len(b))
	all = append(all, a...)
	all = append(all, b...)
	return bboxWKT(all)
}

// toJSONString 序列化成 JSON 文本（给 ::jsonb 参数用），失败时给 "{}"。
func toJSONString(m map[string]any) string {
	raw, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

// wrapSolidErr 把 pkg/geom 的哨兵错误翻译成业务码。
// 蒙皮的失败都是"输入几何不成立"，归 70009，让用户回去改断面。
func wrapSolidErr(err error) error {
	if err == nil {
		return nil
	}
	var e *errs.Error
	if errors.As(err, &e) {
		return e
	}
	return errs.New(errs.CodeSectionParam, err.Error()).Wrap(err)
}

// ptrInt64OrNil 0 视为"没有项目"，返回 nil 而不是指向 0 的指针。
// 指向 0 的指针会让 sys_task.project_id 写入 0，而它是外键——直接违反约束。
func ptrInt64OrNil(v int64) *int64 {
	if v == 0 {
		return nil
	}
	return &v
}
