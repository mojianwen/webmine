// generated.go 服务端生成文件的落库与释放。
//
// 用于"内容由服务自己产生"的场景（目前是 M4 三角网分块 WMTIN1 载荷）。
// 与 Direct 的差别：不走上传会话、不校验扩展名与魔数——这些字节没经过客户端，
// 不存在"把 exe 改名成 wmtin"的风险；但必须照常走 sha256 去重与引用计数，
// 因为同一份分块在「同 DTM 重算」「多版本 DTM」之间往往逐字节相同。
package file

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// SaveGenerated 把服务端生成的字节登记成 sys_file（物理对象照常写存储）。
//
// 返回的记录 ref_count 已含本次引用，调用方放弃该文件时必须调 Release，
// 否则对象存储里会留下永远没人引用、也不会被 Purge 扫到的孤儿（Purge 只清
// ref_count<=0 且 expire_at 到期的记录）。
func (s *Service) SaveGenerated(ctx context.Context, mineID, userID int64, name, ext, mime string, data []byte, bizType string, bizID *int64) (*File, error) {
	if len(data) == 0 {
		// sys_file 有 ck_file_size (size_bytes > 0)，空内容写进去必然违反约束。
		// 在这里先拦，报错能说清是"生成内容为空"，而不是一句约束冲突。
		return nil, errs.New(errs.CodeBadParam, "生成文件内容为空")
	}
	ext = strings.ToLower(ext)
	if ext != "" && !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "generated" + ext
	}

	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])

	if exist, err := s.repo.FindBySha(ctx, mineID, sha); err != nil {
		return nil, errs.New(errs.CodeInternal, "查询文件去重失败").Wrap(err)
	} else if exist != nil {
		if e := s.repo.IncRef(ctx, exist.ID); e != nil {
			return nil, errs.New(errs.CodeInternal, "更新引用计数失败").Wrap(e)
		}
		exist.RefCount++
		return exist, nil
	}

	key := buildKey(mineID, time.Now(), sha, ext)
	if err := s.store.Put(ctx, key, bytes.NewReader(data), int64(len(data))); err != nil {
		return nil, errs.New(errs.CodeStorageUnavail, "写入存储失败，请检查磁盘/对象存储").Wrap(err)
	}

	rec := &File{
		MineID: mineID, StorageKey: key, OrigName: name,
		Ext: strPtr(strings.TrimPrefix(ext, ".")), MimeType: ptrIfNotEmpty(mime),
		SizeBytes: int64(len(data)), Sha256: sha, RefCount: 1,
		BizType: ptrIfNotEmpty(bizType), BizID: bizID, UploadedBy: userID,
	}
	if err := s.repo.Insert(ctx, rec); err != nil {
		// 照搬 land 的做法：元数据没落成，刚写进去的物理对象必须立刻删掉。
		_ = s.store.Delete(ctx, key)
		return nil, errs.New(errs.CodeInternal, "写入文件元数据失败").Wrap(err)
	}
	return rec, nil
}

// Release 释放一次引用；归零时删物理对象并软删记录。
//
// 幂等：记录已不存在（已释放过、被清理、或软删）时返回 nil。清理路径必须幂等——
// 构网事务失败要回滚已写的分块文件，这段代码会在"写了一半就失败"的情况下被调用，
// 若它本身不能重复执行，重试就会把别的 DTM 正在用的引用数减掉。
func (s *Service) Release(ctx context.Context, mineID, fileID int64) error {
	if fileID <= 0 {
		return nil
	}
	f, err := s.repo.Get(ctx, mineID, fileID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return errs.New(errs.CodeInternal, "查询文件失败").Wrap(err)
	}
	gone, err := s.repo.DecRef(ctx, fileID)
	if err != nil {
		return errs.New(errs.CodeInternal, "更新引用计数失败").Wrap(err)
	}
	if !gone {
		return nil
	}
	if e := s.store.Delete(ctx, f.StorageKey); e != nil && !errors.Is(e, ErrNotExist) {
		return errs.New(errs.CodeStorageUnavail, "删除对象存储文件失败").Wrap(e)
	}
	return s.repo.SoftDelete(ctx, fileID)
}
