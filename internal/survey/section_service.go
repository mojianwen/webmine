// section_service.go 支距 → 断面：把一组断面内的局部量落到世界坐标并算出面积周长。
//
// 这是 M5 的第一个"能出东西"的环节：导线给位置与朝向，支距给断面形状，
// 两者合起来就是一个可落库、可蒙皮的 sur_tunnel_section。
//
// 与 ALG-20 的分工：
//   - 轮廓生成（点列、面积、周长、绕向、中心偏移）全部复用 pkg/calc.BuildTunnelSection，
//     保证"支距法出的断面"和"参数化出的断面"是同一套算法，不会出现两处口径打架；
//   - 本文件只负责**定位**（沿导线插值 + 局部坐标转世界坐标）与**落库前的整形**。
package survey

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// sectionBuild 一次断面生成的完整结果（含给界面画示意图的局部点列）。
type sectionBuild struct {
	Section *calc.TunnelSection
	// LocalPoints 局部坐标 (U,V)：U 向右为正、V 向上为正、原点在中线。
	// 界面用它画实时剖面示意图（UI-69 硬要求），不参与落库。
	LocalPoints [][2]float64
	// WorldPoints 世界坐标点列（与 LocalPoints 一一对应）。留一份便于核对与排障：
	// 出了"断面飘在巷道外面"的问题，第一个要看的不是 WKT 字符串，是这几个点。
	WorldPoints []calc.Point3
	// GeomWKT 世界坐标 POLYGON Z 文本。
	GeomWKT string
	// Width / Height 包络尺寸（净宽、全高），列表展示用。
	Width, Height float64
	// TiltDeg 该处导线的倾角（度），超过 MaxPlaneTiltDeg 已在前面拦下。
	TiltDeg float64
	// Warnings 非阻塞提示（桩号超导线长度、面积异常等）。
	Warnings []string
}

// buildSectionForOffset 由一组支距生成断面（不落库）。
//
// 输入 traversePts 是导线三维折线（按测站录入顺序）。流程：
//
//	参数校验 → 断面轮廓（ALG-20）→ 沿导线定位 → 局部转世界 → WKT
func buildSectionForOffset(traversePts []calc.Point3, in OffsetRequest) (*sectionBuild, error) {
	if err := CheckOffsetDims(in); err != nil {
		return nil, err
	}
	if err := CheckGenerateable(in.SectionType); err != nil {
		return nil, err
	}
	width, height, centerOffset, _ := SectionGeometry(in)

	var (
		sec   *calc.TunnelSection
		local [][2]float64
		warn  []string
		err   error
	)
	switch in.SectionType {
	case calc.SectionArcArch:
		// 半圆拱：直墙高由 全高 − B/2 反推（f = B/2 是 ALG-20 的唯一可参数化约束）。
		if err := CheckArchSymmetry(in); err != nil {
			return nil, err
		}
		h1 := height - width/2
		if h1 < -1e-9 {
			return nil, errs.New(errs.CodeSectionParam, fmt.Sprintf(
				"半圆拱的全高 %v m 小于净宽的一半 %v m：说明拱高为负，几何上不存在。"+
					"请核对上高/下高，或改选矩形包络",
				round3(height), round3(width/2)))
		}
		if h1 < 0 {
			h1 = 0 // 纯半圆（无直墙）
		}
		sec, err = calc.BuildTunnelSection(calc.TunnelSectionInput{
			SectionType:  calc.SectionArcArch,
			Width:        width,
			WallHeight:   h1,
			CenterOffset: centerOffset,
			// ArcSegments 留 0 = 用 calc 的缺省段数（24 段：0.28% 偏差，满足 C3 的 0.5%）。
			// 显式写 12 会掉进"满足 C2 但不满足 C3"的缝隙里（12 段差 1.14%）。
			ArcSegments: 0,
		})
		if err != nil {
			return nil, wrapSectionErr(err)
		}
		// 参数化分支算出的 Points 已是"V 含中心偏移"的局部坐标，直接用。
		local = sec.Points
	default:
		// 矩形包络：左右距可以不等（偏帮的巷道很常见），所以走**显式点列**入口，
		// 不走参数化——参数化强制左右对称，会把不对称的实测断面画成对称的，
		// 面积差得不多（几十分之一），但实体位置整体偏到一边，肉眼很难发现。
		pts := [][2]float64{
			{-in.LeftDist, -in.DownHeight},
			{in.RightDist, -in.DownHeight},
			{in.RightDist, in.UpHeight},
			{-in.LeftDist, in.UpHeight},
			{-in.LeftDist, -in.DownHeight}, // 闭合：ALG-20 步骤 5 要求首末点相同
		}
		sec, err = calc.BuildTunnelSection(calc.TunnelSectionInput{
			SectionType: calc.SectionRect,
			Polyline:    pts,
			// 点列的 V 已经是"相对中线"的绝对值（底板 -down、顶板 +up），
			// 所以 CenterOffset 必须传 0；再传 -down 会偏移两次，
			// 断面整体沉到巷道下面 down 米——而面积仍然是对的，最难查的那种错。
			CenterOffset: 0,
		})
		if err != nil {
			return nil, wrapSectionErr(err)
		}
		local = sec.Points
	}

	// 落库面积优先用解析值（ALG-20 步骤 3）：矩形包络没有解析式（不对称），
	// 走 Shoelace 几何值；半圆拱有解析式，calc 已经选好。
	if w := SectionAreaWarning(sec.Area); w != "" {
		warn = append(warn, w)
	}

	geomWKT, world, tilted, interpWarn, err := placeSection(traversePts, local, in.StepDist)
	if err != nil {
		return nil, err
	}
	if interpWarn != "" {
		warn = append(warn, interpWarn)
	}

	return &sectionBuild{
		Section:     sec,
		LocalPoints: local,
		WorldPoints: world,
		GeomWKT:     geomWKT,
		Width:       width,
		Height:      height,
		TiltDeg:     tilted,
		Warnings:    warn,
	}, nil
}

// placeSection 沿导线定位断面并把局部点列转成世界坐标。
//
// 返回 geomWKT、世界点列、倾角、非阻塞提示。
func placeSection(traversePts []calc.Point3, local [][2]float64, stepDist float64) (string, []calc.Point3, float64, string, error) {
	if len(traversePts) < 2 {
		return "", nil, 0, "", errs.New(errs.CodeBadParam,
			"该导线还没有测站（或测站不足 2 个），无法定位断面：请先补录测站再录支距")
	}
	pos, tangent, clamped, err := calc.InterpolatePoint3(traversePts, stepDist)
	if err != nil {
		return "", nil, 0, "", wrapSectionErr(err)
	}
	right, tilt, err := calc.SectionPlaneBasis(tangent)
	if err != nil {
		return "", nil, tilt, "", wrapSectionErr(err)
	}
	if tilt > calc.MaxPlaneTiltDeg {
		return "", nil, tilt, "", errs.New(errs.CodeSectionParam, fmt.Sprintf(
			"该桩号处导线倾角 %.1f°（> %d°）：竖井/天井的断面是水平放置的，"+
				"支距法里的上高/下高在那里其实是水平偏移，硬套会把断面拧成纸片。"+
				"这类巷道请到 PG-61 用实测点列或模板生成",
			tilt, calc.MaxPlaneTiltDeg))
	}
	world := calc.PlaceSection3D(local, pos, right)
	wkt, err := calc.PolygonZWKT(world)
	if err != nil {
		return "", nil, tilt, "", wrapSectionErr(err)
	}
	var warn string
	if clamped {
		total := calc.PolylineLength3(traversePts)
		warn = fmt.Sprintf("桩号 %v m 超出导线总长 %v m，已按末端定位；请核对步距",
			round3(stepDist), round3(total))
	}
	return wkt, world, tilt, warn, nil
}

// wrapSectionErr 把 pkg/calc 的错误翻成业务错误码。
//
// pkg/calc 返回的是带哨兵的 fmt.Errorf（ErrSectionParam / ErrSectionNotClosed），
// 直接往上抛会落进 10999（500）。这里逐条翻译成 70009 / 70001——
// 断面未闭合报 500 的话，前端只剩"服务器内部错误"，用户不知道该改哪儿。
func wrapSectionErr(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, calc.ErrSectionNotClosed):
		return errs.New(errs.CodeSectionOpen2, err.Error()).Wrap(err)
	default:
		// ErrSectionParam 与其它计算层错误都归 70009：它们都是"输入参数/几何不成立"，
		// 用户改参数即可，不是系统故障。
		return errs.New(errs.CodeSectionParam, err.Error()).Wrap(err)
	}
}

// sectionParamsJSON 落库的 params：把支距的五个原始量与断面类型一起记下来。
//
// 为什么要记原始支距：断面几何是**派生量**（由导线位置 + 支距算出），
// 一旦导线被调整，重算需要原始输入。只存几何的话，事后无法回答"这个断面当初
// 是按什么量出来的"，验收对账时说不清。
func sectionParamsJSON(in OffsetRequest, b *sectionBuild, tunnelName string) []byte {
	m := map[string]any{
		"leftDist":    in.LeftDist,
		"rightDist":   in.RightDist,
		"upHeight":    in.UpHeight,
		"downHeight":  in.DownHeight,
		"stepDist":    in.StepDist,
		"stationSeq":  in.StationSeq,
		"advanceMode": in.AdvanceMode,
		"width":       round3(b.Width),
		"height":      round3(b.Height),
		"tiltDeg":     math.Round(b.TiltDeg*100) / 100,
	}
	if tunnelName != "" {
		m["tunnelName"] = tunnelName
	}
	if pts := encodeLocalPoints(b.LocalPoints); pts != nil {
		m["localPoints"] = pts
	}
	if len(b.Warnings) > 0 {
		m["warnings"] = b.Warnings
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return []byte("{}")
	}
	return raw
}

// encodeLocalPoints 把局部轮廓点列写进 params。
//
// 为什么要把点列也存进去：断面轮廓是**派生几何**，落库的 geom 是世界坐标，
// 要还原成界面画剖面用的局部坐标得再查一次导线、再算一次反变换。而"这条断面
// 当初是什么形状"是历史事实——导线后来被调整过的话，反算出来的形状会跟着变，
// 图纸和记录就对不上了。多存 400 字节，换掉一整类扯不清的争议。
//
// 精度取 4 位（0.1 mm）：与绘图精度一致，且比 numeric 的 3 位多一位，
// 避免"存进去 1.2345、读出来 1.234、再算面积差 0.02%"这种莫名其妙的偏差。
func encodeLocalPoints(pts [][2]float64) [][2]float64 {
	if len(pts) == 0 {
		return nil
	}
	out := make([][2]float64, len(pts))
	for i, p := range pts {
		out[i] = [2]float64{roundN(p[0], 4), roundN(p[1], 4)}
	}
	return out
}

// roundN 保留 n 位小数。
func roundN(v float64, n int) float64 {
	m := math.Pow(10, float64(n))
	return math.Round(v*m) / m
}

// pointsOfParams 从 params 里取局部点列（兼容新旧记录）。
//
// 取不到时返回 nil，调用方据此把 PointsAvailable 置 false——**不要**用
// width/height 凑一个矩形出来：M5-2 的半圆拱断面会被画成矩形，图上完全正常，
// 但形状是错的，这种"看起来对"的错最难发现。
func pointsOfParams(params map[string]any) [][2]float64 {
	rawv, ok := params["localPoints"]
	if !ok {
		return nil
	}
	list, ok := rawv.([]any)
	if !ok {
		return nil
	}
	out := make([][2]float64, 0, len(list))
	for _, item := range list {
		pair, ok := item.([]any)
		if !ok || len(pair) < 2 {
			return nil
		}
		u, ok1 := pair[0].(float64)
		v, ok2 := pair[1].(float64)
		if !ok1 || !ok2 {
			return nil
		}
		out = append(out, [2]float64{u, v})
	}
	if len(out) < 3 {
		return nil
	}
	return out
}

// parseLineStringZ 解析 ST_AsText 给出的三维折线。
//
// 支持 `LINESTRING Z(1 2 3,4 5 6)` 与 `LINESTRING(1 2 3,...)` 两种写法
// （PostGIS 对 3D 线补 `Z` 标记的行为随版本/函数变化）。
func parseLineStringZ(wkt string) ([]calc.Point3, error) {
	s := strings.TrimSpace(wkt)
	up := strings.ToUpper(s)
	if i := strings.Index(up, "LINESTRING"); i >= 0 {
		s = strings.TrimSpace(s[i+len("LINESTRING"):])
		up = strings.ToUpper(s)
	}
	if strings.HasPrefix(up, "Z") {
		s = strings.TrimSpace(s[1:])
	}
	if len(s) < 2 || s[0] != '(' || s[len(s)-1] != ')' {
		return nil, errs.New(errs.CodeInternal, fmt.Sprintf("导线几何不是合法的 LINESTRING：%q", wkt))
	}
	s = s[1 : len(s)-1]
	if strings.TrimSpace(s) == "" {
		return []calc.Point3{}, nil
	}
	parts := strings.Split(s, ",")
	out := make([]calc.Point3, 0, len(parts))
	for i, p := range parts {
		f := strings.Fields(p)
		if len(f) < 3 {
			return nil, errs.New(errs.CodeInternal, fmt.Sprintf(
				"导线几何第 %d 个点不是三维坐标：%q", i+1, p))
		}
		e, err1 := strconv.ParseFloat(f[0], 64)
		n, err2 := strconv.ParseFloat(f[1], 64)
		z, err3 := strconv.ParseFloat(f[2], 64)
		if err1 != nil || err2 != nil || err3 != nil {
			return nil, errs.New(errs.CodeInternal, fmt.Sprintf(
				"导线几何第 %d 个点坐标解析失败：%q", i+1, p))
		}
		out = append(out, calc.Point3{E: e, N: n, Z: z})
	}
	return out, nil
}

// ===== 服务方法 =====

// AddOffset 录入一组支距并**立即**成断面（API-136，同步）。
//
// 为什么同步：这一步只算 4 个点 + 一次面积，微秒级；走异步反而让用户
// 录一组就要等一次轮询。设计 SF-22 的"实时显示面积与闭合性"也依赖同步返回。
func (s *Service) AddOffset(ctx context.Context, mineID, userID, traverseID int64, in OffsetRequest) (*OffsetResult, error) {
	tv, err := s.repo.GetTraverse(ctx, mineID, traverseID)
	if err != nil {
		return nil, notFound("导线")
	}
	if err := normalizeOffset(&in); err != nil {
		return nil, err
	}
	pts, err := parseLineStringZ(tv.GeomText)
	if err != nil {
		return nil, err
	}

	existing, err := s.repo.ListOffsets(ctx, mineID, traverseID)
	if err != nil {
		return nil, err
	}
	if err := CheckStepOrder(existing, in); err != nil {
		return nil, err
	}

	build, err := buildSectionForOffset(pts, in)
	if err != nil {
		return nil, err
	}

	sec := &TunnelSection{
		MineID:       mineID,
		TraverseID:   &traverseID,
		SectionNo:    fmt.Sprintf("%s#%d", tv.Code, in.StationSeq),
		Station:      ptrFloat(roundTo(in.StepDist, dimScale)),
		SectionType:  in.SectionType,
		Params:       sectionParamsJSON(in, build, tv.TunnelName),
		Area:         ptrFloat(roundTo(build.Section.Area, areaScale)),
		Perimeter:    ptrFloat(roundTo(build.Section.Perimeter, areaScale)),
		CenterOffset: roundTo(-in.DownHeight, dimScale),
		SourceMode:   "offset",
		IsClosed:     true, // 程序生成必然闭合；闭合校验在 profileFromPolyline 里做过
		IsActual:     true,
		CreatedBy:    userID,
	}

	off := &OffsetRecord{
		MineID:      mineID,
		TraverseID:  traverseID,
		StationSeq:  in.StationSeq,
		StepDist:    roundTo(in.StepDist, dimScale),
		LeftDist:    roundTo(in.LeftDist, dimScale),
		RightDist:   roundTo(in.RightDist, dimScale),
		UpHeight:    roundTo(in.UpHeight, dimScale),
		DownHeight:  roundTo(in.DownHeight, dimScale),
		AdvanceMode: in.AdvanceMode,
		GroupKey:    in.GroupKey,
	}

	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		id, err := s.repo.InsertOffset(ctx, tx, off)
		if err != nil {
			return err
		}
		off.ID = id
		sid, err := s.repo.InsertSection(ctx, tx, sec, build.GeomWKT)
		if err != nil {
			return err
		}
		sec.ID = sid
		return nil
	})
	if err != nil {
		if _, ok := err.(*errs.Error); ok {
			return nil, err
		}
		return nil, errs.New(errs.CodeBadParam, err.Error()).Wrap(err)
	}

	return &OffsetResult{
		Offset:      viewOfOffset(off),
		Section:     viewOfSection(sec, build),
		Warnings:    build.Warnings,
		AreaMatched: build.Section.AreaConsistent(),
	}, nil
}

// ListOffsets 支距列表（附带由支距推出的断面，界面按同一行显示"录了多少 / 成了几个"）。
func (s *Service) ListOffsets(ctx context.Context, mineID, traverseID int64) ([]OffsetView, error) {
	if _, err := s.repo.GetTraverse(ctx, mineID, traverseID); err != nil {
		return nil, notFound("导线")
	}
	rows, err := s.repo.ListOffsets(ctx, mineID, traverseID)
	if err != nil {
		return nil, err
	}
	out := make([]OffsetView, 0, len(rows))
	for i := range rows {
		out = append(out, viewOfOffset(&rows[i]))
	}
	return out, nil
}

// ListSections 断面列表（PG-61 的数据源；M5-2 先给 PG-60 做即时核对）。
func (s *Service) ListSections(ctx context.Context, mineID, traverseID int64) ([]SectionView, error) {
	if _, err := s.repo.GetTraverse(ctx, mineID, traverseID); err != nil {
		return nil, notFound("导线")
	}
	rows, err := s.repo.ListSections(ctx, mineID, traverseID)
	if err != nil {
		return nil, err
	}
	out := make([]SectionView, 0, len(rows))
	for i := range rows {
		out = append(out, viewOfSectionRow(&rows[i]))
	}
	return out, nil
}
