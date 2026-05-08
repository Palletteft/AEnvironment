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
	"envhub/dao"
	"errors"
	"fmt"
	"sort"
	"strings"

	"gorm.io/gorm"

	"envhub/dal/db"
	"envhub/models"
)

const invalidEnvNamePattern = `^[a-z0-9]([a-z0-9-]{0,251}[a-z0-9])?$`

// ErrEnvNotFound indicates that the specified Env was not found
var ErrEnvNotFound = errors.New("env not found")

// MySQLEnvStorage implements EnvStorage interface using MySQL
type MySQLEnvStorage struct{}

var _ EnvStorage = (*MySQLEnvStorage)(nil)

// NewMySQLEnvStorage creates MySQLEnvStorage, uses dal/db MySQL client (initialized by dal.Init)
func NewMySQLEnvStorage() (*MySQLEnvStorage, error) {
	return &MySQLEnvStorage{}, nil
}

// parseKey parses "name-version" key into name and version
func parseKey(key string) (name, version string, err error) {
	idx := strings.LastIndex(key, "-")
	if idx < 0 {
		return "", "", fmt.Errorf("invalid key format: %s", key)
	}
	return key[:idx], key[idx+1:], nil
}

// envToEntity converts models.Env to dal.EnvEnvironment
func envToEntity(key string, env *models.Env, resourceVersion int64) (*dao.EnvEnvironment, error) {
	name, version, err := parseKey(key)
	if err != nil {
		return nil, err
	}

	backend := env.Backend
	if backend == "" {
		backend = "sandbox"
	}
	entity := &dao.EnvEnvironment{
		Name:            name,
		Version:         version,
		Backend:         backend,
		Owner:           env.Owner,
		Status:          models.EnvStatusNameByStatus(env.Status),
		ResourceVersion: resourceVersion,
	}

	if env.Description != "" {
		entity.Description = &env.Description
	}
	if env.CodeURL != "" {
		entity.CodeURL = &env.CodeURL
	}

	// Marshal JSON fields
	if len(env.Tags) > 0 {
		b, err := json.Marshal(env.Tags)
		if err != nil {
			return nil, fmt.Errorf("marshal tags: %w", err)
		}
		entity.Tags = b
	}
	if len(env.Artifacts) > 0 {
		b, err := json.Marshal(env.Artifacts)
		if err != nil {
			return nil, fmt.Errorf("marshal artifacts: %w", err)
		}
		entity.Artifacts = b
	}
	if len(env.BuildConfig) > 0 {
		b, err := json.Marshal(env.BuildConfig)
		if err != nil {
			return nil, fmt.Errorf("marshal build_config: %w", err)
		}
		entity.BuildConfig = b
	}
	if len(env.DeployConfig) > 0 {
		b, err := json.Marshal(env.DeployConfig)
		if err != nil {
			return nil, fmt.Errorf("marshal deploy_config: %w", err)
		}
		entity.DeployConfig = b
	}
	if len(env.Tools) > 0 {
		b, err := json.Marshal(env.Tools)
		if err != nil {
			return nil, fmt.Errorf("marshal tools: %w", err)
		}
		entity.Tools = b
	}

	return entity, nil
}

// entityToEnv converts dal.EnvEnvironment to models.Env
func entityToEnv(entity *dao.EnvEnvironment) (*models.Env, error) {
	key := fmt.Sprintf("%s-%s", entity.Name, entity.Version)
	backend := entity.Backend
	if backend == "" {
		backend = "sandbox"
	}
	env := &models.Env{
		ID:        key,
		Name:      entity.Name,
		Version:   entity.Version,
		Backend:   backend,
		Owner:     entity.Owner,
		Status:    models.EnvStatusByName(entity.Status),
		CreatedAt: entity.CreatedAt,
		UpdatedAt: entity.UpdatedAt,
	}

	if entity.Description != nil {
		env.Description = *entity.Description
	}
	if entity.CodeURL != nil {
		env.CodeURL = *entity.CodeURL
	}

	// Unmarshal JSON fields
	if len(entity.Tags) > 0 {
		if err := json.Unmarshal(entity.Tags, &env.Tags); err != nil {
			return nil, fmt.Errorf("unmarshal tags: %w", err)
		}
	}
	if len(entity.Artifacts) > 0 {
		if err := json.Unmarshal(entity.Artifacts, &env.Artifacts); err != nil {
			return nil, fmt.Errorf("unmarshal artifacts: %w", err)
		}
	}
	if len(entity.BuildConfig) > 0 {
		if err := json.Unmarshal(entity.BuildConfig, &env.BuildConfig); err != nil {
			return nil, fmt.Errorf("unmarshal build_config: %w", err)
		}
	}
	if len(entity.DeployConfig) > 0 {
		if err := json.Unmarshal(entity.DeployConfig, &env.DeployConfig); err != nil {
			return nil, fmt.Errorf("unmarshal deploy_config: %w", err)
		}
	}
	if len(entity.Tools) > 0 {
		if err := json.Unmarshal(entity.Tools, &env.Tools); err != nil {
			return nil, fmt.Errorf("unmarshal tools: %w", err)
		}
	}

	return env, nil
}

// Get gets Env object by key
func (s *MySQLEnvStorage) Get(ctx context.Context, key string) (*models.Env, int64, error) {
	name, version, err := parseKey(key)
	if err != nil {
		return nil, 0, err
	}

	var entity dao.EnvEnvironment
	database := db.Client.GetReadDB(ctx)
	schema := currentEnvTableSchema()
	if err := schema.entityQuery(database).
		Where(fmt.Sprintf("%s = ? AND %s = ?", schema.Name, schema.Version), name, version).
		Take(&entity).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, 0, fmt.Errorf("%w: %s", ErrEnvNotFound, key)
		}
		return nil, 0, fmt.Errorf("failed to get env %s: %w", key, err)
	}

	env, err := entityToEnv(&entity)
	if err != nil {
		return nil, 0, err
	}
	return env, entity.ResourceVersion, nil
}

// Create creates Env object
func (s *MySQLEnvStorage) Create(ctx context.Context, key string, env *models.Env, labels map[string]string) error {
	entity, err := envToEntity(key, env, 1)
	if err != nil {
		return err
	}

	database := db.Client.GetWriteDB(ctx)
	schema := currentEnvTableSchema()
	if err := database.Table("env_environment").Create(schema.entityCreateMap(entity)).Error; err != nil {
		if strings.Contains(err.Error(), "Duplicate entry") || strings.Contains(err.Error(), "uk_name_version") {
			return fmt.Errorf("env %s already exists", key)
		}
		return fmt.Errorf("failed to create env: %w", err)
	}
	return nil
}

// Update updates Env object
func (s *MySQLEnvStorage) Update(ctx context.Context, key string, env *models.Env, resourceVersion int64, labels map[string]string) error {
	name, version, err := parseKey(key)
	if err != nil {
		return err
	}

	entity, err := envToEntity(key, env, resourceVersion+1)
	if err != nil {
		return err
	}

	database := db.Client.GetWriteDB(ctx)
	schema := currentEnvTableSchema()
	result := database.Table("env_environment").
		Where(fmt.Sprintf("%s = ? AND %s = ? AND %s = ?", schema.Name, schema.Version, schema.ResourceVersion), name, version, resourceVersion).
		Updates(schema.entityUpdateMap(entity))
	if result.Error != nil {
		return fmt.Errorf("failed to update env %s: %w", key, result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("resource version mismatch for %s: expect %d", key, resourceVersion)
	}
	return nil
}

// Delete soft-deletes Env object by marking its status as Deleted
func (s *MySQLEnvStorage) Delete(ctx context.Context, key string) error {
	name, version, err := parseKey(key)
	if err != nil {
		return err
	}

	database := db.Client.GetWriteDB(ctx)
	schema := currentEnvTableSchema()
	result := database.Exec(
		fmt.Sprintf(
			"UPDATE env_environment SET %s = ?, %s = %s + 1 WHERE %s = ? AND %s = ?",
			schema.Status,
			schema.ResourceVersion,
			schema.ResourceVersion,
			schema.Name,
			schema.Version,
		),
		models.EnvStatusNameByStatus(models.EnvStatusDeleted),
		name,
		version,
	)
	if result.Error != nil {
		return fmt.Errorf("failed to delete env %s: %w", key, result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("%w: %s", ErrEnvNotFound, key)
	}
	return nil
}

// List lists all Env keys, optional label filtering
func (s *MySQLEnvStorage) List(ctx context.Context, labels map[string]string) ([]string, error) {
	var entities []dao.EnvEnvironment
	// 使用 WriteDB 避免主从延迟导致 List 漏数据
	database := db.Client.GetWriteDB(ctx)
	schema := currentEnvTableSchema()
	query := database.Table("env_environment").
		Select(fmt.Sprintf("%s AS name, %s AS version", schema.Name, schema.Version))
	query = schema.applyNameVersionFilters(query, labels)

	if err := query.Find(&entities).Error; err != nil {
		return nil, fmt.Errorf("failed to list envs: %w", err)
	}

	keys := make([]string, 0, len(entities))
	for _, e := range entities {
		keys = append(keys, fmt.Sprintf("%s-%s", e.Name, e.Version))
	}
	return keys, nil
}

// ListAll 一次查询返回所有环境完整数据，避免 ListEnvs 的 N+1 查询
func (s *MySQLEnvStorage) ListAll(ctx context.Context, labels map[string]string) ([]*models.Env, error) {
	var result []*models.Env
	err := s.ListAllChunked(ctx, labels, 0, func(chunk []*models.Env) error {
		result = append(result, chunk...)
		return nil
	})
	return result, err
}

// ListAllChunked 分批查询，每批最多 batchSize 条，避免全量加载导致 OOM
// batchSize<=0 时按 2000 分批
func (s *MySQLEnvStorage) ListAllChunked(ctx context.Context, labels map[string]string, batchSize int, fn func([]*models.Env) error) error {
	if batchSize <= 0 {
		batchSize = 2000
	}
	database := db.Client.GetWriteDB(ctx)
	schema := currentEnvTableSchema()
	query := schema.entityQuery(database)
	query = schema.applyNameVersionFilters(query, labels)

	offset := 0
	for {
		var entities []dao.EnvEnvironment
		// ORDER BY id 保证分批顺序稳定，避免漏数据或重复
		if err := query.Order("id").Limit(batchSize).Offset(offset).Find(&entities).Error; err != nil {
			return fmt.Errorf("failed to list envs chunk: %w", err)
		}
		if len(entities) == 0 {
			break
		}
		chunk := make([]*models.Env, 0, len(entities))
		for i := range entities {
			env, err := entityToEnv(&entities[i])
			if err != nil {
				continue
			}
			chunk = append(chunk, env)
		}
		if len(chunk) > 0 {
			if err := fn(chunk); err != nil {
				return err
			}
		}
		if len(entities) < batchSize {
			break
		}
		offset += batchSize
	}
	return nil
}

// ListNamesPaginated 游标分页：SELECT DISTINCT name WHERE name > cursor ORDER BY name LIMIT limit+1
func (s *MySQLEnvStorage) ListNamesPaginated(ctx context.Context, labels map[string]string, cursor string, limit int) ([]string, bool, error) {
	database := db.Client.GetWriteDB(ctx)
	schema := currentEnvTableSchema()
	query := database.Table("env_environment").Distinct()
	query = schema.applyNameVersionFilters(query, labels)
	query = schema.applyFrontendVisibleFilter(query)
	if cursor != "" {
		query = query.Where(fmt.Sprintf("%s > ?", schema.Name), cursor)
	}

	var names []string
	if err := query.Order(schema.Name).Limit(limit+1).Pluck(schema.Name, &names).Error; err != nil {
		return nil, false, fmt.Errorf("failed to list names: %w", err)
	}

	hasMore := len(names) > limit
	if hasMore {
		names = names[:limit]
	}
	return names, hasMore, nil
}

// ListByNames 根据 name 列表获取完整 env 数据
func (s *MySQLEnvStorage) ListByNames(ctx context.Context, names []string) ([]*models.Env, error) {
	if len(names) == 0 {
		return nil, nil
	}
	database := db.Client.GetWriteDB(ctx)
	schema := currentEnvTableSchema()
	var entities []dao.EnvEnvironment
	if err := schema.entityQuery(database).
		Where(fmt.Sprintf("%s IN ?", schema.Name), names).
		Find(&entities).Error; err != nil {
		return nil, fmt.Errorf("failed to list envs by names: %w", err)
	}
	result := make([]*models.Env, 0, len(entities))
	for i := range entities {
		env, err := entityToEnv(&entities[i])
		if err != nil {
			continue
		}
		result = append(result, env)
	}
	return result, nil
}

// SearchNamesPaginated 搜索：name LIKE %keyword%，tag 用 JSON_CONTAINS 匹配
func (s *MySQLEnvStorage) SearchNamesPaginated(ctx context.Context, nameKeyword, tag, cursor string, limit int) ([]string, bool, error) {
	database := db.Client.GetWriteDB(ctx)
	schema := currentEnvTableSchema()
	query := database.Table("env_environment").Distinct()
	query = schema.applyFrontendVisibleFilter(query)

	if nameKeyword != "" {
		query = query.Where(fmt.Sprintf("%s LIKE ?", schema.Name), "%"+nameKeyword+"%")
	}
	if tag != "" {
		// tags 为 JSON 数组 ["a","b"]，JSON_QUOTE 自动转义
		query = query.Where(fmt.Sprintf("JSON_CONTAINS(%s, JSON_QUOTE(?), '$')", schema.Tags), tag)
	}
	if cursor != "" {
		query = query.Where(fmt.Sprintf("%s > ?", schema.Name), cursor)
	}

	var names []string
	if err := query.Order(schema.Name).Limit(limit+1).Pluck(schema.Name, &names).Error; err != nil {
		return nil, false, fmt.Errorf("failed to search env names: %w", err)
	}

	hasMore := len(names) > limit
	if hasMore {
		names = names[:limit]
	}
	return names, hasMore, nil
}

// CountDistinctNames 返回满足 labels 条件的不重复 name 总数
func (s *MySQLEnvStorage) CountDistinctNames(ctx context.Context, labels map[string]string) (int64, error) {
	database := db.Client.GetReadDB(ctx)
	schema := currentEnvTableSchema()
	query := database.Table("env_environment")
	query = schema.applyNameVersionFilters(query, labels)
	query = schema.applyFrontendVisibleFilter(query)
	var count int64
	if err := query.Distinct(schema.Name).Count(&count).Error; err != nil {
		return 0, fmt.Errorf("failed to count distinct names: %w", err)
	}
	return count, nil
}

// CountSearchNames 返回满足 nameKeyword/tag 条件的不重复 name 总数
func (s *MySQLEnvStorage) CountSearchNames(ctx context.Context, nameKeyword, tag string) (int64, error) {
	database := db.Client.GetReadDB(ctx)
	schema := currentEnvTableSchema()
	query := database.Table("env_environment")
	query = schema.applyFrontendVisibleFilter(query)
	if nameKeyword != "" {
		query = query.Where(fmt.Sprintf("%s LIKE ?", schema.Name), "%"+nameKeyword+"%")
	}
	if tag != "" {
		query = query.Where(fmt.Sprintf("JSON_CONTAINS(%s, JSON_QUOTE(?), '$')", schema.Tags), tag)
	}
	var count int64
	if err := query.Distinct(schema.Name).Count(&count).Error; err != nil {
		return 0, fmt.Errorf("failed to count search names: %w", err)
	}
	return count, nil
}

// ListVersionsByName returns all version strings for a given environment name
func (s *MySQLEnvStorage) ListVersionsByName(ctx context.Context, name string) ([]string, error) {
	var versions []string
	database := db.Client.GetReadDB(ctx)
	schema := currentEnvTableSchema()
	if err := database.Table("env_environment").
		Where(fmt.Sprintf("%s = ?", schema.Name), name).
		Pluck(schema.Version, &versions).Error; err != nil {
		return nil, fmt.Errorf("failed to list versions for %s: %w", name, err)
	}
	return versions, nil
}

// Watch watches for Env changes (MySQL implementation does not support this yet)
func (s *MySQLEnvStorage) Watch(ctx context.Context, rv int64, key string, labels map[string]string) (WatchClient, error) {
	return nil, fmt.Errorf("mysql env storage does not support watch")
}

// MarkInvalidEnvNamesDeleted finds rows whose names violate the env name rule,
// then marks those rows as Deleted by DB id.
func (s *MySQLEnvStorage) MarkInvalidEnvNamesDeleted(ctx context.Context, dryRun bool, sampleLimit int) (*MarkInvalidEnvNamesDeletedResult, error) {
	if sampleLimit <= 0 {
		sampleLimit = 20
	}
	if sampleLimit > 100 {
		sampleLimit = 100
	}

	database := db.Client.GetWriteDB(ctx)
	schema := currentEnvTableSchema()
	deletedStatus := models.EnvStatusNameByStatus(models.EnvStatusDeleted)
	condition := fmt.Sprintf("%s NOT REGEXP ? AND %s <> ?", schema.Name, schema.Status)
	args := []interface{}{invalidEnvNamePattern, deletedStatus}

	result := &MarkInvalidEnvNamesDeletedResult{
		DryRun: dryRun,
	}

	var records []InvalidEnvNameRecord
	if err := database.Table("env_environment").
		Select(fmt.Sprintf("id, %s AS name, %s AS version, %s AS status", schema.Name, schema.Version, schema.Status)).
		Where(condition, args...).
		Order("id").
		Scan(&records).Error; err != nil {
		return nil, fmt.Errorf("failed to load invalid env rows: %w", err)
	}

	nameSet := make(map[string]struct{}, len(records))
	statusCounts := make(map[string]int64)
	ids := make([]int64, 0, len(records))
	for _, record := range records {
		nameSet[record.Name] = struct{}{}
		statusCounts[record.Status]++
		ids = append(ids, record.ID)
	}

	result.MatchedNames = int64(len(nameSet))
	result.MatchedRows = int64(len(records))

	statuses := make([]string, 0, len(statusCounts))
	for status := range statusCounts {
		statuses = append(statuses, status)
	}
	sort.Strings(statuses)
	result.StatusCounts = make([]EnvStatusCount, 0, len(statuses))
	for _, status := range statuses {
		result.StatusCounts = append(result.StatusCounts, EnvStatusCount{
			Status: status,
			Count:  statusCounts[status],
		})
	}

	if len(records) > sampleLimit {
		result.Samples = records[:sampleLimit]
	} else {
		result.Samples = records
	}

	if dryRun || result.MatchedRows == 0 {
		return result, nil
	}

	if len(ids) == 0 {
		return result, nil
	}

	updateResult := database.Exec(
		fmt.Sprintf(
			"UPDATE env_environment SET %s = ?, %s = %s + 1 WHERE id IN ?",
			schema.Status,
			schema.ResourceVersion,
			schema.ResourceVersion,
		),
		deletedStatus,
		ids,
	)
	if updateResult.Error != nil {
		return nil, fmt.Errorf("failed to mark invalid env rows as deleted: %w", updateResult.Error)
	}
	result.UpdatedRows = updateResult.RowsAffected
	verifyArgs := append([]interface{}{ids}, args...)
	if err := database.Table("env_environment").
		Where(fmt.Sprintf("id IN ? AND %s", condition), verifyArgs...).
		Count(&result.RemainingRows).Error; err != nil {
		return nil, fmt.Errorf("failed to verify invalid env rows deletion: %w", err)
	}
	if result.RemainingRows > 0 {
		return nil, fmt.Errorf("failed to mark %d invalid env rows as deleted", result.RemainingRows)
	}
	return result, nil
}

// ListDistinctTags returns all distinct non-empty tags using a SQL-level JSON expansion.
func (s *MySQLEnvStorage) ListDistinctTags(ctx context.Context) ([]string, error) {
	database := db.Client.GetReadDB(ctx)
	var tags []string
	schema := currentEnvTableSchema()

	query := fmt.Sprintf(`
SELECT DISTINCT jt.tag
FROM env_environment e
JOIN JSON_TABLE(
  e.%s,
  '$[*]' COLUMNS (
    tag VARCHAR(255) PATH '$'
  )
) AS jt
WHERE jt.tag IS NOT NULL AND jt.tag <> ''
  AND e.%s <> ?
ORDER BY jt.tag
`, schema.Tags, schema.Status)

	if err := database.Raw(query, models.EnvStatusNameByStatus(models.EnvStatusDeleted)).Scan(&tags).Error; err != nil {
		return nil, fmt.Errorf("failed to list distinct tags: %w", err)
	}

	return tags, nil
}
