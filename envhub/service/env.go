/*
Copyright 2025.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package service

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/s3"

	"envhub/models"
)

// WatchClient defines the interface for watching changes
// This replaces the metaservice/pkg/message.MessageServer_WatchClient dependency
type WatchClient interface {
	Recv() (interface{}, error)
	Close() error
}

type EnvStatusCount struct {
	Status string `json:"status" gorm:"column:status"`
	Count  int64  `json:"count" gorm:"column:count"`
}

type InvalidEnvNameRecord struct {
	ID      int64  `json:"id" gorm:"column:id"`
	Name    string `json:"name" gorm:"column:name"`
	Version string `json:"version" gorm:"column:version"`
	Status  string `json:"status" gorm:"column:status"`
}

type MarkInvalidEnvNamesDeletedResult struct {
	DryRun        bool                   `json:"dryRun"`
	MatchedNames  int64                  `json:"matchedNames"`
	MatchedRows   int64                  `json:"matchedRows"`
	UpdatedRows   int64                  `json:"updatedRows"`
	RemainingRows int64                  `json:"remainingRows"`
	StatusCounts  []EnvStatusCount       `json:"statusCounts"`
	Samples       []InvalidEnvNameRecord `json:"samples"`
}

// EnvStorage defines storage interface for Env objects
type EnvStorage interface {
	Get(ctx context.Context, key string) (*models.Env, int64, error)
	Create(ctx context.Context, key string, env *models.Env, labels map[string]string) error
	Update(ctx context.Context, key string, env *models.Env, resourceVersion int64, labels map[string]string) error
	// Delete soft-deletes an Env by marking its status as Deleted.
	Delete(ctx context.Context, key string) error
	List(ctx context.Context, labels map[string]string) ([]string, error)
	// ListAll 返回所有环境的完整数据，用于 ListEnvs 接口一次查询避免 N+1
	ListAll(ctx context.Context, labels map[string]string) ([]*models.Env, error)
	// ListAllChunked 分批拉取，每批调用 fn，避免大数据量时内存溢出。batchSize 建议 500-2000
	ListAllChunked(ctx context.Context, labels map[string]string, batchSize int, fn func([]*models.Env) error) error
	// ListNamesPaginated 游标分页：按 name 排序，返回 cursor 之后的 limit+1 个 name，用于判断 hasMore
	ListNamesPaginated(ctx context.Context, labels map[string]string, cursor string, limit int) (names []string, hasMore bool, err error)
	// ListByNames 根据 name 列表获取完整 env 数据（含所有 version）
	ListByNames(ctx context.Context, names []string) ([]*models.Env, error)
	// SearchNamesPaginated 搜索：按 name 模糊匹配、tag 精确匹配，游标分页
	SearchNamesPaginated(ctx context.Context, nameKeyword, tag, cursor string, limit int) (names []string, hasMore bool, err error)
	// CountDistinctNames 返回满足 labels 条件的不重复 name 总数
	CountDistinctNames(ctx context.Context, labels map[string]string) (int64, error)
	// CountSearchNames 返回满足 nameKeyword/tag 条件的不重复 name 总数
	CountSearchNames(ctx context.Context, nameKeyword, tag string) (int64, error)
	// ListVersionsByName 返回指定 name 的所有版本号
	ListVersionsByName(ctx context.Context, name string) ([]string, error)
	Watch(ctx context.Context, rv int64, key string, labels map[string]string) (WatchClient, error)
}

type OssStorage struct {
	client *s3.S3
	config *OssConfig
}

func NewOssStorage(config *OssConfig) (OssService, error) {
	// If OSS is not configured, return nil without error
	if !IsOssConfigured(config) {
		return nil, nil
	}
	client, err := makeS3Client(config)
	if err != nil {
		return nil, err
	}
	return &OssStorage{
		client: client,
		config: config,
	}, nil
}

const presignExpiry = 15 * time.Minute

// PresignEnv generates a presigned URL for environment storage.
// style: "read" for download, anything else for upload.
// file: optional sub-path within the environment directory; if empty, defaults to env+".tar".
func (s *OssStorage) PresignEnv(env string, style string, file ...string) (string, error) {
	if s == nil {
		return "", fmt.Errorf("OSS storage is not configured")
	}

	var objectName string
	if len(file) > 0 && file[0] != "" {
		objectName = s.config.KeyPrefix + "/" + env + "/" + file[0]
	} else {
		objectName = s.config.KeyPrefix + "/" + env + ".tar"
	}

	if style == "read" {
		req, _ := s.client.GetObjectRequest(&s3.GetObjectInput{
			Bucket: aws.String(s.config.Bucket),
			Key:    aws.String(objectName),
		})
		return req.Presign(presignExpiry)
	}

	req, _ := s.client.PutObjectRequest(&s3.PutObjectInput{
		Bucket: aws.String(s.config.Bucket),
		Key:    aws.String(objectName),
	})
	return req.Presign(presignExpiry)
}
