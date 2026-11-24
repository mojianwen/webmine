// Package survey 地下测量与成图模块（M5）：导线+测站+支距 → 断面 → 实体 → 验收量。
//
// 依据《webMine 系统概要设计说明书》：
//   - 5.7 表 66~76（sur_* 十一张表）
//   - 6.6.6 场景 SF-22 / SF-23（步距法单组录入、批量支距导入）
//   - 7.2.x 接口 API-135~146
//   - 8.6 ALG-20~27（断面轮廓、蒙皮、布尔并集、出口检查、岔口裁剪、腰线、编号）
//
// 分层与 M1~M4 一致：model → repo → service → http。
// 几何算法：能下沉 PostGIS 的下沉（ST_IsValid / ST_Volume），纯数值与拓扑放 pkg/calc。
//
// 当前进度（M5-2）：导线、测站、支距录入、单组即出断面、批量支距导入。
// 实体蒙皮（ALG-21/22/23）与岔口裁剪（ALG-24）在 M5-4、M5-5 实现。
package survey

import (
	"time"

	"github.com/daoyuntech/webmine/pkg/geom"
)

// 关于 geom 列的读写口径（踩过一次就够）：
//
//   - 写：一律 `ST_GeomFromText(?, 0)` 显式转换，不把 WKT 字符串直接当 geometry 参数塞进去。
//     直接塞依赖 PostGIS 的隐式 text→geometry 转换，而驱动可能把 string 当 bytea 送进去，
//     报 "parse error - invalid geometry"（SQLSTATE XX000），报错行号指向 INSERT，
//     看不出是哪一列的问题。
//   - 读：一律 `ST_AsText(geom)` 显式取文本。不要指望驱动把 geometry 反序列化成 string，
//     pgx 常态是给 EWKB 字节——同一份代码换个驱动版本就从"能用"变成"全空无报错"。

// ===== 表 66/80 sur_traverse 导线 =====

// Traverse 导线：巷道名 + 前后测点串成的三维折线，是支距定位与腰线的骨架。
//
// GeomText 不是表列：查询时用 `ST_AsText(geom) AS geom_text` 显式取 WKT。
// 不依赖驱动对 geometry 列的返回形态——pgx 通常给 EWKB 字节，而各家驱动/版本的
// 行为不一致，一旦变成字节，解析代码会在"某台机器上好好的、另一台上全空"。
type Traverse struct {
	ID           int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID       int64     `gorm:"column:mine_id" json:"mineId"`
	ProjectID    *int64    `gorm:"column:project_id" json:"projectId"`
	Code         string    `gorm:"column:code" json:"code"`
	TunnelName   string    `gorm:"column:tunnel_name" json:"tunnelName"`
	LevelID      *int64    `gorm:"column:level_id" json:"levelId"`
	TraverseType string    `gorm:"column:traverse_type" json:"traverseType"`
	FromPoint    *string   `gorm:"column:from_point" json:"fromPoint"`
	ToPoint      *string   `gorm:"column:to_point" json:"toPoint"`
	TotalLength  *float64  `gorm:"column:total_length" json:"totalLength"`
	GeomText     string    `gorm:"column:geom_text" json:"-"`
	CreatedAt    time.Time `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt    time.Time `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy    int64     `gorm:"column:created_by" json:"-"`
	Version      int       `gorm:"column:version;default:1" json:"version"`
}

// TableName 固定表名。
func (Traverse) TableName() string { return "sur_traverse" }

// ===== 表 67/80 sur_station 测站 =====

// Station 测站：导线点坐标与顶底板高程。
//
// 表里**没有顺序列**（DDL 只给了 station_no 和唯一索引 traverse_id+station_no）。
// 导线走向因此按 id 升序还原——建导线时按用户录入顺序一次性批量 INSERT，
// 自增 id 的顺序即录入顺序。后续若要"在中间插站"，必须走重建导线，
// 不能靠改 station_no 硬凑：字符排序下 "10" < "2"，导线会自己打结。
type Station struct {
	ID          int64       `gorm:"column:id;primaryKey" json:"id"`
	MineID      int64       `gorm:"column:mine_id" json:"mineId"`
	TraverseID  int64       `gorm:"column:traverse_id" json:"traverseId"`
	StationNo   string      `gorm:"column:station_no" json:"stationNo"`
	StationName *string     `gorm:"column:station_name" json:"stationName"`
	Geom        geom.PointZ `gorm:"column:geom" json:"geom"`
	RoofElev    *float64    `gorm:"column:roof_elev" json:"roofElev"`
	FloorElev   *float64    `gorm:"column:floor_elev" json:"floorElev"`
	MeasuredAt  *time.Time  `gorm:"column:measured_at" json:"measuredAt"`
	CreatedAt   time.Time   `gorm:"column:created_at" json:"createdAt"`
}

// TableName 固定表名。
func (Station) TableName() string { return "sur_station" }

// ===== 表 68/80 sur_offset_record 支距记录 =====

// OffsetRecord 一组支距：步距 + 左右距 + 上下高。**一行即一个断面**。
//
// station_seq 是"站序"（同导线内唯一），step_dist 是沿中线的**累积**桩号。
// 两者都要单调：EX-52 就是"第 3 个步距 2.1 m 小于前一步距 3.4 m"。
type OffsetRecord struct {
	ID          int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID      int64     `gorm:"column:mine_id" json:"mineId"`
	TraverseID  int64     `gorm:"column:traverse_id" json:"traverseId"`
	StationSeq  int       `gorm:"column:station_seq" json:"stationSeq"`
	StepDist    float64   `gorm:"column:step_dist" json:"stepDist"`
	LeftDist    float64   `gorm:"column:left_dist" json:"leftDist"`
	RightDist   float64   `gorm:"column:right_dist" json:"rightDist"`
	UpHeight    float64   `gorm:"column:up_height" json:"upHeight"`
	DownHeight  float64   `gorm:"column:down_height" json:"downHeight"`
	AdvanceMode string    `gorm:"column:advance_mode" json:"advanceMode"`
	GroupKey    *string   `gorm:"column:group_key" json:"groupKey"`
	CreatedAt   time.Time `gorm:"column:created_at" json:"createdAt"`
}

// TableName 固定表名。
func (OffsetRecord) TableName() string { return "sur_offset_record" }

// ===== 表 70/80 sur_tunnel_section 巷道断面 =====

// TunnelSection 断面：轮廓（世界坐标 PolygonZ）+ 面积 + 周长 + 中心偏移。
//
// geom 存**世界坐标**，不是局部坐标：ALG-21 C4 要求"断面必须落在中线上
// （垂距 ≤ 0.1 m）"，蒙皮时两断面之间直接按点连面；如果这里存局部坐标，
// 蒙皮前还得再查一次导线，且一旦导线被改，断面的世界位置会悄悄漂移而没人知道。
type TunnelSection struct {
	ID          int64    `gorm:"column:id;primaryKey" json:"id"`
	MineID      int64    `gorm:"column:mine_id" json:"mineId"`
	TunnelID    *int64   `gorm:"column:tunnel_id" json:"tunnelId"`
	TraverseID  *int64   `gorm:"column:traverse_id" json:"traverseId"`
	SectionNo   string   `gorm:"column:section_no" json:"sectionNo"`
	Station     *float64 `gorm:"column:station" json:"station"`
	SectionType string   `gorm:"column:section_type" json:"sectionType"`
	Params      []byte   `gorm:"column:params;type:jsonb" json:"-"`
	// geom 列刻意不映射到结构体。断面轮廓以世界坐标一次性写入（INSERT 时用
	// ST_GeomFromText），业务层从不回读它——界面画剖面用的是提交时的局部点列，
	// 蒙皮（ALG-21）走 SQL 侧的 ST_AsText。映射进来只会在读回时拿到一坨 EWKB 字节，
	// 然后被某段代码当 WKT 去解析，出错位置离根因很远。
	Area           *float64   `gorm:"column:area" json:"area"`
	Perimeter      *float64   `gorm:"column:perimeter" json:"perimeter"`
	CenterOffset   float64    `gorm:"column:center_offset" json:"centerOffset"`
	SourceMode     string     `gorm:"column:source_mode" json:"sourceMode"`
	IsClosed       bool       `gorm:"column:is_closed" json:"isClosed"`
	IsInterpolated bool       `gorm:"column:is_interpolated" json:"isInterpolated"`
	IsActual       bool       `gorm:"column:is_actual" json:"isActual"`
	CreatedAt      time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt      time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy      int64      `gorm:"column:created_by" json:"-"`
	DeletedAt      *time.Time `gorm:"column:deleted_at" json:"-"`
	Version        int        `gorm:"column:version;default:1" json:"version"`
}

// TableName 固定表名。
func (TunnelSection) TableName() string { return "sur_tunnel_section" }

// ===== 对外视图 =====

// TraverseView 导线视图（列表与详情共用）。
type TraverseView struct {
	ID           int64     `json:"id"`
	ProjectID    *int64    `json:"projectId"`
	Code         string    `json:"code"`
	TunnelName   string    `json:"tunnelName"`
	LevelID      *int64    `json:"levelId"`
	TraverseType string    `json:"traverseType"`
	FromPoint    string    `json:"fromPoint"`
	ToPoint      string    `json:"toPoint"`
	TotalLength  *float64  `json:"totalLength"`
	StationCount int       `json:"stationCount"`
	OffsetCount  int       `json:"offsetCount"`
	SectionCount int       `json:"sectionCount"`
	CreatedAt    time.Time `json:"createdAt"`
}

// StationView 测站视图。Seq 是**导线内的位置序号**（1 起），由 id 升序推出。
type StationView struct {
	ID          int64      `json:"id"`
	Seq         int        `json:"seq"`
	StationNo   string     `json:"stationNo"`
	StationName string     `json:"stationName"`
	E           float64    `json:"e"`
	N           float64    `json:"n"`
	Z           float64    `json:"z"`
	RoofElev    *float64   `json:"roofElev"`
	FloorElev   *float64   `json:"floorElev"`
	MeasuredAt  *time.Time `json:"measuredAt"`
}

// OffsetView 支距视图。
type OffsetView struct {
	ID          int64   `json:"id"`
	StationSeq  int     `json:"stationSeq"`
	StepDist    float64 `json:"stepDist"`
	LeftDist    float64 `json:"leftDist"`
	RightDist   float64 `json:"rightDist"`
	UpHeight    float64 `json:"upHeight"`
	DownHeight  float64 `json:"downHeight"`
	AdvanceMode string  `json:"advanceMode"`
	GroupKey    string  `json:"groupKey"`
}

// SectionView 断面视图。Points 是局部坐标 (U,V)，仅供界面画剖面示意图——
// 落库的是世界坐标，回读后还原局部坐标要多算一次反变换，没必要。
// 界面要"随输入实时重绘"，用提交时的局部点列最直接。
type SectionView struct {
	ID             int64          `json:"id"`
	TunnelID       *int64         `json:"tunnelId"`
	TraverseID     *int64         `json:"traverseId"`
	SectionNo      string         `json:"sectionNo"`
	Station        *float64       `json:"station"`
	SectionType    string         `json:"sectionType"`
	Area           *float64       `json:"area"`
	Perimeter      *float64       `json:"perimeter"`
	CenterOffset   float64        `json:"centerOffset"`
	SourceMode     string         `json:"sourceMode"`
	IsClosed       bool           `json:"isClosed"`
	IsInterpolated bool           `json:"isInterpolated"`
	IsActual       bool           `json:"isActual"`
	Width          float64        `json:"width"`
	Height         float64        `json:"height"`
	Params         map[string]any `json:"params,omitempty"`
	CreatedAt      time.Time      `json:"createdAt"`
	// TraverseCode / TunnelName 来自导线（列表页要显示"哪条巷道第几段"）。
	TraverseCode string `json:"traverseCode,omitempty"`
	TunnelName   string `json:"tunnelName,omitempty"`
	Version      int    `json:"version,omitempty"`

	// Points 局部轮廓点列（U,V），界面画剖面示意图用。
	//
	// 为什么可能存在 PointsAvailable=false：M5-2 生成的断面只把四个支距写进 params，
	// 没存点列。此时**不能**用 width/height 反推一个矩形来凑——半圆拱会被画成
	// 矩形，图上看起来"正常"，但形状是错的。宁可显示"无点列，请重新生成"。
	Points          [][2]float64 `json:"points,omitempty"`
	PointsAvailable bool         `json:"pointsAvailable"`
}

// SectionRow 断面列表行（带导线侧信息，供 SearchSections / GetSection 扫描）。
type SectionRow struct {
	ID             int64     `gorm:"column:id"`
	TunnelID       *int64    `gorm:"column:tunnel_id"`
	TraverseID     *int64    `gorm:"column:traverse_id"`
	SectionNo      string    `gorm:"column:section_no"`
	Station        *float64  `gorm:"column:station"`
	SectionType    string    `gorm:"column:section_type"`
	Params         []byte    `gorm:"column:params"`
	Area           *float64  `gorm:"column:area"`
	Perimeter      *float64  `gorm:"column:perimeter"`
	CenterOffset   float64   `gorm:"column:center_offset"`
	SourceMode     string    `gorm:"column:source_mode"`
	IsClosed       bool      `gorm:"column:is_closed"`
	IsInterpolated bool      `gorm:"column:is_interpolated"`
	IsActual       bool      `gorm:"column:is_actual"`
	CreatedAt      time.Time `gorm:"column:created_at"`
	Version        int       `gorm:"column:version"`
	TraverseCode   string    `gorm:"column:traverse_code"`
	TunnelName     string    `gorm:"column:tunnel_name"`
}

// SectionFilter 断面检索条件（PG-61）。
type SectionFilter struct {
	Keyword        string
	TraverseID     int64
	SectionType    string
	IsClosed       *bool
	IsInterpolated *bool
	Limit          int
	Offset         int
}
