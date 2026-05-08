package service

import (
	"envhub/dao"
	"envhub/models"
	"envhub/utils/common"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

type envTableSchema struct {
	Name            string
	Version         string
	Backend         string
	Owner           string
	Description     string
	CodeURL         string
	Tags            string
	Artifacts       string
	BuildConfig     string
	DeployConfig    string
	Tools           string
	Status          string
	ResourceVersion string
	CreatedAt       string
	UpdatedAt       string
	nullableText    bool
}

var legacyEnvTableSchema = envTableSchema{
	Name:            "name",
	Version:         "version",
	Backend:         "backend",
	Owner:           "owner",
	Description:     "description",
	CodeURL:         "code_url",
	Tags:            "tags",
	Artifacts:       "artifacts",
	BuildConfig:     "build_config",
	DeployConfig:    "deploy_config",
	Tools:           "tools",
	Status:          "status",
	ResourceVersion: "resource_version",
	CreatedAt:       "created_at",
	UpdatedAt:       "updated_at",
	nullableText:    true,
}

var liveEnvTableSchema = envTableSchema{
	Name:            "env_name",
	Version:         "env_version",
	Backend:         "backend_type",
	Owner:           "env_owner",
	Description:     "env_desc",
	CodeURL:         "repo_url",
	Tags:            "tags",
	Artifacts:       "artifacts",
	BuildConfig:     "build_config",
	DeployConfig:    "deploy_config",
	Tools:           "tool_defs",
	Status:          "env_state",
	ResourceVersion: "resource_version",
	CreatedAt:       "created_at",
	UpdatedAt:       "updated_at",
	nullableText:    false,
}

func currentEnvTableSchema() envTableSchema {
	if common.IsInLive() {
		return liveEnvTableSchema
	}
	return legacyEnvTableSchema
}

func (s envTableSchema) selectEntityColumns() string {
	return strings.Join([]string{
		"id",
		fmt.Sprintf("%s AS name", s.Name),
		fmt.Sprintf("%s AS version", s.Version),
		fmt.Sprintf("%s AS backend", s.Backend),
		fmt.Sprintf("%s AS owner", s.Owner),
		fmt.Sprintf("%s AS description", s.Description),
		fmt.Sprintf("%s AS code_url", s.CodeURL),
		fmt.Sprintf("%s AS tags", s.Tags),
		fmt.Sprintf("%s AS artifacts", s.Artifacts),
		fmt.Sprintf("%s AS build_config", s.BuildConfig),
		fmt.Sprintf("%s AS deploy_config", s.DeployConfig),
		fmt.Sprintf("%s AS tools", s.Tools),
		fmt.Sprintf("%s AS status", s.Status),
		fmt.Sprintf("%s AS resource_version", s.ResourceVersion),
		fmt.Sprintf("%s AS created_at", s.CreatedAt),
		fmt.Sprintf("%s AS updated_at", s.UpdatedAt),
	}, ", ")
}

func (s envTableSchema) entityQuery(database *gorm.DB) *gorm.DB {
	return database.Table("env_environment").Select(s.selectEntityColumns())
}

func (s envTableSchema) applyNameVersionFilters(query *gorm.DB, labels map[string]string) *gorm.DB {
	if name, ok := labels["name"]; ok && name != "" {
		query = query.Where(fmt.Sprintf("%s = ?", s.Name), name)
	}
	if version, ok := labels["version"]; ok && version != "" {
		query = query.Where(fmt.Sprintf("%s = ?", s.Version), version)
	}
	return query
}

func (s envTableSchema) applyFrontendVisibleFilter(query *gorm.DB) *gorm.DB {
	return query.Where(fmt.Sprintf("%s <> ?", s.Status), models.EnvStatusNameByStatus(models.EnvStatusDeleted))
}

func (s envTableSchema) nullableStringValue(value *string) interface{} {
	if value == nil {
		if s.nullableText {
			return nil
		}
		return ""
	}
	return *value
}

func (s envTableSchema) entityCreateMap(entity *dao.EnvEnvironment) map[string]interface{} {
	return map[string]interface{}{
		s.Name:            entity.Name,
		s.Version:         entity.Version,
		s.Backend:         entity.Backend,
		s.Owner:           entity.Owner,
		s.Description:     s.nullableStringValue(entity.Description),
		s.CodeURL:         s.nullableStringValue(entity.CodeURL),
		s.Tags:            entity.Tags,
		s.Artifacts:       entity.Artifacts,
		s.BuildConfig:     entity.BuildConfig,
		s.DeployConfig:    entity.DeployConfig,
		s.Tools:           entity.Tools,
		s.Status:          entity.Status,
		s.ResourceVersion: entity.ResourceVersion,
	}
}

func (s envTableSchema) entityUpdateMap(entity *dao.EnvEnvironment) map[string]interface{} {
	return map[string]interface{}{
		s.Backend:         entity.Backend,
		s.Owner:           entity.Owner,
		s.Description:     s.nullableStringValue(entity.Description),
		s.CodeURL:         s.nullableStringValue(entity.CodeURL),
		s.Tags:            entity.Tags,
		s.Artifacts:       entity.Artifacts,
		s.BuildConfig:     entity.BuildConfig,
		s.DeployConfig:    entity.DeployConfig,
		s.Tools:           entity.Tools,
		s.Status:          entity.Status,
		s.ResourceVersion: entity.ResourceVersion,
	}
}
