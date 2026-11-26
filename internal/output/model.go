// Package output 报表与出图模块（M6）：图框模板、出图准备、预览、DXF 导出。
//
// 依据《webMine 系统概要设计说明书》：
//   - 5.8 表 79/80（drw_frame 图框模板、drw_drawing 图纸记录）
//   - 6.4 E09/E10（PG-65 出图配置 → PG-66 预览导出）
//   - 7.2.8 接口 API-147~151
//   - 6.9.1 出图九项图签、BR-17 体检闸门、10.x「单张 A1 ≤ 30 s」
//
// 三条本模块独有的口径（都在代码里就地写清来由）：
//  1. **一个装配器，两个渲染器**。prepare / preview / export 全部走同一个 assemble()，
//     只在最后一步决定"输出成 DXF 还是 JSON"。设计明确要求"要素统计要与预览一致"——
//     写两份装配代码必然漂移，而漂移的表现是"预览里 812 个断面、导出后数一遍 800 个"，
//     现场无法判断谁对。
//  2. **图幅 + 比例换算出世界窗口，装不下就拒**。设计把 80004 叫"图幅/比例不支持"，
//     它真正的含义不是"比例不在白名单里"，而是"这张图上放不下这批要素"。
//  3. **图纸坐标系 = 图纸毫米、北向上**。世界 (E,N) 直接映射成图纸 (x,y)，
//     换算 mm = m / 比例分母 × 1000。这样 R12 打开后 1 个图形单位 = 1 mm，
//     打印按 1:比例 出图，不需要动 viewport（R12 的 viewport 支持本来就弱）。
package output

import "time"

// ===== 表 79/80 drw_frame 图框模板 =====

// Frame 图框模板。
//
// FrameConfig / TitleBlock 是 jsonb，用 []byte 承载：
//   - frame_config: {"margin":25,"coordNetSpacing":100,"paperW":841,"paperH":594}
//   - title_block:  {"mineName":[x,y],"drawingName":[x,y],...} 图签九项的锚点
//
// 为什么锚点要存库而不是代码里算死：不同设计院图签版式差别很大（有的竖排在右下、
// 有的横排在下边），而"图签九项"是硬要求、版式不是。存锚点让现场自己调版式。
type Frame struct {
	ID          int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID      int64      `gorm:"column:mine_id" json:"mineId"`
	Code        string     `gorm:"column:code" json:"code"`
	Name        string     `gorm:"column:name" json:"name"`
	PaperSize   string     `gorm:"column:paper_size" json:"paperSize"`
	ScaleDenom  int        `gorm:"column:scale_denom" json:"scaleDenom"`
	FileID      *int64     `gorm:"column:file_id" json:"fileId"`
	FrameConfig []byte     `gorm:"column:frame_config;type:jsonb" json:"-"`
	TitleBlock  []byte     `gorm:"column:title_block;type:jsonb" json:"-"`
	IsDefault   bool       `gorm:"column:is_default" json:"isDefault"`
	CreatedAt   time.Time  `gorm:"column:created_at" json:"createdAt"`
	DeletedAt   *time.Time `gorm:"column:deleted_at" json:"-"`
	Version     int        `gorm:"column:version" json:"version"`
}

// TableName 表名。
func (Frame) TableName() string { return "drw_frame" }

// ===== 表 80/80 drw_drawing 图纸记录 =====

// Drawing 一次出图的记录。
//
// Status 四态：draft（prepare 之后）→ generating（导出任务抢到）→ ready / failed。
// 状态机统一走 10005/409，且状态切换与副作用（写 file_id）在同一条 UPDATE 里，
// 避免"文件写完了但状态还是 generating"这类半成品。
type Drawing struct {
	ID          int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID      int64      `gorm:"column:mine_id" json:"mineId"`
	ProjectID   *int64     `gorm:"column:project_id" json:"projectId"`
	FrameID     int64      `gorm:"column:frame_id" json:"frameId"`
	LayerMapID  *int64     `gorm:"column:layer_map_id" json:"layerMapId"`
	Code        string     `gorm:"column:code" json:"code"`
	Name        string     `gorm:"column:name" json:"name"`
	LevelID     *int64     `gorm:"column:level_id" json:"levelId"`
	Elements    []byte     `gorm:"column:elements;type:jsonb" json:"-"`
	Params      []byte     `gorm:"column:params;type:jsonb" json:"-"`
	FileID      *int64     `gorm:"column:file_id" json:"fileId"`
	EntityStats []byte     `gorm:"column:entity_stats;type:jsonb" json:"-"`
	Status      string     `gorm:"column:status" json:"status"`
	DurationMS  *int       `gorm:"column:duration_ms" json:"durationMs"`
	GeneratedAt *time.Time `gorm:"column:generated_at" json:"generatedAt"`
	CreatedAt   time.Time  `gorm:"column:created_at" json:"createdAt"`
	CreatedBy   int64      `gorm:"column:created_by" json:"createdBy"`
	DeletedAt   *time.Time `gorm:"column:deleted_at" json:"-"`
	Version     int        `gorm:"column:version" json:"version"`
}

// TableName 表名。
func (Drawing) TableName() string { return "drw_drawing" }

// ===== 对外视图 =====

// FrameView 图框视图（PG-65 的下拉与图签映射检查）。
type FrameView struct {
	ID         int64   `json:"id"`
	Code       string  `json:"code"`
	Name       string  `json:"name"`
	PaperSize  string  `json:"paperSize"`
	PaperW     float64 `json:"paperW"` // mm
	PaperH     float64 `json:"paperH"` // mm
	ScaleDenom int     `json:"scaleDenom"`
	IsDefault  bool    `json:"isDefault"`
	FileID     *int64  `json:"fileId"`
	// Margin / CoordNetSpacing 来自 frame_config，缺省 25 / 100。
	Margin          float64 `json:"margin"`
	CoordNetSpacing float64 `json:"coordNetSpacing"`
	// TitleBlockFields 九项中已在 title_block 里给出锚点的；MissingFields 是缺的。
	// 缺任何一项都不允许出图（80001）——图签缺项比"图不好看"严重得多，
	// 它是图纸的法定标识。
	TitleBlockFields []string `json:"titleBlockFields"`
	MissingFields    []string `json:"missingFields"`
}

// TitleFieldView 图签一项。Key 是九项的标准键（进 DXF 用），Label 是界面中文。
type TitleFieldView struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
	// Missing 值缺失（不是锚点缺失）。缺值时整张图不允许导出。
	Missing bool `json:"missing"`
}

// CheckView 一条体检/告警。
//
// Code 用 80xxx 码段，前端据此区分"必须处理"与"知道就好"：
// Level=error 阻断；Level=warning 只提示（例如断面未闭合将以虚线表示）。
type CheckView struct {
	Code     int    `json:"code"`
	Level    string `json:"level"`
	Message  string `json:"message"`
	Blocking bool   `json:"blocking"`
}

// ElementInput 要素清单的一项。
//
// Type 取值与设计一致：traverse / tunnel_section / grade_line / sample_point /
// text / legend / coord_net / title_block。
// Options 按类型取不同键：
//   - text:        {"text":"...","x":500000,"y":3200000,"height":3.5,"rotation":0}
//   - coord_net:   {"spacing":100}
//   - sample_point:{"radius":1.0}
type ElementInput struct {
	Type    string         `json:"type"`
	Source  string         `json:"source"`
	LayerID *int64         `json:"layerId"`
	Options map[string]any `json:"options"`
}

// PrepareRequest 出图准备（API-149）。
//
// Code 可省：省了就用 prj_code_rule 里 rule_type='drawing_no' 的规则生成图号。
// 规则模板在 0010 里种的是 "{level}-{seq}"，即"中段号-流水号"，正是设计要求的图号形态。
type PrepareRequest struct {
	ProjectID  *int64         `json:"projectId"`
	FrameID    int64          `json:"frameId"`
	LevelID    *int64         `json:"levelId"`
	ScaleDenom int            `json:"scaleDenom"`
	Elements   []ElementInput `json:"elements"`
	LayerMapID *int64         `json:"layerMapId"`
	Name       string         `json:"name"`
	Drawer     string         `json:"drawer"`
	Checker    string         `json:"checker"`
	Code       string         `json:"code"`
}

// PrepareResult prepare 的响应（设计 7.3.32）。
type PrepareResult struct {
	DrawingID        int64            `json:"drawingId"`
	Code             string           `json:"code"`
	Status           string           `json:"status"`
	EntityStats      map[string]int   `json:"entityStats"`
	Checks           []CheckView      `json:"checks"`
	EstimatedSeconds int              `json:"estimatedSeconds"`
	Frame            FrameView        `json:"frame"`
	TitleBlock       []TitleFieldView `json:"titleBlock"`
	// Window 世界窗口（米）。前端预览与"图幅装不装得下"的判定都用它。
	Window   WorldRect `json:"window"`
	Warnings []string  `json:"warnings"`
}

// WorldRect 世界坐标窗口（米，E/N）。
type WorldRect struct {
	MinE float64 `json:"minE"`
	MinN float64 `json:"minN"`
	MaxE float64 `json:"maxE"`
	MaxN float64 `json:"maxN"`
}

// Width 东西向跨度（米）。
func (r WorldRect) Width() float64 { return r.MaxE - r.MinE }

// Height 南北向跨度（米）。
func (r WorldRect) Height() float64 { return r.MaxN - r.MinN }

// ===== 预览 =====

// PreviewEnt 预览里的一个图元。坐标是**图纸毫米**，前端直接按 paperW/paperH 建视口。
//
// 为什么不给世界坐标让前端自己换算：换算里包含了"窗口居中、网格对齐"这些
// 服务端已经做过的决定，前端再算一次就会出现"预览里的线没落在坐标网格上"。
type PreviewEnt struct {
	Kind string `json:"kind"` // line / polyline / text / circle / rect
	// Pts 折线点列 [[x,y],...]（mm）。line 给 2 点，rect 给 4 点。
	Pts [][2]float64 `json:"pts,omitempty"`
	// Text / H / Rot 仅 kind=text 用。
	Text string  `json:"text,omitempty"`
	H    float64 `json:"h,omitempty"`
	Rot  float64 `json:"rot,omitempty"`
	// Layer 所属图层代号，前端按层设色与线型。
	Layer string `json:"layer"`
}

// PreviewLayer 一个图层及其图元。
type PreviewLayer struct {
	Code     string       `json:"code"`
	Name     string       `json:"name"`
	Color    string       `json:"color"` // #RRGGBB
	LineType string       `json:"lineType"`
	InLegend bool         `json:"inLegend"`
	Entities []PreviewEnt `json:"entities"`
}

// PreviewResult 图纸预览（GET /output/drawings/{id}/preview）。
//
// 这个接口设计里没有，但 PG-66 是"画布工作台"，没有几何就没法画。
// 不加它，预览只能靠前端把要素自己再捞一遍——那正是"统计与预览不一致"的来源。
type PreviewResult struct {
	DrawingID  int64            `json:"drawingId"`
	Code       string           `json:"code"`
	Name       string           `json:"name"`
	Status     string           `json:"status"`
	PaperW     float64          `json:"paperW"`
	PaperH     float64          `json:"paperH"`
	Margin     float64          `json:"margin"`
	ScaleDenom int              `json:"scaleDenom"`
	Window     WorldRect        `json:"window"`
	Layers     []PreviewLayer   `json:"layers"`
	Stats      map[string]int   `json:"stats"`
	Checks     []CheckView      `json:"checks"`
	TitleBlock []TitleFieldView `json:"titleBlock"`
	FileID     *int64           `json:"fileId"`
	DurationMS int              `json:"durationMs"`
	Warnings   []string         `json:"warnings"`
}

// DrawingView 图纸记录（API-151）。
type DrawingView struct {
	ID          int64            `json:"id"`
	Code        string           `json:"code"`
	Name        string           `json:"name"`
	Status      string           `json:"status"`
	ProjectID   *int64           `json:"projectId"`
	FrameID     int64            `json:"frameId"`
	LevelID     *int64           `json:"levelId"`
	FileID      *int64           `json:"fileId"`
	EntityStats map[string]int   `json:"entityStats"`
	DurationMS  int              `json:"durationMs"`
	GeneratedAt *string          `json:"generatedAt"`
	CreatedAt   string           `json:"createdAt"`
	Elements    []ElementInput   `json:"elements"`
	TitleBlock  []TitleFieldView `json:"titleBlock"`
	Version     int              `json:"version"`
}
