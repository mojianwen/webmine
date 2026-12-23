package surface

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
	"github.com/daoyuntech/webmine/pkg/dxf"
)

// ===== B-07 等高线 / 剖面导出 =====
//
// 图层规范（验收要求"图层规范"）：前缀区分产品域，DGX = 地形图类，DMX = 剖面图类。
// 颜色按工程制图惯例：首曲线淡（灰 8）、计曲线重（绿 3）、地形剖面线（红 1）。
// 图层名一律 ASCII —— R12 的 $DWGCODEPAGE 没有 UTF-8，中文图层名在部分 CAD 上会变成乱码层。
const (
	layerContour     = "DGX-CONTOUR" // 首曲线
	layerIndex       = "DGX-INDEX"   // 计曲线
	layerContourText = "DGX-CTEXT"   // 等高线注记
	layerProfile     = "DMX-SURFACE" // 剖面地形线
	layerProfileGrid = "DMX-GRID"    // 剖面网格
	layerFrame       = "DMX-FRAME"   // 图框
	layerAnno        = "DMX-ANNO"    // 标注文字
)

// 等高距允许范围：0.1 m（精细地形）~ 50 m（露天采场大范围）。
// 上限不是技术限制而是防呆——等高距填 1000 出来只有两三条线，用户会以为"没生成"。
const (
	minContourInterval = 0.1
	maxContourInterval = 50.0
)

// ContourQuery 等高线生成/导出参数。
type ContourQuery struct {
	Interval    float64 `json:"interval"`
	IndexEvery  int     `json:"indexEvery"`
	SimplifyTol float64 `json:"simplifyTol"`
}

// SectionQuery 剖面导出参数。
//
// 坐标用**工程坐标**（E/N），不是局部坐标：剖切线是用户在平面图上点的，
// 换算成局部坐标会引入第二套原点约定，而导出物必须能回到原始位置。
type SectionQuery struct {
	X1          float64 `json:"x1"`
	Y1          float64 `json:"y1"`
	X2          float64 `json:"x2"`
	Y2          float64 `json:"y2"`
	SimplifyTol float64 `json:"simplifyTol"`
	// GridDist 竖向网格（距离方向）间距 m，<=0 自动
	GridDist float64 `json:"gridDist"`
	// GridElev 横向网格（高程方向）间距 m，<=0 自动
	GridElev float64 `json:"gridElev"`
}

// ExportFile 一个待下载的文件。
type ExportFile struct {
	FileName string
	Content  []byte
}

// Contours 生成等高线（JSON，供前端预览）。
func (s *Service) Contours(ctx context.Context, mineID, dtmID int64, q ContourQuery) (*calc.ContourResult, error) {
	mesh, err := s.meshForExport(ctx, mineID, dtmID)
	if err != nil {
		return nil, err
	}
	opt, e := contourOptions(q)
	if e != nil {
		return nil, e
	}
	res, err := calc.Contours(mesh.Vertices, mesh.Faces, opt)
	if err != nil {
		return nil, errs.New(errs.CodeBadParam, err.Error()).Wrap(err)
	}
	return res, nil
}

// ExportContoursDxf 导出等高线 DXF（图层 DGX-CONTOUR / DGX-INDEX / DGX-CTEXT）。
func (s *Service) ExportContoursDxf(ctx context.Context, mineID, dtmID int64, q ContourQuery) (*ExportFile, error) {
	mesh, err := s.meshForExport(ctx, mineID, dtmID)
	if err != nil {
		return nil, err
	}
	opt, e := contourOptions(q)
	if e != nil {
		return nil, e
	}
	res, err := calc.Contours(mesh.Vertices, mesh.Faces, opt)
	if err != nil {
		return nil, errs.New(errs.CodeBadParam, err.Error()).Wrap(err)
	}

	e0, e1, n0, n1 := meshExtent(mesh)
	textH := clampFloat(math.Hypot(e1-e0, n1-n0)/1200, 0.5, 20)

	w := dxf.NewWriter()
	w.SetUnit(dxf.Meters)
	w.AddLayer(dxf.Layer{Name: layerContour, Color: 8})
	w.AddLayer(dxf.Layer{Name: layerIndex, Color: 3})
	w.AddLayer(dxf.Layer{Name: layerContourText, Color: 7})

	// 注记去重：同一高程常被地形切成好几段（山脊/沟谷各一条），每段都标会把
	// "975.00" 在同一张图上重复四五次。只标最长的那一段——那是主线条，
	// 人手翻图时先看到的也是它。
	longest := make(map[float64]int, len(res.Lines))
	for i, l := range res.Lines {
		if !l.Index {
			continue
		}
		if cur, ok := longest[l.Elevation]; !ok || len(l.Points) > len(res.Lines[cur].Points) {
			longest[l.Elevation] = i
		}
	}

	for i, l := range res.Lines {
		layer := layerContour
		if l.Index {
			layer = layerIndex
		}
		pts := make([]dxf.Point, 0, len(l.Points))
		for _, p := range l.Points {
			pts = append(pts, dxf.Point{X: p[0], Y: p[1], Z: l.Elevation})
		}
		w.Polyline3D(layer, pts, l.Closed)

		// 注记只挂计曲线：每条都标会把图糊成一片（同"块段号 >40 就不挂"的取舍）。
		if l.Index && len(l.Points) >= 2 && longest[l.Elevation] == i {
			at, rot := labelAnchor(l.Points)
			w.Text(layerContourText, dxf.Point{X: at[0], Y: at[1], Z: l.Elevation},
				textH, fmt.Sprintf("%.2f", l.Elevation), rot)
		}
	}
	content, err := w.Bytes()
	if err != nil {
		return nil, errs.New(errs.CodeBadParam, "等高线内容为空，没有可导出的线").Wrap(err)
	}
	return &ExportFile{
		FileName: fmt.Sprintf("%s-等高线-%gm.dxf", sanitizeFileName(mesh.Name), opt.Interval),
		Content:  content,
	}, nil
}

// SectionProfile 只算剖面不导出（前端画二维剖面图用）。
func (s *Service) SectionProfile(ctx context.Context, mineID, dtmID int64, q SectionQuery) (*calc.SectionProfile, error) {
	mesh, err := s.meshForExport(ctx, mineID, dtmID)
	if err != nil {
		return nil, err
	}
	in, e := sectionInput(q)
	if e != nil {
		return nil, e
	}
	prof, err := calc.Section(mesh.Vertices, mesh.Faces, in)
	if err != nil {
		return nil, errs.New(errs.CodeBadParam, err.Error()).Wrap(err)
	}
	return prof, nil
}

// ExportSectionDxf 导出剖面 DXF。
//
// 图面坐标是**局部坐标**（X = 沿剖切线的累计距离，Y = 高程），故意不混用工程坐标：
// 剖面图的横轴是"距离"而不是"东坐标"，把两者塞进同一坐标系会让 CAD 的 zoom extents
// 把剖面压成一条线（工程坐标 500000 量级 vs 剖面长 500）。
// 剖切线的真实位置以文字标注给出，需要平面图就用等高线 DXF。
func (s *Service) ExportSectionDxf(ctx context.Context, mineID, dtmID int64, q SectionQuery) (*ExportFile, error) {
	mesh, err := s.meshForExport(ctx, mineID, dtmID)
	if err != nil {
		return nil, err
	}
	in, e := sectionInput(q)
	if e != nil {
		return nil, e
	}
	prof, err := calc.Section(mesh.Vertices, mesh.Faces, in)
	if err != nil {
		return nil, errs.New(errs.CodeBadParam, err.Error()).Wrap(err)
	}

	// ---- 网格与图框尺度 ----
	gridDist := q.GridDist
	if gridDist <= 0 {
		gridDist = niceStep(prof.Length / 8)
	}
	gridElev := q.GridElev
	if gridElev <= 0 {
		gridElev = niceStep((prof.ZMax - prof.ZMin) / 6)
	}
	// 高程上下各留一格余量，地形线不贴框
	zFloor := math.Floor(prof.ZMin/gridElev)*gridElev - gridElev
	zCeil := math.Ceil(prof.ZMax/gridElev)*gridElev + gridElev

	textH := clampFloat(math.Max(prof.Length, zCeil-zFloor)/70, 0.3, 8)
	margin := textH * 6

	w := dxf.NewWriter()
	w.SetUnit(dxf.Meters)
	w.AddLayer(dxf.Layer{Name: layerProfile, Color: 1})
	w.AddLayer(dxf.Layer{Name: layerProfileGrid, Color: 8, LineType: dxf.LineDashed})
	w.AddLayer(dxf.Layer{Name: layerFrame, Color: 7})
	w.AddLayer(dxf.Layer{Name: layerAnno, Color: 7})

	// ---- 图框 ----
	x0, x1 := -margin, prof.Length+margin
	y0, y1 := zFloor-textH*3, zCeil+textH*2
	w.Polyline3D(layerFrame, []dxf.Point{
		{X: x0, Y: y0}, {X: x1, Y: y0}, {X: x1, Y: y1}, {X: x0, Y: y1},
	}, true)

	// ---- 网格 ----
	for d := 0.0; d <= prof.Length+1e-9; d += gridDist {
		w.Line(layerProfileGrid, dxf.Point{X: d, Y: zFloor}, dxf.Point{X: d, Y: zCeil})
		w.Text(layerAnno, dxf.Point{X: d, Y: zFloor - textH*1.6}, textH*0.85, fmt.Sprintf("%.0f", d), 0)
	}
	for z := zFloor; z <= zCeil+1e-9; z += gridElev {
		w.Line(layerProfileGrid, dxf.Point{X: 0, Y: z}, dxf.Point{X: prof.Length, Y: z})
		w.Text(layerAnno, dxf.Point{X: -margin + textH, Y: z + textH*0.3}, textH*0.85, fmt.Sprintf("%.1f", z), 0)
	}

	// ---- 地形线 ----
	terrain := make([]dxf.Point, 0, len(prof.Points))
	for _, p := range prof.Points {
		terrain = append(terrain, dxf.Point{X: p.Dist, Y: p.Z})
	}
	w.Polyline3D(layerProfile, terrain, false)

	// ---- 标注 ----
	// 标注内容一律 ASCII：R12 写 UTF-8 中文在 CAD 里必乱码，见 pkg/dxf 包注释。
	w.Text(layerAnno, dxf.Point{X: 0, Y: y1 - textH*1.2}, textH,
		fmt.Sprintf("SECTION  L=%.1fm  Z=%.1f~%.1f", prof.Length, prof.ZMin, prof.ZMax), 0)
	w.Text(layerAnno, dxf.Point{X: 0, Y: zFloor - textH*3.2}, textH*0.9,
		fmt.Sprintf("P0 E=%.3f N=%.3f", in.P0[0], in.P0[1]), 0)
	w.Text(layerAnno, dxf.Point{X: prof.Length * 0.55, Y: zFloor - textH*3.2}, textH*0.9,
		fmt.Sprintf("P1 E=%.3f N=%.3f", in.P1[0], in.P1[1]), 0)
	if prof.OutRange > 0 {
		// 剖切线超出地形范围时必须写出来，否则用户会把"图到这里就断了"当成导出失败
		w.Text(layerAnno, dxf.Point{X: 0, Y: zFloor - textH*4.4}, textH*0.9,
			fmt.Sprintf("WARN %.1fm outside terrain coverage", prof.OutRange), 0)
	}

	content, err := w.Bytes()
	if err != nil {
		return nil, errs.New(errs.CodeBadParam, "剖面内容为空，没有可导出的线").Wrap(err)
	}
	return &ExportFile{
		FileName: fmt.Sprintf("%s-剖面-%.0f_%.0f.dxf", sanitizeFileName(mesh.Name), in.P0[0], in.P0[1]),
		Content:  content,
	}, nil
}

// meshForExport 取整网网格。复用 dtmMesh：导出与三维渲染必须吃同一份数据，
// 分开取会在"面数上限"上出现两套口径（三维 50 万面、导出不限），
// 结果同一份地形三维看得见、导出说超限。
func (s *Service) meshForExport(ctx context.Context, mineID, dtmID int64) (*DtmMeshResult, error) {
	return s.dtmMesh(ctx, mineID, dtmID, 0)
}

func contourOptions(q ContourQuery) (calc.ContourOptions, error) {
	if !(q.Interval > 0) {
		return calc.ContourOptions{}, errs.New(errs.CodeBadParam, "等高距必须大于 0")
	}
	if q.Interval < minContourInterval || q.Interval > maxContourInterval {
		return calc.ContourOptions{}, errs.New(errs.CodeBadParam,
			fmt.Sprintf("等高距需在 %g ~ %g m 之间（填 %g 会得到一张全是线的图或只有两三条线的图）",
				minContourInterval, maxContourInterval, q.Interval))
	}
	return calc.ContourOptions{
		Interval:    q.Interval,
		IndexEvery:  q.IndexEvery,
		SimplifyTol: q.SimplifyTol,
	}, nil
}

func sectionInput(q SectionQuery) (calc.SectionInput, error) {
	if math.Hypot(q.X2-q.X1, q.Y2-q.Y1) < 1e-6 {
		return calc.SectionInput{}, errs.New(errs.CodeBadParam, "剖切线起点与终点重合")
	}
	return calc.SectionInput{
		P0:          [2]float64{q.X1, q.Y1},
		P1:          [2]float64{q.X2, q.Y2},
		SimplifyTol: q.SimplifyTol,
	}, nil
}

func meshExtent(m *DtmMeshResult) (e0, e1, n0, n1 float64) {
	e0, n0 = math.Inf(1), math.Inf(1)
	e1, n1 = math.Inf(-1), math.Inf(-1)
	for _, v := range m.Vertices {
		e0 = math.Min(e0, v[0])
		e1 = math.Max(e1, v[0])
		n0 = math.Min(n0, v[1])
		n1 = math.Max(n1, v[1])
	}
	return
}

// labelAnchor 给等高线注记选一个落点与旋转角：取折线中点，方向沿该段走向。
// 文字不倒置：角度落在 (-90, 90] 之外就转 180°（工程制图惯例，倒着写的标高没人看）。
func labelAnchor(pts [][2]float64) ([2]float64, float64) {
	mid := len(pts) / 2
	if mid >= len(pts) {
		mid = len(pts) - 1
	}
	prev := mid - 1
	if prev < 0 {
		prev = 0
	}
	next := mid + 1
	if next >= len(pts) {
		next = len(pts) - 1
	}
	dx := pts[next][0] - pts[prev][0]
	dy := pts[next][1] - pts[prev][1]
	rot := math.Atan2(dy, dx) * 180 / math.Pi
	if rot > 90 || rot <= -90 {
		rot += 180
	}
	if rot > 90 {
		rot -= 180
	}
	return pts[mid], rot
}

// niceStep 把任意步长吸附到 1/2/5×10^n，网格刻度才会是 100/200/500 这种整数。
func niceStep(raw float64) float64 {
	if !(raw > 0) || math.IsInf(raw, 0) {
		return 10
	}
	exp := math.Pow(10, math.Floor(math.Log10(raw)))
	for _, m := range []float64{1, 2, 5, 10} {
		if raw <= m*exp {
			return m * exp
		}
	}
	return 10 * exp
}

func clampFloat(v, lo, hi float64) float64 {
	if math.IsNaN(v) || v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// sanitizeFileName 去掉 Windows/CAD 不允许出现在文件名里的字符，保留中文
// （下载走 RFC 5987 的 filename*，中文是合法的）。
func sanitizeFileName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "dtm"
	}
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			b.WriteByte('_')
		default:
			if r < 32 {
				continue
			}
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "dtm"
	}
	return out
}
