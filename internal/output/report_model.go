// report_model.go 报表模板与导出记录的表模型与对外视图。
//
// 表结构见设计 5.8 表 77/80（rpt_template）与表 78/80（rpt_export）。
// jsonb 列一律用 []byte 承载并在视图层转成 map——直接用 map 当 gorm 字段会在
// postgres 驱动上退化成 text，读出来是一串转义过的 JSON。
package output

import "time"

// ===== 表 77/80 rpt_template 报表模板 =====

// RptTemplate 报表模板。
//
// Mapping 的形态是 {"D5":"blockNo","E5":"area"}：键是数据区第一行的单元格，
// 值是字段键。行数不写进映射——数据有几行就往下铺几行（见 report_fields.go）。
type RptTemplate struct {
	ID           int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID       int64      `gorm:"column:mine_id" json:"mineId"`
	Code         string     `gorm:"column:code" json:"code"`
	Name         string     `gorm:"column:name" json:"name"`
	DataSource   string     `gorm:"column:data_source" json:"dataSource"`
	FileID       *int64     `gorm:"column:file_id" json:"fileId"`
	Mapping      []byte     `gorm:"column:mapping;type:jsonb" json:"-"`
	SummaryDims  []byte     `gorm:"column:summary_dims;type:jsonb" json:"-"`
	HeaderFields []byte     `gorm:"column:header_fields;type:jsonb" json:"-"`
	SheetName    *string    `gorm:"column:sheet_name" json:"sheetName"`
	IsDefault    bool       `gorm:"column:is_default" json:"isDefault"`
	CreatedAt    time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt    time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy    int64      `gorm:"column:created_by" json:"createdBy"`
	DeletedAt    *time.Time `gorm:"column:deleted_at" json:"-"`
	Version      int        `gorm:"column:version" json:"version"`
}

// TableName 表名。
func (RptTemplate) TableName() string { return "rpt_template" }

// ===== 表 78/80 rpt_export 报表导出记录 =====

// RptExport 一次导出的凭据。
//
// 这一行是审计意义上的"这张表是哪一版数据、按什么口径、有没有打草稿水印"的证据，
// 少记一项，事后就无法回答客户"你们上个月给我的储量表怎么是未审批的"。
type RptExport struct {
	ID               int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID           int64     `gorm:"column:mine_id" json:"mineId"`
	ProjectID        *int64    `gorm:"column:project_id" json:"projectId"`
	TemplateID       int64     `gorm:"column:template_id" json:"templateId"`
	ReserveVersionID *int64    `gorm:"column:reserve_version_id" json:"reserveVersionId"`
	DataSource       string    `gorm:"column:data_source" json:"dataSource"`
	FileID           *int64    `gorm:"column:file_id" json:"fileId"`
	WithWatermark    bool      `gorm:"column:with_watermark" json:"withWatermark"`
	FooterText       *string   `gorm:"column:footer_text" json:"footerText"`
	VersionSnapshot  []byte    `gorm:"column:version_snapshot;type:jsonb" json:"-"`
	CreatedAt        time.Time `gorm:"column:created_at" json:"createdAt"`
	CreatedBy        int64     `gorm:"column:created_by" json:"createdBy"`
}

// TableName 表名。
func (RptExport) TableName() string { return "rpt_export" }

// ===== 对外视图 =====

// TemplateView 模板视图（PG-70 列表与编辑）。
type TemplateView struct {
	ID            int64             `json:"id"`
	Code          string            `json:"code"`
	Name          string            `json:"name"`
	DataSource    string            `json:"dataSource"`
	DataSourceLbl string            `json:"dataSourceLabel"`
	FileID        *int64            `json:"fileId"`
	SheetName     string            `json:"sheetName"`
	Mapping       map[string]string `json:"mapping"`
	SummaryDims   []SummaryDimView  `json:"summaryDims"`
	HeaderFields  map[string]string `json:"headerFields"`
	IsDefault     bool              `json:"isDefault"`
	Version       int               `json:"version"`
	// Builtin 内置模板（随矿山自动补种）。内置模板可以改，但"删除"只停用，
	// 下次补种又回来——这一点在界面上说清楚，否则用户会以为删除没生效。
	Builtin bool `json:"builtin"`
	// MissingFields 必需列里还没映射的字段键。**保存时就该是空的**；
	// 非空只可能出现在"字段字典升级后老模板没跟着改"的场景，导出前必须补齐。
	MissingFields []string `json:"missingFields"`
	// RowStart / ColumnCount 从 mapping 解析出来的版式信息，前端显示"数据从第几行第几列开始"。
	RowStart    int       `json:"rowStart"`
	ColumnCount int       `json:"columnCount"`
	ColumnOrder []ColumnV `json:"columns"`
	UpdatedAt   string    `json:"updatedAt"`
}

// ColumnV 一列的展示信息（PG-70 右侧的列预览）。
type ColumnV struct {
	Cell  string `json:"cell"`
	Col   int    `json:"col"`
	Field string `json:"field"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
}

// SummaryDimView 一个汇总维度。
type SummaryDimView struct {
	By    string `json:"by"`
	Label string `json:"label"`
}

// TemplateInput 保存模板（API-153）。
//
// Version：新建传 0；更新传读到的 version（乐观锁）。用调用方传来的版本号做条件，
// 而不是"函数内部刚查到的"——后者永远命中，等于没锁（见项目备忘的乐观锁条目）。
type TemplateInput struct {
	// ID 更新时必填（设计 API-153 只有 POST /output/templates，id 只能走请求体）。
	ID           int64             `json:"id"`
	Code         string            `json:"code"`
	Name         string            `json:"name"`
	DataSource   string            `json:"dataSource"`
	FileID       *int64            `json:"fileId"`
	SheetName    string            `json:"sheetName"`
	Mapping      map[string]string `json:"mapping"`
	SummaryDims  []SummaryDimView  `json:"summaryDims"`
	HeaderFields map[string]string `json:"headerFields"`
	IsDefault    bool              `json:"isDefault"`
	Version      int               `json:"version"`
}

// PreviewRequest 报表预览（API-154）与导出（API-155）共用的请求体。
type PreviewRequest struct {
	TemplateID       int64          `json:"templateId"`
	DataSource       string         `json:"dataSource"`
	ProjectID        *int64         `json:"projectId"`
	ReserveVersionID *int64         `json:"reserveVersionId"`
	CalcChainID      *int64         `json:"calcChainId"`
	DatasetID        *int64         `json:"datasetId"`
	Element          string         `json:"element"`
	Filters          map[string]any `json:"filters"`
	MaxRows          int            `json:"maxRows"`
}

// ExportRequest 导出请求：预览字段 + 文件名 + nonce。
type ExportRequest struct {
	PreviewRequest
	FileName string `json:"fileName"`
	// Nonce 幂等键的一部分。设计 7.3.35 明确：报表导出是**唯一**允许绕开幂等复用的
	// 任务类型，理由是"导出无副作用、用户预期每次都能拿到文件"。前端每次导出传新值，
	// 缺省服务端生成 UUID —— 于是"连点两次导出"会得到两个任务，这是有意为之。
	Nonce string `json:"nonce"`
}

// ReportPreview 报表预览响应（设计 7.3.34 的字段名一个一个对齐）。
//
// 叫 ReportPreview 而不是 PreviewResult：后者已被图纸预览（PG-66）占用，
// 两个"预览"在同一包里同名只会让后来者改错文件。
type ReportPreview struct {
	TemplateID   int64      `json:"templateId"`
	TemplateName string     `json:"templateName"`
	DataSource   string     `json:"dataSource"`
	Headers      []string   `json:"headers"`
	Rows         [][]string `json:"rows"`
	TotalRows    int        `json:"totalRows"`
	Truncated    bool       `json:"truncated"`
	FooterText   string     `json:"footerText"`
	// Watermark 非空即表示导出会打水印（成果版本未发布）。
	// 它是**提示不是错误**：未审批的成果照样能导，只是打上"草稿"（BR-14 / EX-38）。
	Watermark     string         `json:"watermark"`
	Element       string         `json:"element"`
	RowStart      int            `json:"rowStart"`
	TemplateFile  *int64         `json:"templateFileId"`
	MissingFields []string       `json:"missingFields"`
	Checks        []CheckView    `json:"checks"`
	ReserveTitle  string         `json:"reserveTitle"`
	VersionInfo   map[string]any `json:"versionInfo"`
	Extra         map[string]any `json:"extra"`
}

// ExportAccepted 导出受理（202）。
type ExportAccepted struct {
	TaskID   int64 `json:"taskId"`
	ExportID int64 `json:"exportId"`
}

// ExportView 导出记录（API-156）。
type ExportView struct {
	ID             int64          `json:"id"`
	TemplateID     int64          `json:"templateId"`
	TemplateName   string         `json:"templateName"`
	DataSource     string         `json:"dataSource"`
	FileID         *int64         `json:"fileId"`
	FileName       string         `json:"fileName"`
	WithWatermark  bool           `json:"withWatermark"`
	FooterText     string         `json:"footerText"`
	VersionSnap    map[string]any `json:"versionSnapshot"`
	ReserveVersion *int64         `json:"reserveVersionId"`
	CreatedAt      string         `json:"createdAt"`
	CreatedBy      int64          `json:"createdBy"`
}
