// grade_service.go 腰线生成（ALG-25 / API-141 / PG-64）。
//
// 链路：巷道中线 + 测站（顶板高）→ 展点得里程与高程 → ALG-25 校验 →
// 首末趋势延伸 → 按加密点距插点 → 落 sur_grade_line。
//
// 三处口径必须先讲清：
//
//  1. **腰线的高程取自测站顶板高**（设计 ALG-25 输入表「由导线点与顶板高生成三维线」），
//     不是测点本身的 Z。测点 Z 是仪器中心或导线点，通常落在底板附近；拿它当腰线，
//     整条线会沉到巷道底下，而坡度完全正确——最难查的一类错。所以顶板高缺失时
//     只降级为「测点 Z」并**显式告警**，不静默。
//
//  2. **测站要先按里程排序**。测站按 id 升序读出来是"录入顺序"，与导线走向可能相反
//     （现场先量终点再往回量很常见）。不排序就按录入顺序算坡度，得到的是反向的线：
//     平均坡度符号会整体反掉，而 |坡度| 完全正确。
//
//  3. **里程非递增复用 70002**（与"步距非单调"同一个码）。排序之后真正会撞这个
//     错误的只剩一种情况：两个测站投影到中线同一位置（重合或垂直重叠），此时段长
//     为 0、坡度是 ±Inf，而 Inf 参与比较会让所有判据"看起来都通过"。
package survey

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
	"github.com/daoyuntech/webmine/pkg/geom"
)

const (
	// gradeMaxExtend 首/末延伸距离上限（m）。500 m 已经远超任何"趋势延伸"的
	// 实际用法（现场一般 0~20 m）；再大就不是延伸而是画一条新巷道的假想线。
	gradeMaxExtend = 500.0
	// gradeMaxDensify 加密点距上限（m）。设成 100 是为了挡住"把 0.001 当成米"
	// 这类误填——那会让 1 km 巷道插出 100 万个点，任务卡死、库也被撑爆。
	gradeMaxDensify = 100.0
	// gradeDefaultDensify 默认加密点距（m），取自设计 ALG-25 输入表的 5.0。
	// 注意 DDL 的列默认值是 1：设计值优先，落库时显式写入，不靠列默认。
	gradeDefaultDensify = 5.0
	// gradeMaxPoints 加密后点数上限。1 km 巷道按 5 m 是 200 点，2 万点足够
	// 覆盖 20 km 的运输大巷；超过它一定是参数填错了。
	gradeMaxPoints = 20000
	// gradeMaxSlopeBound 坡度上限的合法区间上界（1.0 = 100% = 45°）。
	// 再陡的"腰线"在工程上不存在，多半是把百分数当小数填了（15 而不是 0.15）。
	gradeMaxSlopeBound = 1.0
	// gradeMaxResidualTol 残差容差上限（m）。容差给到 5 m 就等于关掉这条校验，
	// 不能让它被当成"消除报错"的开关。
	gradeMaxResidualTol = 5.0
)

// GradeBuildRequest API-141 请求体。
//
// TunnelID 与 TraverseID 二选一：界面从巷道列表进来传前者，从导线页跳过来传后者。
// 两个都不传就用不了——不设"默认第一条巷道"，那会让用户在完全没意识到的情况下
// 把腰线生成到别人的巷道上。
type GradeBuildRequest struct {
	TunnelID   *int64 `json:"tunnelId"`
	TraverseID *int64 `json:"traverseId"`
	// Code 腰线编号。留空取 "GL-<巷道编号>"。同巷道同编号会覆盖（见 repo 注释）。
	Code        string  `json:"code"`
	ExtendStart float64 `json:"extendStart"`
	ExtendEnd   float64 `json:"extendEnd"`
	DensifyDist float64 `json:"densifyDist"`
	// MaxSlope 常规坡度上限（小数）。留空取 0.15。
	MaxSlope float64 `json:"maxSlope"`
	// TolResidual 残差容差（m）。留空取 0.05。
	TolResidual float64 `json:"tolResidual"`
	// Datum 高程基准：roof（顶板，默认）/ floor（底板）/ center（测点）。
	Datum string `json:"datum"`
	// ZOffset 相对基准面的偏移（m），负值向下。用来生成"顶板下 1 m"这类腰线。
	ZOffset float64 `json:"zOffset"`
	// AckNonMonotonic 确认"这条巷道本来就有反坡"（如先上后下的甩车道）。
	//
	// 默认 false：驼峰是现场最常见的错，必须让用户看见并确认。确认后仍落库，
	// 但 is_monotonic 记为 false——这个字段存在的意义就是留下"我们知道它不单调"。
	AckNonMonotonic bool `json:"ackNonMonotonic"`
}

// GradeStationPoint 展点后的一个腰线点（界面上的"逐点高程"表）。
type GradeStationPoint struct {
	Seq       int     `json:"seq"`
	StationNo string  `json:"stationNo"`
	L         float64 `json:"l"`
	Z         float64 `json:"z"`
	// Offset 测站到中线的垂距（m）。> 0.5 说明这个点不在中线上，展点结果可疑。
	Offset float64 `json:"offset"`
	// ZSource roof / floor / center / fallback（顶板高缺失时降级）。
	ZSource string `json:"zSource"`
}

// GradeProfilePoint 剖面图的一个点（加密后）。
type GradeProfilePoint struct {
	L float64 `json:"l"`
	Z float64 `json:"z"`
	// Slope 该点所在段的坡度（小数）。剖面图的坡度色带按它上色。
	Slope float64 `json:"slope"`
	// Extended 是否落在首/末延伸段上（界面用虚线画）。
	Extended bool `json:"extended"`
}

// GradeSegmentView 逐段坡度。
type GradeSegmentView struct {
	Index int     `json:"index"`
	L0    float64 `json:"l0"`
	L1    float64 `json:"l1"`
	Z0    float64 `json:"z0"`
	Z1    float64 `json:"z1"`
	// Slope 小数（0.005 = 5‰）。前端自己乘 1000 显示 ‰。
	Slope float64 `json:"slope"`
	// Permille / Percent 展示用派生值，避免前端各写一遍换算。
	Permille float64 `json:"permille"`
	Percent  float64 `json:"percent"`
	// OverLimit 是否超出常规坡度（前端标红）。
	OverLimit bool `json:"overLimit"`
}

// GradeIssueView 判定项。
type GradeIssueView struct {
	Kind     string `json:"kind"`
	Index    int    `json:"index"`
	Message  string `json:"message"`
	Blocking bool   `json:"blocking"`
}

// GradeView 腰线视图（PG-64 右栏）。
type GradeView struct {
	ID         int64  `json:"id"`
	TunnelID   int64  `json:"tunnelId"`
	TunnelNo   string `json:"tunnelNo"`
	TunnelName string `json:"tunnelName"`
	Code       string `json:"code"`

	Length      float64 `json:"length"`
	PointCount  int     `json:"pointCount"`
	ExtendStart float64 `json:"extendStart"`
	ExtendEnd   float64 `json:"extendEnd"`
	DensifyDist float64 `json:"densifyDist"`

	// AvgSlope 有符号（下坡为负），MaxSlope 取绝对值。都是小数。
	AvgSlope         float64 `json:"avgSlope"`
	MaxSlope         float64 `json:"maxSlope"`
	AvgSlopePermille float64 `json:"avgSlopePermille"`
	MaxSlopePermille float64 `json:"maxSlopePermille"`
	SlopeDirection   string  `json:"slopeDirection"`
	IsMonotonic      bool    `json:"isMonotonic"`

	Segments []GradeSegmentView  `json:"segments"`
	Points   []GradeStationPoint `json:"points"`
	Profile  []GradeProfilePoint `json:"profile"`

	Residuals   []float64 `json:"residuals"`
	Kinks       []float64 `json:"kinks"`
	MaxResidual float64   `json:"maxResidual"`
	MaxKink     float64   `json:"maxKink"`

	Issues   []GradeIssueView `json:"issues"`
	Warnings []string         `json:"warnings"`

	Datum   string  `json:"datum"`
	ZOffset float64 `json:"zOffset"`

	// Centerline 巷道中线 WKT（界面画平面图用；不影响腰线本身）。
	Centerline string `json:"centerline,omitempty"`
	CreatedAt  string `json:"createdAt,omitempty"`
	Version    int    `json:"version"`
}

// BuildGradeLine 生成并保存腰线。
func (s *Service) BuildGradeLine(ctx context.Context, mineID, userID int64, in GradeBuildRequest) (*GradeView, error) {
	if err := normalizeGradeRequest(&in); err != nil {
		return nil, err
	}

	tun, err := s.resolveGradeTunnel(ctx, mineID, in)
	if err != nil {
		return nil, err
	}
	if in.Code == "" {
		in.Code = "GL-" + tun.TunnelNo
	}
	// 列宽 64：编号 + 前缀在正常使用下远不到，但截断比 22001 好——
	// 用户把巷道编号写成 60 个字符时，报"腰线编号过长"他改得动，
	// 报"value too long for type character varying(64)"他要问开发。
	in.Code = truncateRunes(in.Code, 64)
	centerline, err := parseCenterline(tun.CenterlineWKT)
	if err != nil {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"巷道 %s 的中线不可用（%v）：请先在 PG-60 补录测站", tun.TunnelNo, err))
	}

	warns := []string{}
	if tun.TraverseID == nil {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"巷道 %s 没有关联的导线（tunnel_no 与任何导线编号都不匹配）：无法读取测站，请先重新派生巷道",
			tun.TunnelNo))
	}
	stations, err := s.repo.ListStations(ctx, mineID, *tun.TraverseID)
	if err != nil {
		return nil, err
	}
	if len(stations) < 2 {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"巷道 %s 只有 %d 个测站，腰线至少要 2 个：请先在 PG-60 补录测站",
			tun.TunnelNo, len(stations)))
	}

	for index := range centerline {
		centerline[index].Z = 0
	}
	pts, stationViews, warns, err := projectStations(centerline, stations, in, warns)
	if err != nil {
		return nil, err
	}

	res, calcErr := calc.BuildGradeLine(pts, calc.GradeOptions{
		MaxSlope: in.MaxSlope, TolResidual: in.TolResidual,
	})
	if res == nil {
		// res 为空只可能是点数不足这类硬错；此时 calcErr 一定有值。
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf("腰线计算失败：%v", calcErr))
	}

	// 里程非递增（70002）要单独报：它不是"数据抄错"，而是两个测站投影重合，
	// 用户要回 PG-60 看这两个站是不是重复录入了。
	for _, it := range res.Issues {
		if it.Kind == calc.GradeNotIncreasing {
			return nil, errs.New(errs.CodeStepNonMono, it.Msg)
		}
	}
	if calcErr != nil {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf("腰线计算失败：%v", calcErr))
	}

	// 阻断性判定：非单调（70006）与残差超限（70012）。驼峰可被明确确认后放行。
	// ack 的语义是"我确认这条腰线的形状就是对的"。驼峰的数据必然同时偏离坡线
	// （先上后下，中间点相对首末连线本来就有残差），所以只放行 non_monotonic
	// 而继续拦 residual，等于 ack 永远用不了——用户会以为按钮坏了。
	// 因此 ack 一并放行残差，但每一条都留告警，事后能查。
	var blocks []calc.GradeIssue
	for _, it := range res.Blocking() {
		if in.AckNonMonotonic {
			warns = append(warns, "已确认异常坡度形态，按事实落库（请自行核对逐点高程）："+it.Msg)
			continue
		}
		blocks = append(blocks, it)
	}
	if len(blocks) > 0 {
		return nil, gradeBlockError(blocks, res)
	}

	// 首末趋势延伸：按**首段/末段**坡度延续，不用平均坡度。
	// 平均坡度会把"先陡后缓"的巷道延伸段拉平，延伸线与实际走向对不上；
	// 而"趋势延伸"这个词指的就是接在端点上的那股趋势。
	line, profileBuilt, extWarns, err := extendAndDensify(centerline, pts, res, in)
	if err != nil {
		return nil, err
	}
	warns = append(warns, extWarns...)
	if len(line) > gradeMaxPoints {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"加密后 %d 个点超过上限 %d：请把加密点距从 %.2f m 调大（或缩短巷道）",
			len(line), gradeMaxPoints, in.DensifyDist))
	}

	wkt, err := calc.LineStringZWKT(line)
	if err != nil {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf("腰线几何不可用：%v", err))
	}

	row := &GradeLineRow{
		TunnelID:    tun.ID,
		Code:        in.Code,
		GeomWKT:     wkt,
		ExtendStart: in.ExtendStart,
		ExtendEnd:   in.ExtendEnd,
		DensifyDist: in.DensifyDist,
		AvgSlope:    &res.AvgSlope,
		MaxSlope:    &res.MaxSlope,
		IsMonotonic: res.IsMonotonic,
	}
	dir := res.Direction
	row.SlopeDirection = &dir
	view := buildGradeView(res, row, tun, in, stationViews, profileBuilt, warns)
	view.Centerline = tun.CenterlineWKT
	row.DetailSnapshot, err = json.Marshal(view)
	if err != nil {
		return nil, err
	}
	if err := s.repo.UpsertGradeLine(ctx, nil, mineID, userID, row); err != nil {
		return nil, err
	}

	view.ID, view.Version = row.ID, row.Version
	return view, nil
}

// ListGradeLines 腰线列表（PG-64 右栏"已有腰线"）。
func (s *Service) ListGradeLines(ctx context.Context, mineID, tunnelID int64) ([]GradeView, error) {
	rows, err := s.repo.ListGradeLines(ctx, mineID, tunnelID, 200)
	if err != nil {
		return nil, err
	}
	out := make([]GradeView, 0, len(rows))
	for i := range rows {
		r := rows[i]
		if len(r.DetailSnapshot) > 0 {
			var saved GradeView
			if err := json.Unmarshal(r.DetailSnapshot, &saved); err != nil {
				return nil, err
			}
			saved.ID, saved.Version, saved.CreatedAt = r.ID, r.Version, r.CreatedAt
			out = append(out, saved)
			continue
		}
		v := GradeView{
			ID: r.ID, TunnelID: r.TunnelID, Code: r.Code,
			Length: derefF(r.Length), PointCount: r.PointCount,
			ExtendStart: r.ExtendStart, ExtendEnd: r.ExtendEnd, DensifyDist: r.DensifyDist,
			AvgSlope: derefF(r.AvgSlope), MaxSlope: derefF(r.MaxSlope),
			SlopeDirection: derefStr(r.SlopeDirection), IsMonotonic: r.IsMonotonic,
			Segments: []GradeSegmentView{}, Points: []GradeStationPoint{},
			Profile: []GradeProfilePoint{}, Residuals: []float64{}, Kinks: []float64{},
			Issues: []GradeIssueView{}, Warnings: []string{},
			CreatedAt: r.CreatedAt, Version: r.Version,
		}
		v.AvgSlopePermille = roundTo(v.AvgSlope*1000, 2)
		v.MaxSlopePermille = roundTo(v.MaxSlope*1000, 2)
		geometry, parseErr := parseCenterline(r.GeomWKT)
		if parseErr != nil {
			return nil, parseErr
		}
		v.Warnings = append(v.Warnings, "历史腰线仅保留几何，无法还原原始测站与残差。")
		chainage := -r.ExtendStart
		for index, point := range geometry {
			if index > 0 {
				previous := geometry[index-1]
				chainage += math.Hypot(point.E-previous.E, point.N-previous.N)
			}
			slope := v.AvgSlope
			if index+1 < len(geometry) {
				next := geometry[index+1]
				if span := math.Hypot(next.E-point.E, next.N-point.N); span > 0 {
					slope = (next.Z - point.Z) / span
				}
			} else if index > 0 {
				slope = v.Profile[index-1].Slope
			}
			v.Profile = append(v.Profile, GradeProfilePoint{L: roundTo(chainage, 3), Z: point.Z, Slope: slope, Extended: chainage < -1e-6 || chainage > v.Length-r.ExtendStart-r.ExtendEnd+1e-6})
		}
		out = append(out, v)
	}
	return out, nil
}

// ===== 内部 =====

// normalizeGradeRequest 补默认值并做区间校验。
//
// 所有上限都是"挡住误填"而不是"业务规则"：延伸 500 m、加密 100 m、坡度 100%、
// 容差 5 m。每一项超限时的文案都点明"多半是单位或数量级填错了"，否则用户
// 只会看到一句"参数非法"，然后一遍遍微调。
func normalizeGradeRequest(in *GradeBuildRequest) error {
	if in.TunnelID == nil && in.TraverseID == nil {
		return errs.New(errs.CodeBadParam, "请先选择巷道（或来源导线）再生成腰线")
	}
	if in.ExtendStart < 0 || in.ExtendEnd < 0 {
		return errs.New(errs.CodeBadParam, "首/末延伸距离不能为负")
	}
	if in.ExtendStart > gradeMaxExtend || in.ExtendEnd > gradeMaxExtend {
		return errs.New(errs.CodeBadParam, fmt.Sprintf(
			"延伸距离上限 %.0f m（本次首端 %.1f、末端 %.1f）：再长就不是趋势延伸了，请核对单位",
			gradeMaxExtend, in.ExtendStart, in.ExtendEnd))
	}
	if in.DensifyDist == 0 {
		in.DensifyDist = gradeDefaultDensify
	}
	if in.DensifyDist < 0 {
		return errs.New(errs.CodeBadParam, "加密点距不能为负")
	}
	if in.DensifyDist > gradeMaxDensify {
		return errs.New(errs.CodeBadParam, fmt.Sprintf(
			"加密点距上限 %.0f m（本次 %.3f）：请核对单位是否为米", gradeMaxDensify, in.DensifyDist))
	}
	if in.MaxSlope == 0 {
		in.MaxSlope = calc.DefaultGradeMaxSlope
	}
	if in.MaxSlope < 0 || in.MaxSlope > gradeMaxSlopeBound {
		return errs.New(errs.CodeBadParam, fmt.Sprintf(
			"坡度上限应填小数（0.15 = 15%%，本次 %.4f）：填 15 会被当成 1500%%", in.MaxSlope))
	}
	if in.TolResidual == 0 {
		in.TolResidual = calc.DefaultGradeResidualTol
	}
	if in.TolResidual < 0 || in.TolResidual > gradeMaxResidualTol {
		return errs.New(errs.CodeBadParam, fmt.Sprintf(
			"残差容差应在 0~%.1f m 之间（本次 %.3f）：容差给太大等于关掉这条校验",
			gradeMaxResidualTol, in.TolResidual))
	}
	switch in.Datum {
	case "":
		in.Datum = "roof"
	case "roof", "floor", "center":
	default:
		return errs.New(errs.CodeBadParam,
			fmt.Sprintf("高程基准只能是 roof / floor / center（本次 %q）", in.Datum))
	}
	if math.Abs(in.ZOffset) > 50 {
		return errs.New(errs.CodeBadParam, fmt.Sprintf(
			"高程偏移上限 ±50 m（本次 %.2f）：腰线是巷道侧的基准线，不会离基准面这么远", in.ZOffset))
	}
	return nil
}

// resolveGradeTunnel 按 tunnelId 或 traverseId 定位巷道。
//
// 传 traverseId 时先派生一次巷道：用户从 PG-60 跳过来时巷道可能还不存在，
// 让他先回列表点一次"从导线生成"是多一步无意义的操作。
func (s *Service) resolveGradeTunnel(ctx context.Context, mineID int64, in GradeBuildRequest) (*TunnelRow, error) {
	if in.TunnelID != nil {
		tun, err := s.repo.GetTunnel(ctx, mineID, *in.TunnelID)
		if err != nil {
			return nil, tunnelNotFound(err, *in.TunnelID)
		}
		return tun, nil
	}
	if _, err := s.repo.EnsureTunnels(ctx, nil, mineID, 0, []int64{*in.TraverseID}); err != nil {
		return nil, err
	}
	tun, err := s.repo.TunnelByTraverse(ctx, mineID, *in.TraverseID)
	if err != nil {
		return nil, tunnelNotFound(err, *in.TraverseID)
	}
	return tun, nil
}

func tunnelNotFound(err error, id int64) error {
	if errors.Is(err, ErrNotFound) {
		return errs.New(errs.CodeBadParam, fmt.Sprintf(
			"巷道/导线 %d 不存在或不属于本矿山；若还没建巷道，请先在 PG-64 点「从导线生成巷道」", id))
	}
	return err
}

// parseCenterline 把 LINESTRING Z 文本转成点列。
func parseCenterline(wkt string) ([]calc.Point3, error) {
	coords, err := geom.ParseLineStringZWKT(wkt)
	if err != nil {
		return nil, err
	}
	out := make([]calc.Point3, len(coords))
	for i, c := range coords {
		out[i] = calc.Point3{E: c[0], N: c[1], Z: c[2]}
	}
	return out, nil
}

// projectStations 把测站投影到中线，得到按里程排序的展点。
func projectStations(centerline []calc.Point3, stations []Station, in GradeBuildRequest, warns []string) (
	[]calc.GradePoint, []GradeStationPoint, []string, error,
) {
	type row struct {
		l      float64
		z      float64
		offset float64
		no     string
		src    string
	}
	rows := make([]row, 0, len(stations))
	fallback := 0
	for _, st := range stations {
		l, off, err := calc.ProjectOnPolyline3(centerline, calc.Point3{E: st.Geom.E, N: st.Geom.N})
		if err != nil {
			return nil, nil, warns, errs.New(errs.CodeBadParam,
				fmt.Sprintf("测站 %s 无法投影到中线：%v", st.StationNo, err))
		}
		var z float64
		src := in.Datum
		switch in.Datum {
		case "floor":
			if st.FloorElev != nil {
				z = *st.FloorElev
			} else {
				z, src = st.Geom.Z, "fallback"
			}
		case "center":
			z = st.Geom.Z
		default: // roof
			if st.RoofElev != nil {
				z = *st.RoofElev
			} else {
				z, src = st.Geom.Z, "fallback"
			}
		}
		if src == "fallback" {
			fallback++
		}
		rows = append(rows, row{l: l, z: z + in.ZOffset, offset: off, no: st.StationNo, src: src})
		if off > 0.5 {
			warns = append(warns, fmt.Sprintf(
				"测站 %s 距中线 %.2f m（> 0.5 m）：展点结果可疑，请核对该站坐标是否录错",
				st.StationNo, off))
		}
	}
	if fallback > 0 {
		warns = append(warns, fmt.Sprintf(
			"有 %d 个测站没有%s高程，已用测点 Z 代替：这类点的腰线高程不可信，请补齐顶/底板高",
			fallback, datumLabel(in.Datum)))
	}

	// 按里程排序：录入顺序可能与导线走向相反（见文件头第 2 条）。
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].l < rows[j].l })

	pts := make([]calc.GradePoint, 0, len(rows))
	views := make([]GradeStationPoint, 0, len(rows))
	dup := 0
	for i, r := range rows {
		if i > 0 && math.Abs(r.l-rows[i-1].l) < 1e-6 {
			dup++
			continue
		}
		pts = append(pts, calc.GradePoint{L: r.l, Z: r.z})
		views = append(views, GradeStationPoint{
			Seq: len(pts), StationNo: r.no,
			L: roundTo(r.l, 3), Z: roundTo(r.z, 3),
			Offset: roundTo(r.offset, 3), ZSource: r.src,
		})
	}
	if dup > 0 {
		return pts, views, warns, errs.New(errs.CodeStepNonMono, fmt.Sprintf(
			"有 %d 个测站投影到中线上的同一里程（重合或垂直重叠）：腰线点必须沿中线严格递增，"+
				"请回 PG-60 核对这些测站是否重复录入", dup))
	}
	return pts, views, warns, nil
}

func datumLabel(d string) string {
	switch d {
	case "floor":
		return "底板"
	case "center":
		return "测点"
	default:
		return "顶板"
	}
}

// gradeCtrl 加密前的控制点：坐标、里程、该点之后那一段的坡度。
type gradeCtrl struct {
	p     calc.Point3
	l     float64
	slope float64
}

// extendAndDensify 做首末趋势延伸 → 按加密点距插点 → 生成剖面点列。
//
// 三个口径：
//   - 延伸段的**高程按坡度延续**（首端往回走则 Z 反向变化），水平方向沿首/末段切线；
//     若沿三维切线延长，高程会被导线自身的起伏带走，延伸段坡度就与平均坡度对不上。
//   - 延伸段的**里程**是负值（首端）或超过总长（末端），这样剖面横轴与测站里程
//     完全对齐：界面上一眼就能看出"哪一段是实测、哪一段是延伸出来的"。
//   - 加密用**腰线自身的弧长**分份，不用里程分份：延伸段之后里程是连续的，
//     但三维长度与里程差在陡坡上会分开（同一段水平投影 50 m、实长 50.2 m），
//     按里程分份会让加密后的点距超限。
func extendAndDensify(centerline []calc.Point3, pts []calc.GradePoint, res *calc.GradeResult,
	in GradeBuildRequest) ([]calc.Point3, []GradeProfilePoint, []string, error) {
	warns := []string{}

	ctrls := make([]gradeCtrl, 0, len(pts)+2)
	for i, gp := range pts {
		pos, _, _, err := calc.InterpolatePoint3(centerline, gp.L)
		if err != nil {
			return nil, nil, warns, errs.New(errs.CodeBadParam,
				fmt.Sprintf("里程 %.3f m 处取不到中线坐标：%v", gp.L, err))
		}
		pos.Z = gp.Z
		// 该点之后那一段的坡度：最后一点没有后继段，沿用它前面那一段。
		slope := res.Segments[len(res.Segments)-1].Slope
		if i < len(res.Segments) {
			slope = res.Segments[i].Slope
		}
		ctrls = append(ctrls, gradeCtrl{p: pos, l: gp.L, slope: slope})
	}

	first := res.Segments[0].Slope
	last := res.Segments[len(res.Segments)-1].Slope

	if in.ExtendStart > 0 {
		dir, err := horizontalDir(ctrls[0].p, ctrls[1].p)
		if err != nil {
			return nil, nil, warns, err
		}
		head := calc.Point3{
			E: ctrls[0].p.E + dir.E*in.ExtendStart,
			N: ctrls[0].p.N + dir.N*in.ExtendStart,
			Z: ctrls[0].p.Z - first*in.ExtendStart,
		}
		ctrls = append([]gradeCtrl{{
			p: head, l: ctrls[0].l - in.ExtendStart, slope: first,
		}}, ctrls...)
	}

	if in.ExtendEnd > 0 {
		n := len(ctrls)
		dir, err := horizontalDir(ctrls[n-1].p, ctrls[n-2].p)
		if err != nil {
			return nil, nil, warns, err
		}
		tail := calc.Point3{
			E: ctrls[n-1].p.E + dir.E*in.ExtendEnd,
			N: ctrls[n-1].p.N + dir.N*in.ExtendEnd,
			Z: ctrls[n-1].p.Z + last*in.ExtendEnd,
		}
		ctrls = append(ctrls, gradeCtrl{
			p: tail, l: ctrls[n-1].l + in.ExtendEnd, slope: last,
		})
	}

	// 延伸标记按**点自身的里程**判定，不按"所在段的起点"。
	// 末端那段是"实测终点 → 延伸末端"的跨界段：段的起点（第 50 m 处）是实测点，
	// 段中间插出来的第 55 m 处却在延伸线上。取段起点的标记会把它算成实测点——
	// 界面上那段本该是虚线的地方画出实线，用户以为 55 m 处真有个测站。
	measStart, measEnd := pts[0].L, pts[len(pts)-1].L
	isExtended := func(l float64) bool {
		return l < measStart-1e-9 || l > measEnd+1e-9
	}

	line := make([]calc.Point3, 0, len(ctrls)*2)
	profile := make([]GradeProfilePoint, 0, len(ctrls)*2)
	step := in.DensifyDist
	for i := 0; i+1 < len(ctrls); i++ {
		a, b := ctrls[i], ctrls[i+1]
		// 按**里程差**分份，不按三维段长：腰线的三维长度总比里程略长（同一段里 Z 在变），
		// 25 m 等坡段的实长是 25.0003 m，按它除以 5 会 ceil 成 6 段——于是 50 m 巷道
		// 加密出 13 个点而不是 11 个，用户按"5 m 一个点"数一遍就会怀疑点距没生效。
		// 设计 ALG-25 步骤 8 写的是"沿中线插点"，指的就是里程。
		span := math.Abs(b.l - a.l)
		n := 1
		if step > 0 && span > step {
			n = int(math.Ceil(span/step - 1e-9))
		}
		for k := 0; k < n; k++ {
			t := float64(k) / float64(n)
			l := a.l + (b.l-a.l)*t
			line = append(line, calc.Point3{
				E: a.p.E + (b.p.E-a.p.E)*t,
				N: a.p.N + (b.p.N-a.p.N)*t,
				Z: a.p.Z + (b.p.Z-a.p.Z)*t,
			})
			profile = append(profile, GradeProfilePoint{
				L: roundTo(l, 3), Z: roundTo(a.p.Z+(b.p.Z-a.p.Z)*t, 3),
				Slope: a.slope, Extended: isExtended(l),
			})
		}
	}
	// 补上最后一个控制点（循环里只写到每段起点）。
	tail := ctrls[len(ctrls)-1]
	line = append(line, tail.p)
	profile = append(profile, GradeProfilePoint{
		L: roundTo(tail.l, 3), Z: roundTo(tail.p.Z, 3), Slope: tail.slope,
		Extended: isExtended(tail.l),
	})

	// 太短的巷道会被延伸段"淹没"：用户看到的腰线大部分是虚线，容易误判。
	if total := res.TotalLength; total > 0 && (in.ExtendStart+in.ExtendEnd) > total {
		warns = append(warns, fmt.Sprintf(
			"首末延伸合计 %.1f m 已超过巷道长度 %.1f m：生成的腰线大部分是延伸线，请确认是否填错",
			in.ExtendStart+in.ExtendEnd, total))
	}
	return line, profile, warns, nil
}

// horizontalDir 由 from → to 的水平单位方向（to 为参照点，返回"远离 to"的方向）。
//
// 只用水平分量：高程由坡度单独延续（见 extendAndDensify 的口径）。
// 水平分量为 0（竖井/天井）时报错——那类巷道的"腰线"不以坡度为基准，
// 硬把竖直方向当延伸会得到一条往天上走的线。
func horizontalDir(from, to calc.Point3) (calc.Point3, error) {
	de, dn := from.E-to.E, from.N-to.N
	h := math.Hypot(de, dn)
	if h <= 1e-9 {
		return calc.Point3{}, errs.New(errs.CodeBadParam,
			"巷道在端点处近似竖直（水平投影为 0），无法做趋势延伸：竖井/天井请把延伸距离设为 0")
	}
	return calc.Point3{E: de / h, N: dn / h}, nil
}

func dist3(a, b calc.Point3) float64 {
	de, dn, dz := b.E-a.E, b.N-a.N, b.Z-a.Z
	return math.Sqrt(de*de + dn*dn + dz*dz)
}

// buildGradeView 组装返回值。
func buildGradeView(res *calc.GradeResult, row *GradeLineRow, tun *TunnelRow,
	in GradeBuildRequest, points []GradeStationPoint, profile []GradeProfilePoint,
	warns []string) *GradeView {
	v := &GradeView{
		ID: row.ID, TunnelID: tun.ID, TunnelNo: tun.TunnelNo, TunnelName: tun.Name,
		Code:        row.Code,
		ExtendStart: in.ExtendStart, ExtendEnd: in.ExtendEnd, DensifyDist: in.DensifyDist,
		AvgSlope: res.AvgSlope, MaxSlope: res.MaxSlope,
		AvgSlopePermille: roundTo(res.AvgSlope*1000, 2),
		MaxSlopePermille: roundTo(res.MaxSlope*1000, 2),
		SlopeDirection:   res.Direction, IsMonotonic: res.IsMonotonic,
		Segments: make([]GradeSegmentView, 0, len(res.Segments)),
		Points:   points, Profile: profile,
		Residuals: res.Residuals, Kinks: res.Kinks,
		MaxResidual: roundTo(res.MaxResidual, 4), MaxKink: roundTo(res.MaxKink, 4),
		Issues:   make([]GradeIssueView, 0, len(res.Issues)),
		Warnings: append([]string{}, res.Warnings...),
		Datum:    in.Datum, ZOffset: in.ZOffset,
		CreatedAt: row.CreatedAt, Version: row.Version,
		Length: roundTo(res.TotalLength, 3), PointCount: len(profile),
	}
	v.Warnings = append(v.Warnings, warns...)
	for _, s := range res.Segments {
		v.Segments = append(v.Segments, GradeSegmentView{
			Index: s.Index, L0: roundTo(s.L0, 3), L1: roundTo(s.L1, 3),
			Z0: roundTo(s.Z0, 3), Z1: roundTo(s.Z1, 3),
			Slope: s.Slope, Permille: roundTo(s.Slope*1000, 2), Percent: roundTo(s.Slope*100, 3),
			OverLimit: math.Abs(s.Slope) > in.MaxSlope,
		})
	}
	for _, it := range res.Issues {
		v.Issues = append(v.Issues, GradeIssueView{
			Kind: string(it.Kind), Index: it.Index, Message: it.Msg, Blocking: it.Blocking,
		})
	}
	if v.Points == nil {
		v.Points = []GradeStationPoint{}
	}
	if len(v.Warnings) == 0 {
		v.Warnings = []string{}
	}
	return v
}

// gradeBlockError 把阻断项拼成一条错误，带结构化的定位信息。
func gradeBlockError(blocks []calc.GradeIssue, res *calc.GradeResult) error {
	code := errs.CodeGradeResidual
	msgs := make([]string, 0, len(blocks))
	idx := make([]int, 0, len(blocks))
	for _, b := range blocks {
		if b.Kind == calc.GradeNonMonotonic {
			code = errs.CodeGradeNonMono
		}
		msgs = append(msgs, b.Msg)
		idx = append(idx, b.Index)
	}
	head := "腰线校验未通过"
	if code == errs.CodeGradeNonMono {
		head = "腰线非单调（驼峰）"
	}
	e := errs.New(code, head+"："+strings.Join(msgs, "；"))
	e.Details = map[string]any{
		"issueCount": len(blocks),
		"points":     idx,
		"avgSlope":   roundTo(res.AvgSlope, 6),
		"maxSlope":   roundTo(res.MaxSlope, 6),
		// 明确告诉前端"确认后仍可保存"的分支，否则用户会以为这条路死了。
		"canAck": code == errs.CodeGradeNonMono,
	}
	return e
}

func derefF(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

// truncateRunes 按字符（不是字节）截断，避免把汉字截成半个。
func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
