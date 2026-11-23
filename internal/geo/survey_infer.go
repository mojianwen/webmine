// survey_infer.go 测斜推算补齐（数据完善，不伪造实测）。
//
// 背景：南坪库 42 孔里 41 孔只有孔口一个测斜点（原始资料就缺孔中/孔底测斜），
// 轨迹只能按直线推。直线推算把弯曲孔当直孔，孔底位置能差几十米——
// ZK1 是全库唯一有 3 个实测点的孔，按实测孔形算孔底水平偏移约 56 m，
// 按直线只有约 16 m。其余 41 孔连这个对照都没有。
//
// 做法与边界（重要，别越线）：
//  1. 以本库"实测点最多的孔"为孔形模板，把它的（深度比例 → 倾角/方位变化）
//     作为经验曲线，映射到缺测斜的孔上，生成 1/3、2/3、孔底三点；
//  2. 生成的点一律 source='estimated'，note 写明"按某孔实测孔形推算，非实测"；
//  3. 只插不改：已有实测点一个都不动（ON CONFLICT DO NOTHING）；
//  4. 推算点默认不参与储量计算口径——质量报告里"实测测斜覆盖"与
//     "轨迹可用性"分开计分，报告与三维都必须能看到来源。
//
// 一句话：这是"有依据的推算"，不是"补一份假的实测记录"。
package geo

import (
	"context"
	"fmt"
	"math"
	"sort"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// 测斜来源枚举（与迁移 0019 的 ck_survey_source 一致）。
const (
	SurveySourceMeasured  = "measured"
	SurveySourceEstimated = "estimated"
	SurveySourceDesign    = "design"
)

// surveyInferDefaultPoints 每孔推算点数（不含孔口）：1/3、2/3、孔底。
const surveyInferDefaultPoints = 3

// surveyInferMaxDipDelta 倾角相对孔口的最大变化量（度）。
//
// 限幅的理由：模板孔在浅部只弯了 13°，把它无限外推到 400 m 的孔会得到
// 近水平的假轨迹。宁可按保守值封顶，也不生成"看起来很专业但不存在"的孔形。
const surveyInferMaxDipDelta = 20.0

// SurveyInferRequest 推算补斜请求。
type SurveyInferRequest struct {
	// DryRun 默认 true：只算不落库。执行必须显式传 false。
	DryRun *bool `json:"dryRun"`
	// PointsPerHole 每孔生成点数（含孔底，不含孔口），默认 3，范围 2~8。
	PointsPerHole int `json:"pointsPerHole"`
	// TemplateHoleNo 指定孔形模板孔（默认自动挑实测点最多的孔）。
	TemplateHoleNo string `json:"templateHoleNo"`
	// MaxDipDelta 倾角变化上限（度），默认 20。
	MaxDipDelta float64 `json:"maxDipDelta"`
	// CreateVersion 落库后是否建数据集版本，默认 true。
	CreateVersion *bool `json:"createVersion"`
}

// SurveyInferPoint 一个推算点。
type SurveyInferPoint struct {
	Depth   float64 `json:"depth"`
	Azimuth float64 `json:"azimuth"`
	Dip     float64 `json:"dip"`
}

// SurveyInferHole 单孔推算明细。
type SurveyInferHole struct {
	HoleID   int64              `json:"holeId"`
	HoleNo   string             `json:"holeNo"`
	DepthMax float64            `json:"depthMax"`
	Measured int                `json:"measured"` // 已有实测点数
	Action   string             `json:"action"`   // fill / skip_measured / skip_no_depth / skip_no_template
	Added    int                `json:"added"`
	Points   []SurveyInferPoint `json:"points"`
}

// SurveyInferResult 推算结果。
type SurveyInferResult struct {
	DryRun       bool              `json:"dryRun"`
	DatasetID    int64             `json:"datasetId"`
	TemplateHole string            `json:"templateHole"`
	TemplatePts  int               `json:"templatePoints"`
	HoleCount    int               `json:"holeCount"`
	HolesFilled  int               `json:"holesFilled"`
	PointsAdded  int               `json:"pointsAdded"`
	PointsKept   int               `json:"pointsKept"` // 已有测斜点（含实测），未改动
	HolesSkipped int               `json:"holesSkipped"`
	VersionID    int64             `json:"versionId,omitempty"`
	Details      []SurveyInferHole `json:"details"`
	Warnings     []string          `json:"warnings"`
}

// surveyShape 孔形模板点：深度比例 + 相对孔口的角度差。
type surveyShape struct {
	Ratio    float64
	DipDelta float64
	AzDelta  float64
}

// buildSurveyShape 从实测点提取孔形模板。
//
// 硬要求：首点在孔口（depth≈0）且至少 2 个点，否则无法确定"相对孔口的变化"。
// 返回按 Ratio 升序；Ratio>1 的点（理论上不存在）丢弃。
func buildSurveyShape(collarAz, collarDip, depthMax float64, measured []surveyMeasuredPoint) []surveyShape {
	if depthMax <= 0 || len(measured) < 2 {
		return nil
	}
	sorted := append([]surveyMeasuredPoint(nil), measured...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Depth < sorted[j].Depth })
	if math.Abs(sorted[0].Depth) > 1e-6 {
		return nil
	}
	out := make([]surveyShape, 0, len(sorted))
	out = append(out, surveyShape{Ratio: 0, DipDelta: 0, AzDelta: 0})
	for _, p := range sorted[1:] {
		r := p.Depth / depthMax
		if r <= 0 || r > 1.0001 {
			continue
		}
		out = append(out, surveyShape{
			Ratio:    math.Min(r, 1),
			DipDelta: p.Dip - collarDip,
			AzDelta:  normAzDelta(p.Azimuth - collarAz),
		})
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

// surveyMeasuredPoint 参与建模的最小点结构（避免把 model 依赖带进纯函数）。
type surveyMeasuredPoint struct {
	Depth   float64
	Azimuth float64
	Dip     float64
}

// normAzDelta 把方位差归一到 (-180, 180]，避免 359°→1° 被算成 -358°。
func normAzDelta(d float64) float64 {
	for d <= -180 {
		d += 360
	}
	for d > 180 {
		d -= 360
	}
	return d
}

// scaleShape 按孔深缩放模板的弯曲量。
//
// 为什么需要：模板孔 ZK1 在 262 m 内弯了 13.2°。若把同一个 13.2° 直接套到
// 214 m 的短孔和 385 m 的长孔上，短孔被弯过头、长孔被弯不够。按孔深等比例缩放
// （等价于"同一弯曲率"）更接近实际钻探规律，也不会让短孔凭空多弯几度。
func scaleShape(shape []surveyShape, scale float64) []surveyShape {
	if scale <= 0 || math.Abs(scale-1) < 1e-9 {
		return shape
	}
	out := make([]surveyShape, len(shape))
	for i, s := range shape {
		out[i] = surveyShape{Ratio: s.Ratio, DipDelta: s.DipDelta * scale, AzDelta: s.AzDelta * scale}
	}
	return out
}

// shapeAt 取给定深度比例处的角度差：相邻点线性插值，超出末点后保持末点值（不外推）。
//
// 为什么不在末点之后继续线性外推：模板孔只有 262 m 的实测孔形，
// 外推到 400 m 的孔会把倾角一路推到接近水平，得到的"孔"在物理上不成立。
func shapeAt(shape []surveyShape, r float64) (dipDelta, azDelta float64) {
	if len(shape) == 0 {
		return 0, 0
	}
	if r <= shape[0].Ratio {
		return shape[0].DipDelta, shape[0].AzDelta
	}
	for i := 1; i < len(shape); i++ {
		if r <= shape[i].Ratio {
			prev := shape[i-1]
			cur := shape[i]
			span := cur.Ratio - prev.Ratio
			if span <= 1e-9 {
				return cur.DipDelta, cur.AzDelta
			}
			t := (r - prev.Ratio) / span
			return prev.DipDelta + (cur.DipDelta-prev.DipDelta)*t,
				prev.AzDelta + (cur.AzDelta-prev.AzDelta)*t
		}
	}
	last := shape[len(shape)-1]
	return last.DipDelta, last.AzDelta
}

// inferSurveyPoints 按孔形模板生成推算点（纯函数，可单测）。
//
// 深度取 depthMax*i/n（i=1..n），即 1/n、2/n … 孔底；不生成 depth=0 的点
// （孔口点必须来自实测或孔口参数，不能是推算的）。
func inferSurveyPoints(collarAz, collarDip, depthMax float64, shape []surveyShape, n int, maxDipDelta float64) []SurveyInferPoint {
	if depthMax <= 0 || len(shape) < 2 {
		return nil
	}
	if n < 1 {
		n = surveyInferDefaultPoints
	}
	if maxDipDelta <= 0 {
		maxDipDelta = surveyInferMaxDipDelta
	}
	out := make([]SurveyInferPoint, 0, n)
	for i := 1; i <= n; i++ {
		r := float64(i) / float64(n)
		dipDelta, azDelta := shapeAt(shape, r)
		if dipDelta > maxDipDelta {
			dipDelta = maxDipDelta
		} else if dipDelta < -maxDipDelta {
			dipDelta = -maxDipDelta
		}
		if azDelta > 30 {
			azDelta = 30
		} else if azDelta < -30 {
			azDelta = -30
		}
		dip := clampDip(collarDip + dipDelta)
		out = append(out, SurveyInferPoint{
			Depth:   round3(depthMax * r),
			Azimuth: round2(math.Mod(collarAz+azDelta+360, 360)),
			Dip:     round2(dip),
		})
	}
	return out
}

// clampDip 限制在 (-90, 90)：正好 ±90 会让最小曲率法除零，留 0.1° 余量。
func clampDip(d float64) float64 {
	if d > 89.9 {
		return 89.9
	}
	if d < -89.9 {
		return -89.9
	}
	return d
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

// InferSurveys 为缺测斜的孔生成推算点并落库（幂等）。
//
// 判定"缺测斜"：该孔实测点（source='measured'）少于 2 个。
// 已有 ≥2 个实测点的孔一律跳过——有实测就不该用推算去盖它。
func (s *Service) InferSurveys(ctx context.Context, mineID, datasetID, userID int64, in SurveyInferRequest) (*SurveyInferResult, error) {
	if _, err := s.repo.DatasetGet(ctx, mineID, datasetID); err != nil {
		return nil, err
	}

	dryRun := true
	if in.DryRun != nil {
		dryRun = *in.DryRun
	}
	n := in.PointsPerHole
	if n <= 0 {
		n = surveyInferDefaultPoints
	}
	if n < 2 || n > 8 {
		return nil, errs.New(errs.CodeBadParam, "每孔推算点数应在 2~8 之间")
	}

	holes, err := s.repo.HolesByDataset(ctx, mineID, datasetID)
	if err != nil {
		return nil, err
	}
	byHole, err := s.repo.SurveysByDataset(ctx, mineID, datasetID)
	if err != nil {
		return nil, err
	}

	// 选模板孔：优先显式指定，否则取实测点最多的孔（并列取孔号小者，结果可复现）
	templateNo := in.TemplateHoleNo
	var templateHole *Hole
	var templateMeasured []surveyMeasuredPoint
	best := -1
	for i := range holes {
		h := &holes[i]
		measured := measuredOnly(byHole[h.ID])
		if templateNo != "" {
			if h.HoleNo == templateNo {
				templateHole = h
				templateMeasured = measured
			}
			continue
		}
		if len(measured) > best || (len(measured) == best && templateHole != nil && h.HoleNo < templateHole.HoleNo) {
			best = len(measured)
			templateHole = h
			templateMeasured = measured
		}
	}
	if templateNo != "" && templateHole == nil {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf("模板孔 %s 不在该数据集中", templateNo))
	}
	if templateHole == nil {
		return nil, errs.New(errs.CodeBadParam, "数据集没有可用于建模的孔")
	}

	shape := buildSurveyShape(templateHole.Azimuth, templateHole.Dip, templateHole.DepthMax, templateMeasured)
	res := &SurveyInferResult{
		DryRun: dryRun, DatasetID: datasetID,
		TemplateHole: templateHole.HoleNo, TemplatePts: len(templateMeasured),
		HoleCount: len(holes), Details: []SurveyInferHole{}, Warnings: []string{},
	}
	if len(shape) < 2 {
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"模板孔 %s 的实测点不足（需首点深度 0 且至少 2 点），无法建立孔形模板", templateHole.HoleNo))
		return res, nil
	}

	type pending struct {
		hole   Hole
		points []SurveyInferPoint
	}
	var toInsert []pending
	totalKept := 0

	for _, h := range holes {
		all := byHole[h.ID]
		measured := measuredOnly(all)
		totalKept += len(all)

		d := SurveyInferHole{HoleID: h.ID, HoleNo: h.HoleNo, DepthMax: h.DepthMax, Measured: len(measured), Points: []SurveyInferPoint{}}
		switch {
		case len(measured) >= 2:
			d.Action = "skip_measured"
			res.HolesSkipped++
		case h.DepthMax <= 0:
			d.Action = "skip_no_depth"
			res.HolesSkipped++
		default:
			// 模板孔形按孔深等比缩放：同弯曲率，短孔不多弯、长孔不少弯
			scaled := shape
			if templateHole.DepthMax > 0 {
				scaled = scaleShape(shape, h.DepthMax/templateHole.DepthMax)
			}
			pts := inferSurveyPoints(h.Azimuth, h.Dip, h.DepthMax, scaled, n, in.MaxDipDelta)
			d.Action = "fill"
			// 只保留"该深度还没有任何点"的推算点：已有实测点的深度不能覆盖
			pts = dropExistingDepth(pts, all)
			d.Points = pts
			d.Added = len(pts)
			if len(pts) > 0 {
				res.HolesFilled++
				res.PointsAdded += len(pts)
				toInsert = append(toInsert, pending{hole: h, points: pts})
			}
		}
		res.Details = append(res.Details, d)
	}

	res.PointsKept = totalKept

	if dryRun || len(toInsert) == 0 {
		if dryRun && len(toInsert) == 0 && res.PointsAdded == 0 && res.HolesFilled == 0 {
			res.Warnings = append(res.Warnings, "所有孔都已有 ≥2 个实测测斜点，无需推算")
		}
		return res, nil
	}

	note := fmt.Sprintf("按 %s 实测孔形推算，非实测", templateHole.HoleNo)
	createVersion := true
	if in.CreateVersion != nil {
		createVersion = *in.CreateVersion
	}

	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, p := range toInsert {
			rows := make([]HoleSurvey, 0, len(p.points))
			for _, pt := range p.points {
				rows = append(rows, HoleSurvey{
					MineID: mineID, HoleID: p.hole.ID,
					Depth: pt.Depth, Azimuth: pt.Azimuth, Dip: pt.Dip,
					Source: SurveySourceEstimated, Note: &note,
				})
			}
			if _, e := s.repo.SurveysInsertIgnore(ctx, tx, rows); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	if createVersion {
		v, e := s.CreateVersion(ctx, mineID, userID, VersionCreate{
			DatasetID: datasetID,
			Note:      fmt.Sprintf("补推算测斜 %d 孔 %d 点（来源 estimated，模板 %s）", res.HolesFilled, res.PointsAdded, templateHole.HoleNo),
			Summary:   []byte(`{"action":"survey_infer","source":"estimated"}`),
		})
		if e != nil {
			// 版本建失败不回滚测斜：数据已经落库且正确，只是缺一个提交点，
			// 把原因带回去让人补建，而不是假装没补过。
			res.Warnings = append(res.Warnings, "测斜已落库，但建版本失败："+e.Error())
		} else {
			res.VersionID = v.ID
		}
	}
	return res, nil
}

// measuredOnly 只取实测点（推算点不参与孔形建模，否则会自我引用放大偏差）。
func measuredOnly(rows []HoleSurvey) []surveyMeasuredPoint {
	out := make([]surveyMeasuredPoint, 0, len(rows))
	for _, r := range rows {
		if r.Source == "" || r.Source == SurveySourceMeasured {
			out = append(out, surveyMeasuredPoint{Depth: r.Depth, Azimuth: r.Azimuth, Dip: r.Dip})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Depth < out[j].Depth })
	return out
}

// dropExistingDepth 去掉与已有点同深度的推算点：唯一索引 (hole_id, depth) 会撞，
// 而且同深度上有实测值时必须以实测为准。
func dropExistingDepth(pts []SurveyInferPoint, existing []HoleSurvey) []SurveyInferPoint {
	if len(existing) == 0 {
		return pts
	}
	used := make(map[int64]bool, len(existing))
	for _, e := range existing {
		used[int64(math.Round(e.Depth*1000))] = true
	}
	out := pts[:0]
	for _, p := range pts {
		if used[int64(math.Round(p.Depth*1000))] {
			continue
		}
		out = append(out, p)
	}
	return out
}
