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
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	redis "github.com/go-redis/redis/v8"

	"envhub/models"
)

// ErrEnvNotFound indicates that the specified Env was not found in Redis
var ErrEnvNotFound = errors.New("env not found")

// RedisEnvStorageOptions Redis storage configuration
type RedisEnvStorageOptions struct {
	Addr      string
	Username  string
	Password  string
	DB        int
	KeyPrefix string
}

// RedisEnvStorage implements EnvStorage interface using Redis
type RedisEnvStorage struct {
	client    *redis.Client
	keyPrefix string
	indexKey  string
}

var _ EnvStorage = (*RedisEnvStorage)(nil)

// NewRedisEnvStorage creates RedisEnvStorage
func NewRedisEnvStorage(opts RedisEnvStorageOptions) (*RedisEnvStorage, error) {
	if opts.Addr == "" {
		return nil, fmt.Errorf("redis addr must not be empty")
	}
	if opts.KeyPrefix == "" {
		opts.KeyPrefix = "env"
	}
	client := redis.NewClient(&redis.Options{
		Addr:     opts.Addr,
		Username: opts.Username,
		Password: opts.Password,
		DB:       opts.DB,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := client.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("failed to connect to redis: %w", err)
	}

	return &RedisEnvStorage{
		client:    client,
		keyPrefix: opts.KeyPrefix,
		indexKey:  fmt.Sprintf("%s:index", opts.KeyPrefix),
	}, nil
}

type redisEnvRecord struct {
	Env              *models.Env       `json:"env"`
	Labels           map[string]string `json:"labels"`
	ResourceVersion  int64             `json:"resourceVersion"`
	LastUpdatedEpoch int64             `json:"lastUpdatedEpoch"`
}

func (s *RedisEnvStorage) dataKey(key string) string {
	return fmt.Sprintf("%s:data:%s", s.keyPrefix, key)
}

// Get gets Env object by key
func (s *RedisEnvStorage) Get(ctx context.Context, key string) (*models.Env, int64, error) {
	record, err := s.loadRecord(ctx, key)
	if err != nil {
		return nil, 0, err
	}
	return record.Env, record.ResourceVersion, nil
}

// Create creates Env object
func (s *RedisEnvStorage) Create(ctx context.Context, key string, env *models.Env, labels map[string]string) error {
	record := &redisEnvRecord{
		Env:              env,
		Labels:           copyLabels(labels),
		ResourceVersion:  1,
		LastUpdatedEpoch: time.Now().Unix(),
	}

	payload, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("failed to marshal env record: %w", err)
	}

	redisKey := s.dataKey(key)
	ok, err := s.client.SetNX(ctx, redisKey, payload, 0).Result()
	if err != nil {
		return fmt.Errorf("failed to create env in redis: %w", err)
	}
	if !ok {
		return fmt.Errorf("env %s already exists", key)
	}

	if err := s.client.SAdd(ctx, s.indexKey, key).Err(); err != nil {
		return fmt.Errorf("failed to update redis index: %w", err)
	}
	return nil
}

// Update updates Env object
func (s *RedisEnvStorage) Update(ctx context.Context, key string, env *models.Env, resourceVersion int64, labels map[string]string) error {
	redisKey := s.dataKey(key)
	return s.client.Watch(ctx, func(tx *redis.Tx) error {
		payload, err := tx.Get(ctx, redisKey).Bytes()
		if errors.Is(err, redis.Nil) {
			return fmt.Errorf("%w: %s", ErrEnvNotFound, key)
		}
		if err != nil {
			return fmt.Errorf("failed to read env %s: %w", key, err)
		}

		var record redisEnvRecord
		if err := json.Unmarshal(payload, &record); err != nil {
			return fmt.Errorf("failed to unmarshal env %s: %w", key, err)
		}

		if record.ResourceVersion != resourceVersion {
			return fmt.Errorf("resource version mismatch for %s: expect %d got %d", key, record.ResourceVersion, resourceVersion)
		}

		record.Env = env
		if labels != nil {
			record.Labels = copyLabels(labels)
		}
		record.ResourceVersion++
		record.LastUpdatedEpoch = time.Now().Unix()

		updatedPayload, err := json.Marshal(record)
		if err != nil {
			return fmt.Errorf("failed to marshal updated env %s: %w", key, err)
		}

		_, err = tx.TxPipelined(ctx, func(p redis.Pipeliner) error {
			p.Set(ctx, redisKey, updatedPayload, 0)
			p.SAdd(ctx, s.indexKey, key)
			return nil
		})
		return err
	}, redisKey)
}

// Delete deletes Env object
func (s *RedisEnvStorage) Delete(ctx context.Context, key string) error {
	redisKey := s.dataKey(key)
	pipe := s.client.TxPipeline()
	pipe.Del(ctx, redisKey)
	pipe.SRem(ctx, s.indexKey, key)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("failed to delete env %s: %w", key, err)
	}
	return nil
}

// List lists all Env keys, optional label filtering
func (s *RedisEnvStorage) List(ctx context.Context, labels map[string]string) ([]string, error) {
	keys, err := s.client.SMembers(ctx, s.indexKey).Result()
	if err != nil {
		return nil, fmt.Errorf("failed to list env keys: %w", err)
	}
	if len(labels) == 0 {
		sort.Strings(keys)
		return keys, nil
	}

	var filtered []string
	for _, key := range keys {
		record, err := s.loadRecord(ctx, key)
		if err != nil {
			if errors.Is(err, ErrEnvNotFound) || errors.Is(err, redis.Nil) {
				// Clean dirty data, don't affect request
				_ = s.client.SRem(ctx, s.indexKey, key).Err()
				continue
			}
			return nil, err
		}
		if labelsMatch(labels, record.Labels) {
			filtered = append(filtered, key)
		}
	}
	sort.Strings(filtered)
	return filtered, nil
}

// parseKeyFromRedisKey 从 "name-version" 解析出 name
func parseKeyFromRedisKey(key string) (name, version string, ok bool) {
	idx := strings.LastIndex(key, "-")
	if idx < 0 {
		return "", "", false
	}
	return key[:idx], key[idx+1:], true
}

// ListNamesPaginated 游标分页：从 keys 解析 distinct name，按 name 排序后取 cursor 之后的 limit+1 个
func (s *RedisEnvStorage) ListNamesPaginated(ctx context.Context, labels map[string]string, cursor string, limit int) ([]string, bool, error) {
	keys, err := s.client.SMembers(ctx, s.indexKey).Result()
	if err != nil {
		return nil, false, fmt.Errorf("failed to list env keys: %w", err)
	}
	nameSet := make(map[string]struct{})
	for _, key := range keys {
		name, _, ok := parseKeyFromRedisKey(key)
		if !ok {
			continue
		}
		if len(labels) > 0 {
			record, err := s.loadRecord(ctx, key)
			if err != nil {
				continue
			}
			if !labelsMatch(labels, record.Labels) {
				continue
			}
		}
		nameSet[name] = struct{}{}
	}
	names := make([]string, 0, len(nameSet))
	for n := range nameSet {
		names = append(names, n)
	}
	sort.Strings(names)

	// filter by cursor: names > cursor
	start := len(names)
	if cursor != "" {
		for i, n := range names {
			if n > cursor {
				start = i
				break
			}
		}
	}
	names = names[start:]
	hasMore := len(names) > limit
	if hasMore {
		names = names[:limit]
	}
	return names, hasMore, nil
}

// ListByNames 根据 name 列表获取完整 env 数据
func (s *RedisEnvStorage) ListByNames(ctx context.Context, names []string) ([]*models.Env, error) {
	if len(names) == 0 {
		return nil, nil
	}
	keys, err := s.client.SMembers(ctx, s.indexKey).Result()
	if err != nil {
		return nil, fmt.Errorf("failed to list env keys: %w", err)
	}
	nameSet := make(map[string]struct{})
	for _, n := range names {
		nameSet[n] = struct{}{}
	}
	var matchedKeys []string
	for _, key := range keys {
		name, _, ok := parseKeyFromRedisKey(key)
		if ok {
			if _, exists := nameSet[name]; exists {
				matchedKeys = append(matchedKeys, key)
			}
		}
	}

	if len(matchedKeys) == 0 {
		return nil, nil
	}
	pipe := s.client.Pipeline()
	cmds := make([]*redis.StringCmd, len(matchedKeys))
	for i, key := range matchedKeys {
		cmds[i] = pipe.Get(ctx, s.dataKey(key))
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to batch get envs: %w", err)
	}
	var result []*models.Env
	for _, cmd := range cmds {
		payload, err := cmd.Bytes()
		if errors.Is(err, redis.Nil) {
			continue
		}
		if err != nil {
			continue
		}
		var record redisEnvRecord
		if err := json.Unmarshal(payload, &record); err != nil {
			continue
		}
		result = append(result, record.Env)
	}
	return result, nil
}

// SearchNamesPaginated 搜索：name 模糊匹配、tag 精确匹配
func (s *RedisEnvStorage) SearchNamesPaginated(ctx context.Context, nameKeyword, tag, cursor string, limit int) ([]string, bool, error) {
	keys, err := s.client.SMembers(ctx, s.indexKey).Result()
	if err != nil {
		return nil, false, fmt.Errorf("failed to list env keys: %w", err)
	}
	nameSet := make(map[string]struct{})
	for _, key := range keys {
		name, _, ok := parseKeyFromRedisKey(key)
		if !ok {
			continue
		}
		if nameKeyword != "" && !strings.Contains(name, nameKeyword) {
			continue
		}
		if tag != "" {
			record, err := s.loadRecord(ctx, key)
			if err != nil {
				continue
			}
			if record.Env == nil || !containsTag(record.Env.Tags, tag) {
				continue
			}
		}
		nameSet[name] = struct{}{}
	}
	names := make([]string, 0, len(nameSet))
	for n := range nameSet {
		names = append(names, n)
	}
	sort.Strings(names)

	start := len(names)
	if cursor != "" {
		for i, n := range names {
			if n > cursor {
				start = i
				break
			}
		}
	}
	names = names[start:]
	hasMore := len(names) > limit
	if hasMore {
		names = names[:limit]
	}
	return names, hasMore, nil
}

func containsTag(tags []string, tag string) bool {
	for _, t := range tags {
		if t == tag {
			return true
		}
	}
	return false
}

// ListAllChunked Redis 数据在内存中，一次性 Pipeline 获取后按批调用 fn
func (s *RedisEnvStorage) ListAllChunked(ctx context.Context, labels map[string]string, batchSize int, fn func([]*models.Env) error) error {
	envs, err := s.ListAll(ctx, labels)
	if err != nil {
		return err
	}
	if batchSize <= 0 {
		batchSize = 2000
	}
	for i := 0; i < len(envs); i += batchSize {
		end := i + batchSize
		if end > len(envs) {
			end = len(envs)
		}
		if err := fn(envs[i:end]); err != nil {
			return err
		}
	}
	return nil
}

// ListAll 使用 Pipeline 批量获取所有环境，避免 N+1 查询
func (s *RedisEnvStorage) ListAll(ctx context.Context, labels map[string]string) ([]*models.Env, error) {
	keys, err := s.client.SMembers(ctx, s.indexKey).Result()
	if err != nil {
		return nil, fmt.Errorf("failed to list env keys: %w", err)
	}
	if len(keys) == 0 {
		return nil, nil
	}

	pipe := s.client.Pipeline()
	cmds := make([]*redis.StringCmd, len(keys))
	for i, key := range keys {
		cmds[i] = pipe.Get(ctx, s.dataKey(key))
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to batch get envs: %w", err)
	}

	var result []*models.Env
	for i, cmd := range cmds {
		payload, err := cmd.Bytes()
		if errors.Is(err, redis.Nil) {
			_ = s.client.SRem(ctx, s.indexKey, keys[i]).Err()
			continue
		}
		if err != nil {
			continue
		}
		var record redisEnvRecord
		if err := json.Unmarshal(payload, &record); err != nil {
			continue
		}
		if len(labels) > 0 && !labelsMatch(labels, record.Labels) {
			continue
		}
		result = append(result, record.Env)
	}
	return result, nil
}

// ListVersionsByName returns all version strings for a given environment name
func (s *RedisEnvStorage) ListVersionsByName(ctx context.Context, name string) ([]string, error) {
	keys, err := s.client.SMembers(ctx, s.indexKey).Result()
	if err != nil {
		return nil, fmt.Errorf("failed to list env keys: %w", err)
	}
	var versions []string
	for _, key := range keys {
		n, v, ok := parseKeyFromRedisKey(key)
		if ok && n == name {
			versions = append(versions, v)
		}
	}
	return versions, nil
}

// Watch watches for Env changes (Redis implementation does not support this yet)
func (s *RedisEnvStorage) Watch(ctx context.Context, rv int64, key string, labels map[string]string) (WatchClient, error) {
	return nil, fmt.Errorf("redis env storage does not support watch")
}

func (s *RedisEnvStorage) loadRecord(ctx context.Context, key string) (*redisEnvRecord, error) {
	payload, err := s.client.Get(ctx, s.dataKey(key)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, fmt.Errorf("%w: %s", ErrEnvNotFound, key)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to load env %s: %w", key, err)
	}
	var record redisEnvRecord
	if err := json.Unmarshal(payload, &record); err != nil {
		return nil, fmt.Errorf("failed to decode env %s: %w", key, err)
	}
	return &record, nil
}

func copyLabels(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func labelsMatch(expected, actual map[string]string) bool {
	if len(expected) == 0 {
		return true
	}
	if len(actual) == 0 {
		return false
	}
	for k, v := range expected {
		if actual[k] != v {
			return false
		}
	}
	return true
}
