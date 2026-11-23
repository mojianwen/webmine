package file

import (
	"time"
)

// File sys_file 的 GORM 映射。
//
// 注意：这张表**没有 status 列**，语义就是「元数据存在即代表文件可用」（3.4.5 / 6.x 大段强调）。
// 因此任何「先占位、后改状态」的写法都是错的——要保证可用性，只能靠「临时目录 + 校验 + 原子移动 + 一次 INSERT」。
type File struct {
	ID         int64      `gorm:"column:id;primaryKey" json:"id"`
	MineID     int64      `gorm:"column:mine_id" json:"mineId"`
	StorageKey string     `gorm:"column:storage_key" json:"-"`
	OrigName   string     `gorm:"column:orig_name" json:"origName"`
	Ext        *string    `gorm:"column:ext" json:"ext,omitempty"`
	MimeType   *string    `gorm:"column:mime_type" json:"mimeType,omitempty"`
	SizeBytes  int64      `gorm:"column:size_bytes" json:"sizeBytes"`
	Sha256     string     `gorm:"column:sha256" json:"sha256"`
	RefCount   int32      `gorm:"column:ref_count" json:"refCount"`
	BizType    *string    `gorm:"column:biz_type" json:"bizType,omitempty"`
	BizID      *int64     `gorm:"column:biz_id" json:"bizId,omitempty"`
	UploadedBy int64      `gorm:"column:uploaded_by" json:"uploadedBy"`
	ExpireAt   *time.Time `gorm:"column:expire_at" json:"expireAt,omitempty"`
	CreatedAt  time.Time  `gorm:"column:created_at" json:"createdAt"`
	DeletedAt  *time.Time `gorm:"column:deleted_at" json:"-"`
}

// TableName 表名。
func (File) TableName() string { return "sys_file" }

// FileView 对外视图（7.5.3 响应体）。
type FileView struct {
	FileID    int64  `json:"fileId"`
	Status    string `json:"status"` // 恒为 ready：sys_file 没有中间态
	OrigName  string `json:"origName"`
	SizeBytes int64  `json:"sizeBytes"`
	Sha256    string `json:"sha256"`
	MimeType  string `json:"mimeType,omitempty"`
	RefCount  int32  `json:"refCount"`
	Dedup     bool   `json:"dedup"` // true 表示命中去重，复用了同 sha256 的物理文件
}

func toView(f *File, dedup bool) *FileView {
	v := &FileView{
		FileID: f.ID, Status: "ready", OrigName: f.OrigName,
		SizeBytes: f.SizeBytes, Sha256: f.Sha256, RefCount: f.RefCount, Dedup: dedup,
	}
	if f.MimeType != nil {
		v.MimeType = *f.MimeType
	}
	return v
}
