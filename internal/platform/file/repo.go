package file

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// Repo sys_file 存储层。所有查询都带 mine_id，禁止跨矿读（2.8）。
type Repo struct {
	db *gorm.DB
}

// NewRepo 构造。
func NewRepo(db *gorm.DB) *Repo { return &Repo{db: db} }

// ErrNotFound 文件记录不存在或已软删。
var ErrNotFound = errors.New("file: 文件记录不存在")

// FindBySha 同矿内按 sha256 查重（去重用，只认未删除且还有引用的）。
func (r *Repo) FindBySha(ctx context.Context, mineID int64, sha string) (*File, error) {
	var f File
	err := r.db.WithContext(ctx).
		Where("mine_id = ? AND sha256 = ? AND deleted_at IS NULL AND ref_count > 0", mineID, sha).
		Order("id").First(&f).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// Get 按 id 取（带 mine 隔离）。
func (r *Repo) Get(ctx context.Context, mineID, id int64) (*File, error) {
	var f File
	err := r.db.WithContext(ctx).
		Where("id = ? AND mine_id = ? AND deleted_at IS NULL", id, mineID).
		First(&f).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// Insert 插入一条完成态记录（一次 INSERT，不做两步）。
func (r *Repo) Insert(ctx context.Context, f *File) error {
	return r.db.WithContext(ctx).Create(f).Error
}

// IncRef 复用已有物理文件，引用计数 +1。
func (r *Repo) IncRef(ctx context.Context, id int64) error {
	return r.db.WithContext(ctx).Exec(
		`UPDATE sys_file SET ref_count = ref_count + 1 WHERE id = ? AND deleted_at IS NULL`, id).Error
}

// DecRef 引用计数 -1，减到 0 返回 true（调用方负责删物理文件）。
func (r *Repo) DecRef(ctx context.Context, id int64) (bool, error) {
	var left int32
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`UPDATE sys_file SET ref_count = ref_count - 1 WHERE id = ? AND ref_count > 0`, id).Error; err != nil {
			return err
		}
		return tx.Raw(`SELECT ref_count FROM sys_file WHERE id = ?`, id).Scan(&left).Error
	})
	if err != nil {
		return false, err
	}
	return left <= 0, nil
}

// SoftDelete 软删记录（物理文件由调用方在引用归零后删除）。
func (r *Repo) SoftDelete(ctx context.Context, id int64) error {
	return r.db.WithContext(ctx).Exec(
		`UPDATE sys_file SET deleted_at = now() WHERE id = ? AND deleted_at IS NULL`, id).Error
}

// ListExpired 到期且无引用的文件（导出产物 7 天清理，4.4.5）。
func (r *Repo) ListExpired(ctx context.Context, now time.Time, limit int) ([]File, error) {
	if limit <= 0 {
		limit = 100
	}
	var out []File
	err := r.db.WithContext(ctx).
		Where("deleted_at IS NULL AND ref_count <= 0 AND expire_at IS NOT NULL AND expire_at <= ?", now).
		Order("id").Limit(limit).Find(&out).Error
	return out, err
}

// Audit 写审计（sys_audit_log 为按月分区表，只 INSERT）。
//
// 下载必须留痕（3.4.5「记审计」）：图纸外泄的内审场景里，这条记录是唯一证据。
func (r *Repo) Audit(ctx context.Context, mineID, userID int64, userName, action, objectID string, extra map[string]any) error {
	if userID <= 0 {
		return nil
	}
	return r.db.WithContext(ctx).Exec(
		`INSERT INTO sys_audit_log (mine_id, user_id, user_name, source, action, object_type, object_id, after_value, trace_id)
		 VALUES (?, ?, ?, 'web', ?, 'sys_file', ?, ?, ?)`,
		mineID, userID, userName, action, objectID, jsonOrNull(extra), traceOrNull(extra)).Error
}

func jsonOrNull(v map[string]any) any {
	if len(v) == 0 {
		return nil
	}
	b, err := jsonMarshal(v)
	if err != nil {
		return nil
	}
	return string(b)
}

func traceOrNull(v map[string]any) any {
	if s, ok := v["traceId"].(string); ok && s != "" {
		return s
	}
	return nil
}
