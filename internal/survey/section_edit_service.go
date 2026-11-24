// section_edit_service.go 断面列表检索、改断面、拱部实测点内插（API-138/139/140）。
//
// 前三条接口在 M5-2 里只做了「按导线取断面」这一条窄口径（PG-60 自己用）。
// PG-61 是**跨导线的断面列表**，所以这里补：
//   - API-138 GET  /survey/sections                         跨导线检索
//   - API-139 PUT  /survey/sections/{id}                    改断面（重算面积与闭合标记）
//   - API-140 POST /survey/sections/actions/interpolate-arch 实测拱点内插
//
// 一个贯穿三条接口的口径：**改完几何必须重新定位到世界坐标**。
// geom 列存的是世界坐标（不是局部），只改 area/params 而不重写 geom，会让
// 「剖面图上是新形状、三维实体还是旧形状」——这种不一致只有等蒙皮跑出来才看得见。
package survey

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// ===== API-138 跨导线断面列表 =====

// SearchSections 按条件检索断面（PG-61 数据源）。
//
// 返回 items 与 total 两个值：列表页要显示"共 N 条"、还要翻页。分页参数越界一律
// 报 400 而不是静默回落——geo 模块那边 size 非法时悄悄改 20，症状是"请求 500 条、
// 拿回 20 条、页面毫无提示"，查过一次就不想再查第二次。
func (s *Service) SearchSections(ctx context.Context, mineID int64, f SectionFilter) ([]SectionView, int, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > maxSectionPageSize {
		return nil, 0, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"limit 不得超过 %d（当前 %d）", maxSectionPageSize, f.Limit))
	}
	if f.Offset < 0 {
		return nil, 0, errs.New(errs.CodeBadParam, fmt.Sprintf("offset 不能为负（当前 %d）", f.Offset))
	}
	if f.SectionType != "" {
		t, err := NormalizeSectionType(f.SectionType)
		if err != nil {
			return nil, 0, err
		}
		f.SectionType = t
	}
	rows, total, err := s.repo.SearchSections(ctx, mineID, f)
	if err != nil {
		return nil, 0, err
	}
	out := make([]SectionView, 0, len(rows))
	for i := range rows {
		out = append(out, viewOfSectionRowEx(&rows[i]))
	}
	return out, total, nil
}

// maxSectionPageSize 单页上限。PG-61 每行 60px 高，500 行已经超出任何屏幕，
// 再大只会让"翻页"变成"下拉"。
const maxSectionPageSize = 500

// GetSection 取单条断面（编辑弹窗用）。
func (s *Service) GetSection(ctx context.Context, mineID, id int64) (*SectionView, error) {
	row, err := s.repo.GetSection(ctx, mineID, id)
	if err != nil {
		if err == ErrNotFound {
			return nil, notFound("断面")
		}
		return nil, err
	}
	v := viewOfSectionRowEx(row)
	return &v, nil
}

// ===== API-140 拱部实测点内插 =====

// InterpolateArchRequest 由实测拱点生成断面（API-140）。
//
// 两种用法：
//   - 新建：给 TraverseID + Station，在导线上落一条新断面；
//   - 重算：给 SectionID，把已有断面按新的实测点重生成（保留编号与桩号）。
type InterpolateArchRequest struct {
	TraverseID int64   `json:"traverseId"`
	Station    float64 `json:"station"`
	SectionNo  string  `json:"sectionNo"`
	SectionID  int64   `json:"sectionId"`
	// Version 只在 SectionID > 0（改已有断面）时有意义：拿 GET 返回的版本号回传，
	// 就成了乐观锁凭据。传 0 视为"没有版本可依据"，退回库里当前版本。
	Version int `json:"version"`

	Width        float64      `json:"width"`
	WallHeight   float64      `json:"wallHeight"`
	KeyPoints    [][2]float64 `json:"keyPoints"`
	Samples      int          `json:"samples"`
	CenterOffset *float64     `json:"centerOffset"`
	// DryRun 只算不落库，供界面"预览"用。
	//
	// 为什么不让前端自己再实现一遍 Hermite 插值：那会变成两套几何互相印证——
	// 前端算得和后端一样，恰恰说明不了任何一方是对的（同一个错法写两遍也会一致）。
	// 预览必须用**服务端的同一段代码**，只是不写库。
	DryRun bool `json:"dryRun"`
}

// InterpolateArchResult 内插结果（含界面所需的派生读数）。
type InterpolateArchResult struct {
	Section SectionView `json:"section"`
	// CrownRise 拱顶升高、HaunchRise 拱腰（U=±B/4）升高，界面按 UI-69 恒显读数。
	CrownRise  float64  `json:"crownRise"`
	HaunchRise float64  `json:"haunchRise"`
	Mirrored   bool     `json:"mirrored"`
	Warnings   []string `json:"warnings"`
	// AreaMatched 解析/几何面积是否在容差内。三心拱无解析式，恒为 true；
	// 留着这个字段是为了界面代码与 OffsetResult 共用一套显示逻辑。
	AreaMatched bool `json:"areaMatched"`
}

// InterpolateArch 用实测拱部点内插出断面并落库（同步：只是一次插值）。
func (s *Service) InterpolateArch(ctx context.Context, mineID, userID int64, in InterpolateArchRequest) (*InterpolateArchResult, error) {
	if in.TraverseID <= 0 {
		return nil, errs.New(errs.CodeBadParam, "必须指定 traverseId：断面要落在某条导线上才能定位")
	}
	tv, err := s.repo.GetTraverse(ctx, mineID, in.TraverseID)
	if err != nil {
		if err == ErrNotFound {
			return nil, notFound("导线")
		}
		return nil, err
	}
	traversePts, err := parseLineStringZ(tv.GeomText)
	if err != nil {
		return nil, err
	}

	centerOffset := 0.0
	if in.CenterOffset != nil {
		centerOffset = *in.CenterOffset
	}
	interp, err := calc.InterpolateArch(calc.InterpolateArchInput{
		Width:        in.Width,
		WallHeight:   in.WallHeight,
		KeyPoints:    in.KeyPoints,
		Samples:      in.Samples,
		CenterOffset: centerOffset,
	})
	if err != nil {
		return nil, wrapSectionErr(err)
	}

	local := interp.Section.Points
	geomWKT, _, _, interpWarn, err := placeSection(traversePts, local, in.Station)
	if err != nil {
		return nil, err
	}
	warns := append([]string{}, interp.Warnings...)
	if interpWarn != "" {
		warns = append(warns, interpWarn)
	}
	if w := SectionAreaWarning(interp.Section.Area); w != "" {
		warns = append(warns, w)
	}

	secNo := strings.TrimSpace(in.SectionNo)
	if secNo == "" {
		secNo = fmt.Sprintf("%s#拱%v", tv.Code, round3(in.Station))
	}
	if len([]rune(secNo)) > 64 {
		return nil, errs.New(errs.CodeBadParam, "断面编号超过 64 字符")
	}

	params := archParamsJSON(in, interp, local)

	// 预览：形状、面积、读数全部算好但不落库。桩号超导线长度这类告警照样返回，
	// 否则用户点保存才发现"桩号越界"。
	if in.DryRun {
		v := viewOfSection(&TunnelSection{
			SectionNo: secNo, SectionType: calc.SectionThreeCenter,
			Area:         ptrFloat(roundTo(interp.Section.Area, areaScale)),
			Perimeter:    ptrFloat(roundTo(interp.Section.Perimeter, areaScale)),
			CenterOffset: roundTo(centerOffset, dimScale),
			SourceMode:   "arch_interp", IsClosed: true,
			IsInterpolated: true, IsActual: false,
		}, &sectionBuild{
			Section: interp.Section, LocalPoints: local,
			Width: in.Width, Height: interp.Section.MaxV - interp.Section.MinV,
		})
		v.Station = ptrFloat(roundTo(in.Station, dimScale))
		v.Points = local
		v.PointsAvailable = true
		v.Params = decodeParams(params)
		v.TraverseCode = tv.Code
		v.TunnelName = tv.TunnelName
		return &InterpolateArchResult{
			Section: v, CrownRise: interp.CrownRise, HaunchRise: interp.HaunchRise,
			Mirrored: interp.Mirrored, Warnings: warns, AreaMatched: true,
		}, nil
	}

	if in.SectionID > 0 {
		return s.rewriteSection(ctx, mineID, in.SectionID, in.Version, params, local, geomWKT,
			interp.Section, "arch_interp", roundTo(centerOffset, dimScale), warns)
	}

	sec := &TunnelSection{
		MineID:         mineID,
		TraverseID:     &in.TraverseID,
		SectionNo:      secNo,
		Station:        ptrFloat(roundTo(in.Station, dimScale)),
		SectionType:    calc.SectionThreeCenter,
		Params:         params,
		Area:           ptrFloat(roundTo(interp.Section.Area, areaScale)),
		Perimeter:      ptrFloat(roundTo(interp.Section.Perimeter, areaScale)),
		CenterOffset:   roundTo(centerOffset, dimScale),
		SourceMode:     "arch_interp",
		IsClosed:       true,
		IsInterpolated: true, // F-E05 规则：内插断面必须与实测区分
		IsActual:       false,
		CreatedBy:      userID,
	}
	var id int64
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var e error
		id, e = s.repo.InsertSection(ctx, tx, sec, geomWKT)
		return e
	})
	if err != nil {
		if _, ok := err.(*errs.Error); ok {
			return nil, err
		}
		return nil, errs.New(errs.CodeBadParam, err.Error()).Wrap(err)
	}
	sec.ID = id
	sec.Version = 1

	v := viewOfSection(sec, &sectionBuild{
		Section: interp.Section, LocalPoints: local,
		Width: in.Width, Height: interp.Section.MaxV - interp.Section.MinV,
	})
	v.TraverseCode = tv.Code
	v.TunnelName = tv.TunnelName
	v.Points = local
	v.PointsAvailable = true
	v.Params = decodeParams(params)
	return &InterpolateArchResult{
		Section: v, CrownRise: interp.CrownRise, HaunchRise: interp.HaunchRise,
		Mirrored: interp.Mirrored, Warnings: warns, AreaMatched: true,
	}, nil
}

// archParamsJSON 内插断面的 params：实测点必须原样留存。
//
// 不存实测点的话，事后没法回答"这条断面是拿哪几个点算出来的"；
// 而内插断面恰恰是"非实测"的，验收质疑时唯一的凭据就是这几个点。
func archParamsJSON(in InterpolateArchRequest, interp *calc.ArchInterpolation, local [][2]float64) []byte {
	m := map[string]any{
		"width":       round3(in.Width),
		"wallHeight":  round3(in.WallHeight),
		"height":      round3(interp.Section.MaxV - interp.Section.MinV),
		"station":     round3(in.Station),
		"samples":     in.Samples,
		"crownRise":   interp.CrownRise,
		"haunchRise":  interp.HaunchRise,
		"mirrored":    interp.Mirrored,
		"keyPointCnt": interp.KeyPointCount,
	}
	if len(in.KeyPoints) > 0 {
		m["keyPoints"] = encodeLocalPoints(in.KeyPoints)
	}
	if pts := encodeLocalPoints(local); pts != nil {
		m["localPoints"] = pts
	}
	if len(interp.Warnings) > 0 {
		m["warnings"] = interp.Warnings
	}
	return mustJSON(m)
}

// ===== API-139 改断面 =====

// UpdateSectionRequest 改断面（API-139）。
//
// 支持的改动只有三类，刻意不含"直接改面积"：
//   - CenterOffset：BR-35 的中心偏移（UI-69 的那个输入框）；
//   - KeyPoints：重新给实测/内插点，整条轮廓重算；
//   - SectionType：只改类型标签（形状以点列为准，避免出现"标着半圆拱、画着矩形"）。
//
// 面积永远是算出来的，不接受客户端传值。允许传面积的那一刻，报告里的数字就
// 不再和图形有任何关系了。
type UpdateSectionRequest struct {
	Version      int          `json:"version"`
	CenterOffset *float64     `json:"centerOffset"`
	KeyPoints    [][2]float64 `json:"keyPoints"`
	Width        *float64     `json:"width"`
	WallHeight   *float64     `json:"wallHeight"`
	Samples      int          `json:"samples"`
	SectionType  *string      `json:"sectionType"`
}

// UpdateSection 改断面并重算面积、闭合标记与世界坐标（API-139）。
func (s *Service) UpdateSection(ctx context.Context, mineID, userID, id int64, in UpdateSectionRequest) (*SectionView, error) {
	row, err := s.repo.GetSection(ctx, mineID, id)
	if err != nil {
		if err == ErrNotFound {
			return nil, notFound("断面")
		}
		return nil, err
	}
	if row.TraverseID == nil || *row.TraverseID <= 0 {
		return nil, errs.New(errs.CodeSectionParam,
			"该断面没有关联导线（历史数据或手工录入）：无法重新定位，请用内插接口重建")
	}
	tv, err := s.repo.GetTraverse(ctx, mineID, *row.TraverseID)
	if err != nil {
		if err == ErrNotFound {
			return nil, notFound("导线")
		}
		return nil, err
	}
	traversePts, err := parseLineStringZ(tv.GeomText)
	if err != nil {
		return nil, err
	}
	params := decodeParams(row.Params)

	// 旧中心偏移：params.localPoints 里存的是**已经含偏移**的坐标，
	// 改偏移时必须按差值平移，不能把新值再叠加一次。
	oldOffset := row.CenterOffset
	newOffset := oldOffset
	if in.CenterOffset != nil {
		newOffset = *in.CenterOffset
		if math.Abs(newOffset) > maxCenterOffset {
			return nil, errs.New(errs.CodeSectionParam, fmt.Sprintf(
				"中心偏移 %v m 超出允许范围 ±%v m（BR-35：|center_offset| 需小于净宽的一半）",
				round3(newOffset), round3(maxCenterOffset)))
		}
	}

	width := numOf(params["width"])
	wallHeight := numOf(params["wallHeight"])
	if in.Width != nil {
		width = *in.Width
	}
	if in.WallHeight != nil {
		wallHeight = *in.WallHeight
	}

	sectionType := row.SectionType
	if in.SectionType != nil {
		t, err := normalizeOrKeep(*in.SectionType, row.SectionType)
		if err != nil {
			return nil, err
		}
		sectionType = t
	}

	var (
		local [][2]float64
		warns []string
	)
	if len(in.KeyPoints) > 0 {
		// 重新内插：必须以"不含偏移"的方式生成，再统一应用新偏移。
		if width <= 0 {
			return nil, errs.New(errs.CodeSectionParam,
				"重新内插需要净宽 width：老断面没存这个值，请在请求里带上")
		}
		interp, ierr := calc.InterpolateArch(calc.InterpolateArchInput{
			Width:        width,
			WallHeight:   wallHeight,
			KeyPoints:    in.KeyPoints,
			Samples:      in.Samples,
			CenterOffset: 0,
		})
		if ierr != nil {
			return nil, wrapSectionErr(ierr)
		}
		local = shiftPointsV(interp.Section.Points, newOffset)
		warns = append(warns, interp.Warnings...)
	} else {
		old := pointsOfParams(params)
		if old == nil {
			return nil, errs.New(errs.CodeSectionParam,
				"该断面没有存点列（M5-3 之前生成的历史数据），无法只改中心偏移："+
					"请提供实测点列重新内插，或用 PG-60 重新录一组支距")
		}
		local = shiftPointsV(old, newOffset-oldOffset)
	}

	// 统一重算面积与闭合标记：走 ALG-20 的 Polyline 入口，
	// 保证"改过的断面"与"新生成的断面"用同一套面积口径。
	recomputed, err := calc.BuildTunnelSection(calc.TunnelSectionInput{
		SectionType: sectionType,
		Polyline:    local,
		// 点列已含偏移，这里必须传 0，否则偏移两次。
		CenterOffset: 0,
	})
	if err != nil {
		return nil, wrapSectionErr(err)
	}
	if w := SectionAreaWarning(recomputed.Area); w != "" {
		warns = append(warns, w)
	}

	geomWKT, _, _, interpWarn, err := placeSection(traversePts, recomputed.Points, derefFloat(row.Station))
	if err != nil {
		return nil, err
	}
	if interpWarn != "" {
		warns = append(warns, interpWarn)
	}

	// 回写 params：点列与偏移都是派生量，必须跟着几何一起更新，否则下次
	// 只改偏移时会按旧点列平移，图形立刻错位。
	params["localPoints"] = encodeLocalPoints(recomputed.Points)
	params["centerOffset"] = round3(newOffset)
	if width > 0 {
		params["width"] = round3(width)
	}
	params["height"] = round3(recomputed.MaxV - recomputed.MinV)
	if len(warns) > 0 {
		params["warnings"] = warns
	}

	res, err := s.rewriteSection(ctx, mineID, id, in.Version, mustJSON(params), recomputed.Points, geomWKT,
		recomputed, row.SourceMode, roundTo(newOffset, dimScale), warns)
	if err != nil {
		return nil, err
	}
	res.Section.TraverseCode = tv.Code
	res.Section.TunnelName = tv.TunnelName
	return &res.Section, nil
}

// rewriteSection 更新已有断面的公共尾巴（API-139/140 共用）。
//
// 编号与桩号沿用原值：改形状不等于改位置，把桩号也一起改会让相邻断面的
// 步距顺序悄悄变化，而 ALG-22 蒙皮恰恰按桩号排序连面。
//
// expectVersion 是调用方拿到的版本号，**必须**用它而不是库里刚查到的 row.Version：
// 用 row.Version 等于"永远匹配得上"，两个人同时打开同一断面时后提交的会静默覆盖
// 前一个人的改动——面积、偏移都对，图形也是合法的，只是那次修改凭空消失了。
// 传 0 表示"没有版本可依据"（如新建后立刻改写），此时退回 row.Version。
func (s *Service) rewriteSection(
	ctx context.Context, mineID, id int64, expectVersion int, params []byte, local [][2]float64, geomWKT string,
	sec *calc.TunnelSection, sourceMode string, centerOffset float64, warns []string,
) (*InterpolateArchResult, error) {
	row, err := s.repo.GetSection(ctx, mineID, id)
	if err != nil {
		if err == ErrNotFound {
			return nil, notFound("断面")
		}
		return nil, err
	}
	ver := row.Version
	if expectVersion > 0 {
		ver = expectVersion
	}
	secRow := &TunnelSection{
		ID: id, MineID: mineID, SectionNo: row.SectionNo,
		SectionType: sec.SectionType, Params: params,
		Area:           ptrFloat(roundTo(sec.Area, areaScale)),
		Perimeter:      ptrFloat(roundTo(sec.Perimeter, areaScale)),
		CenterOffset:   centerOffset,
		SourceMode:     sourceMode,
		IsClosed:       true,
		IsInterpolated: sourceMode == "arch_interp" || row.IsInterpolated,
		IsActual:       row.IsActual && sourceMode != "arch_interp",
		Version:        ver,
	}
	if err := s.repo.UpdateSection(ctx, nil, secRow, geomWKT); err != nil {
		if err == ErrConflict {
			return nil, errs.New(errs.CodeStateConflict,
				"该断面已被他人修改，请刷新后重试（并发保存会丢掉前一次的改动）").Wrap(err)
		}
		return nil, err
	}
	secRow.Version = ver + 1

	dp := decodeParams(params)
	v := viewOfSection(secRow, &sectionBuild{
		Section: sec, LocalPoints: local,
		Width: numOf(dp["width"]), Height: numOf(dp["height"]),
	})
	v.Station = row.Station
	v.TraverseID = row.TraverseID
	v.Points = local
	v.PointsAvailable = true
	v.Params = dp
	return &InterpolateArchResult{
		Section: v, CrownRise: 0, HaunchRise: 0,
		Warnings: warns, AreaMatched: sec.AreaConsistent(),
	}, nil
}

// ===== 小工具 =====

// maxCenterOffset 中心偏移的硬上限（m）。BR-35 要求 |center_offset| 小于净宽一半，
// 净宽上限 12 m 时的一半就是 6 m；这里取 5 m 留一点余地，避免把偏移当成
// "把断面挪到隔壁巷道"来用。
const maxCenterOffset = 5.0

// shiftPointsV 整体沿 V 平移（中心偏移的语义就是移动坐标原点）。
func shiftPointsV(pts [][2]float64, dv float64) [][2]float64 {
	out := make([][2]float64, len(pts))
	for i, p := range pts {
		out[i] = [2]float64{p[0], p[1] + dv}
	}
	return out
}

// derefFloat 解引用浮点指针，nil 给 0。
func derefFloat(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

// normalizeOrKeep 校验断面类型；空串时保留原值（"没改"而不是"改回默认"）。
func normalizeOrKeep(v, keep string) (string, error) {
	if strings.TrimSpace(v) == "" {
		return keep, nil
	}
	return NormalizeSectionType(v)
}

// mustJSON 序列化失败时给 "{}"（params 写坏一条记录不该让整个保存 500）。
func mustJSON(m map[string]any) []byte {
	raw, err := json.Marshal(m)
	if err != nil {
		return []byte("{}")
	}
	return raw
}
