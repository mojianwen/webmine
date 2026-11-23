// Package surface 表面模型与算量模块（M4）：点集、DTM 构网、体积与土方平衡。
//
// 依据《webMine 系统概要设计说明书》：
//   - 5.6 表 59~65（srf_* 七张表的结构与约束）
//   - C.2 功能清单 F-D01~F-D10
//   - 7.2.6 接口清单 API-125~API-134
//
// 分层与 M1~M3 一致：model（表映射）→ repo（数据访问）→ service（业务编排）→ http（接入）。
// 几何算法一律下沉 PostGIS（构网用 ST_DelaunayTriangles），Go 只做过滤、分块与编解码。
package surface

import (
	"time"

	"github.com/daoyuntech/webmine/pkg/geom"
)

// ===== 表 59/80 srf_point_set 点集 =====

// PointSet 点集元数据。去重规则必须显式记录（F-D01 规则①）。
type PointSet struct {
	ID            int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID        int64      `gorm:"column:mine_id" json:"mineId"`
	ProjectID     *int64     `gorm:"column:project_id" json:"projectId"`
	Code          string     `gorm:"column:code" json:"code"`
	Name          string     `gorm:"column:name" json:"name"`
	SourceType    string     `gorm:"column:source_type" json:"sourceType"`
	PointCount    int        `gorm:"column:point_count" json:"pointCount"`
	ValidCount    int        `gorm:"column:valid_count" json:"validCount"`
	ZMin          *float64   `gorm:"column:z_min" json:"zMin"`
	ZMax          *float64   `gorm:"column:z_max" json:"zMax"`
	DedupeRule    string     `gorm:"column:dedupe_rule" json:"dedupeRule"`
	DedupeDist    float64    `gorm:"column:dedupe_dist" json:"dedupeDist"`
	DecimateRatio *float64   `gorm:"column:decimate_ratio" json:"decimateRatio"`
	SrcFileID     *int64     `gorm:"column:src_file_id" json:"srcFileId"`
	CreatedAt     time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt     time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy     int64      `gorm:"column:created_by" json:"-"`
	DeletedAt     *time.Time `gorm:"column:deleted_at" json:"-"`
	Version       int        `gorm:"column:version;default:1" json:"version"`
}

// TableName 固定表名。
func (PointSet) TableName() string { return "srf_point_set" }

// ===== 表 60/80 srf_point 点 =====

// Point 测量点/散点。geom 为 SRID=0 的 PointZ（矿山当前坐标系 E/N/Z）。
type Point struct {
	ID          int64       `gorm:"column:id;primaryKey" json:"id"`
	MineID      int64       `gorm:"column:mine_id" json:"mineId"`
	PointSetID  int64       `gorm:"column:point_set_id" json:"pointSetId"`
	PointNo     string      `gorm:"column:point_no" json:"pointNo"`
	PointCode   *string     `gorm:"column:point_code" json:"pointCode"`
	Geom        geom.PointZ `gorm:"column:geom" json:"geom"`
	Elevation   *float64    `gorm:"column:elevation" json:"elevation"`
	LayerID     *int64      `gorm:"column:layer_id" json:"layerId"`
	IsAnomaly   bool        `gorm:"column:is_anomaly" json:"isAnomaly"`
	AnomalyNote *string     `gorm:"column:anomaly_note" json:"anomalyNote"`
	Attr        []byte      `gorm:"column:attr;type:jsonb" json:"-"`
	CreatedAt   time.Time   `gorm:"column:created_at" json:"createdAt"`
}

// TableName 固定表名。
func (Point) TableName() string { return "srf_point" }

// ===== 表 61/80 srf_dtm DTM 元数据 =====

// Dtm DTM 元数据。boundary/bbox 为 PostGIS 几何，按 EWKB 字节存取，
// 业务层只用它们的 WKT 形式（repo 内部转换），不在这里做几何运算。
type Dtm struct {
	ID          int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID      int64      `gorm:"column:mine_id" json:"mineId"`
	ProjectID   *int64     `gorm:"column:project_id" json:"projectId"`
	Code        string     `gorm:"column:code" json:"code"`
	Name        string     `gorm:"column:name" json:"name"`
	PointSetID  *int64     `gorm:"column:point_set_id" json:"pointSetId"`
	VersionNo   int        `gorm:"column:version_no" json:"versionNo"`
	BuildMethod string     `gorm:"column:build_method" json:"buildMethod"`
	PointCount  int        `gorm:"column:point_count" json:"pointCount"`
	FaceCount   int64      `gorm:"column:face_count" json:"faceCount"`
	ChunkCount  int        `gorm:"column:chunk_count" json:"chunkCount"`
	ZMin        *float64   `gorm:"column:z_min" json:"zMin"`
	ZMax        *float64   `gorm:"column:z_max" json:"zMax"`
	Boundary    []byte     `gorm:"column:boundary" json:"-"`
	BBox        []byte     `gorm:"column:bbox" json:"-"`
	BuildParams []byte     `gorm:"column:build_params;type:jsonb" json:"-"`
	HasHole     bool       `gorm:"column:has_hole" json:"hasHole"`
	HoleNote    *string    `gorm:"column:hole_note" json:"holeNote"`
	Status      string     `gorm:"column:status" json:"status"`
	CreatedAt   time.Time  `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt   time.Time  `gorm:"column:updated_at" json:"updatedAt"`
	CreatedBy   int64      `gorm:"column:created_by" json:"-"`
	DeletedAt   *time.Time `gorm:"column:deleted_at" json:"-"`
	Version     int        `gorm:"column:version;default:1" json:"version"`
}

// TableName 固定表名。
func (Dtm) TableName() string { return "srf_dtm" }

// ===== 表 62/80 srf_mesh_chunk 三角网分块 =====

// MeshChunk 三角网分块（WMTIN1 二进制，每块独立可解）。
type MeshChunk struct {
	ID          int64     `gorm:"column:id;primaryKey" json:"id"`
	MineID      int64     `gorm:"column:mine_id" json:"mineId"`
	DtmID       int64     `gorm:"column:dtm_id" json:"dtmId"`
	ChunkNo     int       `gorm:"column:chunk_no" json:"chunkNo"`
	ChunkX      int       `gorm:"column:chunk_x" json:"chunkX"`
	ChunkY      int       `gorm:"column:chunk_y" json:"chunkY"`
	LodLevel    int16     `gorm:"column:lod_level" json:"lodLevel"`
	VertexCount int       `gorm:"column:vertex_count" json:"vertexCount"`
	FaceCount   int       `gorm:"column:face_count" json:"faceCount"`
	ZMin        *float64  `gorm:"column:z_min" json:"zMin"`
	ZMax        *float64  `gorm:"column:z_max" json:"zMax"`
	BBox        []byte    `gorm:"column:bbox" json:"-"`
	Data        []byte    `gorm:"column:data" json:"-"`
	FileID      *int64    `gorm:"column:file_id" json:"fileId"`
	ByteSize    int       `gorm:"column:byte_size" json:"byteSize"`
	CreatedAt   time.Time `gorm:"column:created_at" json:"createdAt"`
}

// TableName 固定表名。
func (MeshChunk) TableName() string { return "srf_mesh_chunk" }

// ===== 对外视图 =====

// PointSetView 点集视图（列表/详情共用）。
type PointSetView struct {
	ID         int64     `json:"id"`
	ProjectID  *int64    `json:"projectId"`
	Code       string    `json:"code"`
	Name       string    `json:"name"`
	SourceType string    `json:"sourceType"`
	PointCount int       `json:"pointCount"`
	ValidCount int       `json:"validCount"`
	Anomaly    int       `json:"anomalyCount"`
	ZMin       *float64  `json:"zMin"`
	ZMax       *float64  `json:"zMax"`
	DedupeRule string    `json:"dedupeRule"`
	DedupeDist float64   `json:"dedupeDist"`
	SrcFileID  *int64    `json:"srcFileId"`
	CreatedAt  time.Time `json:"createdAt"`
}

// DtmView DTM 视图（列表/详情共用）。
type DtmView struct {
	ID          int64          `json:"id"`
	ProjectID   *int64         `json:"projectId"`
	Code        string         `json:"code"`
	Name        string         `json:"name"`
	PointSetID  *int64         `json:"pointSetId"`
	VersionNo   int            `json:"versionNo"`
	BuildMethod string         `json:"buildMethod"`
	PointCount  int            `json:"pointCount"`
	FaceCount   int64          `json:"faceCount"`
	ChunkCount  int            `json:"chunkCount"`
	ZMin        *float64       `json:"zMin"`
	ZMax        *float64       `json:"zMax"`
	HasHole     bool           `json:"hasHole"`
	HoleNote    *string        `json:"holeNote"`
	Status      string         `json:"status"`
	Area        float64        `json:"area"`
	BuildParams map[string]any `json:"buildParams,omitempty"`
	CreatedAt   time.Time      `json:"createdAt"`
}

// ChunkView 分块清单项（不含二进制载荷——载荷走单独下载接口）。
type ChunkView struct {
	ID          int64     `json:"id"`
	ChunkNo     int       `json:"chunkNo"`
	ChunkX      int       `json:"chunkX"`
	ChunkY      int       `json:"chunkY"`
	LodLevel    int16     `json:"lodLevel"`
	VertexCount int       `json:"vertexCount"`
	FaceCount   int       `json:"faceCount"`
	ZMin        *float64  `json:"zMin"`
	ZMax        *float64  `json:"zMax"`
	BBox        []float64 `json:"bbox"` // [minX,minY,maxX,maxY]
	ByteSize    int       `json:"byteSize"`
}
