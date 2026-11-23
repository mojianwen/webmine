// version.go 数据集版本的最小创建逻辑（F-B17 的前置子集）。
//
// 主线3 的统计结果与质量报告都绑 dataset_version_id（表 42 / 表 41 的 NOT NULL 外键），
// 而主线1/2 只做数据录入、还没有版本管理。这里先提供"确保有当前版本"这一件事：
//   - 已存在版本 → 直接用最新的；
//   - 一期还没有任何版本 → 自动建 v1（note 标注"系统自动创建"，可审计）。
//
// 完整的版本管理（提交变更集 / 差异 / 回滚 / 锁定 / 导出）在主线4 实现。
package geo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// EnsureCurrentVersion 确保数据集有当前版本，返回该版本。
//
// 并发安全：靠 uq_geo_dataset_version(dataset_id, version_no) 兜底——两个请求同时建 v1 时，
// 落败的一方拿到唯一键冲突，改为重查已有版本。
func (s *Service) EnsureCurrentVersion(ctx context.Context, mineID, datasetID, userID int64) (*DatasetVersion, error) {
	if _, err := s.repo.DatasetGet(ctx, mineID, datasetID); err != nil {
		return nil, err
	}
	v, err := s.repo.VersionCurrent(ctx, datasetID)
	if err != nil {
		return nil, err
	}
	if v != nil {
		return v, nil
	}

	nv := &DatasetVersion{
		MineID:      mineID,
		DatasetID:   datasetID,
		VersionNo:   1,
		ChangeSeq:   0,
		Summary:     []byte(`{"auto":true,"reason":"首次自动建版"}`),
		Note:        "初始版本（系统自动创建）",
		Status:      "committed",
		CommittedBy: userID,
	}
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if e := s.repo.VersionInsert(ctx, tx, nv); e != nil {
			return e
		}
		return s.repo.DatasetSetCurrentVersion(ctx, tx, datasetID, nv.ID)
	})
	if err != nil {
		if isUniqueViolation(err) {
			// 并发建版：重查已存在的版本
			return s.repo.VersionCurrent(ctx, datasetID)
		}
		return nil, err
	}
	return nv, nil
}

// ListVersions 版本列表（PG-32 用，主线4 扩充）。
func (s *Service) ListVersions(ctx context.Context, mineID, datasetID int64) ([]DatasetVersion, error) {
	if _, err := s.repo.DatasetGet(ctx, mineID, datasetID); err != nil {
		return nil, err
	}
	return s.repo.VersionList(ctx, datasetID)
}

// CreateVersion 把一个提交点固化为不可变版本（API-065）。
//
// 三条硬要求（BR-02 / F-B17）：
//   - version_no 单调递增、不跳号、不复用（事务内 MAX+1 并加行锁）；
//   - change_seq 冻结为当前水位，作为"这一版改到第几条变更"的凭据；
//   - expectedChangeSeq 做乐观并发：前端拿的是旧水位就 409，防双击出两个版本。
func (s *Service) CreateVersion(ctx context.Context, mineID, userID int64, in VersionCreate) (*DatasetVersion, error) {
	if _, err := s.repo.DatasetGet(ctx, mineID, in.DatasetID); err != nil {
		return nil, err
	}
	if len(in.Note) == 0 || len(in.Note) > 500 {
		return nil, errs.New(errs.CodeBadParam, "变更说明必填且不超过 500 字")
	}

	// 乐观并发：水位变了说明有人在你看页面之后改过数据
	curSeq, err := s.repo.ChangeMaxSeq(ctx, in.DatasetID)
	if err != nil {
		return nil, err
	}
	if in.ExpectedChangeSeq != nil && *in.ExpectedChangeSeq != curSeq {
		return nil, errs.New(errs.CodeBadParam,
			fmt.Sprintf("数据在提交前已被修改（当前变更水位 %d，你看到的是 %d），请刷新后重新提交",
				curSeq, *in.ExpectedChangeSeq))
	}

	var created *DatasetVersion
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 取当前最大版本号并加行锁，避免并发跳号
		maxNo, err := s.repo.VersionNextNo(ctx, tx, in.DatasetID)
		if err != nil {
			return err
		}
		summary := in.Summary
		if len(summary) == 0 {
			summary = []byte(`{}`)
		}
		status := "committed"
		if in.Lock {
			status = "locked"
		}
		nv := &DatasetVersion{
			MineID:      mineID,
			DatasetID:   in.DatasetID,
			VersionNo:   maxNo,
			ChangeSeq:   curSeq,
			Summary:     summary,
			Note:        in.Note,
			Status:      status,
			CommittedBy: userID,
		}
		if in.Lock {
			now := time.Now()
			nv.LockedAt = &now
		}
		if err := s.repo.VersionInsert(ctx, tx, nv); err != nil {
			return err
		}
		if err := s.repo.DatasetSetCurrentVersion(ctx, tx, in.DatasetID, nv.ID); err != nil {
			return err
		}
		created = nv
		return nil
	})
	if err != nil {
		return nil, err
	}
	// 版本变更 → 旧质量报告置过期（表 41 注释：版本变更后标 is_stale）
	_ = s.repo.QualityReportMarkStale(ctx, in.DatasetID)
	return created, nil
}

// LockVersion 锁定版本：锁定后禁止写入，也不能再作为回滚目标（EX-21）。
//
// 设计里"被计算任务引用即锁"，那属于 M3 计算链的职责；一期先提供显式锁定入口。
func (s *Service) LockVersion(ctx context.Context, mineID, versionID int64) (*DatasetVersion, error) {
	v, err := s.repo.VersionGet(ctx, mineID, versionID)
	if err != nil {
		if err == ErrNotFound {
			return nil, errs.New(errs.CodeBadParam, "版本不存在或不属于该矿山")
		}
		return nil, err
	}
	if v.Status == "obsolete" {
		return nil, errs.New(errs.CodeVersionLocked, "已作废的版本不能锁定")
	}
	if v.Status == "locked" {
		return v, nil // 幂等：已锁就返回现状
	}
	if err := s.repo.VersionLock(ctx, versionID); err != nil {
		return nil, err
	}
	return s.repo.VersionGet(ctx, mineID, versionID)
}

// VersionCreate 建版本入参。
type VersionCreate struct {
	DatasetID         int64  `json:"datasetId"`
	Note              string `json:"note"`
	Summary           []byte `json:"summary"`
	ExpectedChangeSeq *int64 `json:"expectedChangeSeq"` // 乐观并发：与当前水位不一致则拒绝
	Lock              bool   `json:"lock"`              // 提交即锁定
}

// GetVersion 取版本（供质量报告/导出校验归属）。
func (s *Service) GetVersion(ctx context.Context, mineID, versionID int64) (*DatasetVersion, error) {
	v, err := s.repo.VersionGet(ctx, mineID, versionID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, errs.New(errs.CodeBadParam, "数据集版本不存在或不属于该矿山")
		}
		return nil, err
	}
	return v, nil
}
