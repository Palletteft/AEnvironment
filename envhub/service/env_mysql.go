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
	"strings"

	"gorm.io/gorm"

	"envhub/dal/db"
	"envhub/models"
)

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

	entity := &dao.EnvEnvironment{
		Name:            name,
		Version:         version,
		DeployType:      env.DeployType,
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
	if len(env.TestConfig) > 0 {
		b, err := json.Marshal(env.TestConfig)
		if err != nil {
			return nil, fmt.Errorf("marshal test_config: %w", err)
		}
		entity.TestConfig = b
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
	env := &models.Env{
		ID:         key,
		Name:       entity.Name,
		Version:    entity.Version,
		DeployType: entity.DeployType,
		Owner:      entity.Owner,
		Status:     models.EnvStatusByName(entity.Status),
		CreatedAt:  entity.CreatedAt,
		UpdatedAt:  entity.UpdatedAt,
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
	if len(entity.TestConfig) > 0 {
		if err := json.Unmarshal(entity.TestConfig, &env.TestConfig); err != nil {
			return nil, fmt.Errorf("unmarshal test_config: %w", err)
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
	if err := database.Where("name = ? AND version = ?", name, version).First(&entity).Error; err != nil {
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
	if err := database.Create(entity).Error; err != nil {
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
	result := database.Model(&dao.EnvEnvironment{}).
		Where("name = ? AND version = ? AND resource_version = ?", name, version, resourceVersion).
		Updates(map[string]interface{}{
			"deploy_type":      entity.DeployType,
			"owner":            entity.Owner,
			"description":      entity.Description,
			"code_url":         entity.CodeURL,
			"tags":             entity.Tags,
			"artifacts":        entity.Artifacts,
			"build_config":     entity.BuildConfig,
			"test_config":      entity.TestConfig,
			"deploy_config":    entity.DeployConfig,
			"tools":            entity.Tools,
			"status":           entity.Status,
			"resource_version": entity.ResourceVersion,
		})

	if result.Error != nil {
		return fmt.Errorf("failed to update env %s: %w", key, result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("resource version mismatch for %s: expect %d", key, resourceVersion)
	}
	return nil
}

// Delete deletes Env object
func (s *MySQLEnvStorage) Delete(ctx context.Context, key string) error {
	name, version, err := parseKey(key)
	if err != nil {
		return err
	}

	database := db.Client.GetWriteDB(ctx)
	result := database.Where("name = ? AND version = ?", name, version).Delete(&dao.EnvEnvironment{})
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
	query := database.Model(&dao.EnvEnvironment{}).Select("name", "version")

	// Apply label filters (name, version from labels)
	if name, ok := labels["name"]; ok && name != "" {
		query = query.Where("name = ?", name)
	}
	if version, ok := labels["version"]; ok && version != "" {
		query = query.Where("version = ?", version)
	}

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
	var entities []dao.EnvEnvironment
	database := db.Client.GetWriteDB(ctx)
	query := database.Model(&dao.EnvEnvironment{})

	if name, ok := labels["name"]; ok && name != "" {
		query = query.Where("name = ?", name)
	}
	if version, ok := labels["version"]; ok && version != "" {
		query = query.Where("version = ?", version)
	}

	if err := query.Find(&entities).Error; err != nil {
		return nil, fmt.Errorf("failed to list all envs: %w", err)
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

// Watch watches for Env changes (MySQL implementation does not support this yet)
func (s *MySQLEnvStorage) Watch(ctx context.Context, rv int64, key string, labels map[string]string) (WatchClient, error) {
	return nil, fmt.Errorf("mysql env storage does not support watch")
}
