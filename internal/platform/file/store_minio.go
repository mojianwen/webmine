package file

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// MinioStore 对象存储后端（storage.driver=minio 时启用）。
//
// 与 local 的差别只有一个：物理位置在远端，键的拼法完全一致（同为 {mine}/{yyyy}/{mm}/{uuid8}/{sha16}.{ext}），
// 因此切换后端不需要迁移 sys_file 里的 storage_key——这是当初把 key 设计成「业务可读、与后端无关」的收益。
type MinioStore struct {
	cli    *minio.Client
	bucket string
}

// NewMinioStore 连接 MinIO 并确认桶存在（不存在直接报错，不静默建桶）。
func NewMinioStore(endpoint, accessKey, secretKey, bucket, region string, useSSL bool) (*MinioStore, error) {
	cli, err := minio.New(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(accessKey, secretKey, ""),
		Secure: useSSL,
		Region: region,
	})
	if err != nil {
		return nil, fmt.Errorf("初始化 MinIO 客户端失败: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ok, err := cli.BucketExists(ctx, bucket)
	if err != nil {
		return nil, fmt.Errorf("探测 MinIO 桶 %s 失败: %w", bucket, err)
	}
	if !ok {
		return nil, fmt.Errorf("MinIO 桶 %s 不存在，请先创建", bucket)
	}
	return &MinioStore{cli: cli, bucket: bucket}, nil
}

// Put 上传对象。
func (s *MinioStore) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	_, err := s.cli.PutObject(ctx, s.bucket, key, r, size, minio.PutObjectOptions{
		ContentType: "application/octet-stream",
	})
	if err != nil {
		return fmt.Errorf("上传对象 %s 失败: %w", key, err)
	}
	return nil
}

// Get 下载对象。
func (s *MinioStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	obj, err := s.cli.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	// GetObject 是惰性的：这里 Stat 一次，把「不存在」变成明确的 ErrNotExist，
	// 否则要到第一次 Read 才报错，上层会把 404 当成 500。
	if _, err := obj.Stat(); err != nil {
		_ = obj.Close()
		if isNoSuchKey(err) {
			return nil, ErrNotExist
		}
		return nil, err
	}
	return obj, nil
}

// Delete 删除对象（不存在视为成功）。
func (s *MinioStore) Delete(ctx context.Context, key string) error {
	return s.cli.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{})
}

// Stat 查询对象信息。
func (s *MinioStore) Stat(ctx context.Context, key string) (Info, error) {
	oi, err := s.cli.StatObject(ctx, s.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		if isNoSuchKey(err) {
			return Info{}, ErrNotExist
		}
		return Info{}, err
	}
	return Info{Size: oi.Size, ModTime: oi.LastModified}, nil
}

// Sign 生成预签名直链（TTL 由 MinIO 自身鉴权，无需上层 HMAC）。
func (s *MinioStore) Sign(ctx context.Context, key string, ttl time.Duration) (string, error) {
	u, err := s.cli.PresignedGetObject(ctx, s.bucket, key, ttl, nil)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// isNoSuchKey 判断 MinIO 的「对象不存在」。
func isNoSuchKey(err error) bool {
	resp := minio.ToErrorResponse(err)
	if resp.Code == "NoSuchKey" || resp.Code == "NotFound" {
		return true
	}
	return errors.Is(err, ErrNotExist)
}
