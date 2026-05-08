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

package controller

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mark3labs/mcp-go/mcp"

	"envhub/config"
	"envhub/models"
	"envhub/service"
)

type EnvController struct {
	storage      service.EnvStorage
	ossStorage   service.OssService
	ciTrigger    service.CITrigger
	toolsTrigger service.ToolsDiscoveryTrigger
}

type distinctTagLister interface {
	ListDistinctTags(ctx context.Context) ([]string, error)
}

type invalidEnvNameDeleter interface {
	MarkInvalidEnvNamesDeleted(ctx context.Context, dryRun bool, sampleLimit int) (*service.MarkInvalidEnvNamesDeletedResult, error)
}

func NewEnvController(storage service.EnvStorage, ossStorage service.OssService, ciTrigger service.CITrigger, toolsTrigger service.ToolsDiscoveryTrigger) *EnvController {
	return &EnvController{
		storage:      storage,
		ossStorage:   ossStorage,
		ciTrigger:    ciTrigger,
		toolsTrigger: toolsTrigger,
	}
}

// EnvExistsResponse environment existence check response
type EnvExistsResponse struct {
	Exists bool             `json:"exists"`
	Status models.EnvStatus `json:"status,omitempty"`
}

// RegisterEnvRoutes registers routes
func (ctrl *EnvController) RegisterEnvRoutes(r *gin.Engine) {
	// Get environment list - 服务端：返回全部，无分页
	r.GET("/env", ctrl.ListEnvs)

	// Get environment list with pagination - 前端：游标分页
	r.GET("/env/list", ctrl.ListEnvsPaged)

	// Search environments - 前端：按 name、tag 搜索，游标分页
	r.GET("/env/search", ctrl.SearchEnvs)

	// Query-based env detail lookup for names that contain reserved URL path characters.
	r.GET("/env-detail", ctrl.GetEnvDetailCompat)

	// Get all distinct tags - 前端：标签筛选
	r.GET("/env/tags", ctrl.ListEnvTags)

	// Admin backfill endpoint: mark legacy invalid env names as Deleted.
	r.POST("/admin/env/mark-invalid-names-deleted", ctrl.MarkInvalidEnvNamesDeleted)

	// Create environment
	r.POST("/env", ctrl.CreateEnv)

	// Pipeline code browser is public, mirroring the dataset code browser UX.
	r.GET("/pipeline/tree", ctrl.GetPipelineTree)
	r.GET("/pipeline/file", ctrl.GetPipelineFile)

	envGroup := r.Group("/env")
	{
		// Get environment latest version (no version in path)
		envGroup.GET("/:name", ctrl.GetEnvLatest)

		// Check if env name exists (any version)
		envGroup.GET("/:name/exists", ctrl.EnvNameExists)

		// Check if EnvName exists
		envGroup.GET("/:name/:version/exists", ctrl.EnvExists)

		// Update environment
		envGroup.PUT("/:envName/:version", ctrl.UpdateEnv)

		// Get environment status
		envGroup.GET("/:name/:version/status", ctrl.GetEnvStatus)

		// Release environment
		envGroup.POST("/:name/:version/release", ctrl.ReleaseEnv)

		// Get environment by version
		envGroup.GET("/:name/:version", ctrl.GetEnvByVersion)

		// Generate environment storage URL signature
		envGroup.POST("/:name/:version/sign", ctrl.PresignEnv)

		envGroup.POST("/:name/:version/aci_trigger", ctrl.AciCallback)
	}
}

// EnvExists checks if EnvName exists
// GET /env/{name}/{version}/exists
func (ctrl *EnvController) EnvExists(c *gin.Context) {
	name := c.Param("name")
	version := c.Param("version")

	key := fmt.Sprintf("%s-%s", name, version)

	env, _, err := ctrl.storage.Get(c.Request.Context(), key)
	if err != nil {
		// If it's a not found error, return not exists
		if strings.Contains(err.Error(), "not found") || strings.Contains(err.Error(), "not exist") {
			models.JSONSuccess(c, EnvExistsResponse{
				Exists: false,
			})
			return
		}
		models.JSONErrorWithMessage(c, http.StatusInternalServerError, err.Error())
		return
	}

	models.JSONSuccess(c, EnvExistsResponse{
		Exists: true,
		Status: env.Status,
	})
}

// EnvNameExists checks if any version of the given env name exists.
// GET /env/{name}/exists
func (ctrl *EnvController) EnvNameExists(c *gin.Context) {
	name := c.Param("name")

	versions, err := ctrl.storage.ListVersionsByName(c.Request.Context(), name)
	if err != nil || len(versions) == 0 {
		models.JSONSuccess(c, EnvExistsResponse{Exists: false})
		return
	}
	models.JSONSuccess(c, EnvExistsResponse{Exists: true})
}

// CreateEnv creates environment
// POST /env/
func (ctrl *EnvController) CreateEnv(c *gin.Context) {
	var req struct {
		Name         string                 `json:"name"`
		Version      string                 `json:"version"`
		Description  string                 `json:"description"`
		Tags         []string               `json:"tags"`
		BuildConfig  map[string]interface{} `json:"buildConfig"`
		DeployConfig map[string]interface{} `json:"deployConfig"`
		Artifacts    []models.Artifact      `json:"artifacts"`
		Status       string                 `json:"status"`
		CodeUrl      string                 `json:"codeUrl"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		models.JSONErrorWithMessage(c, http.StatusBadRequest, "Invalid request format: "+err.Error())
		return
	}

	req.Name = strings.TrimSpace(req.Name)
	req.Version = strings.TrimSpace(req.Version)

	if req.Name == "" {
		models.JSONErrorWithMessage(c, http.StatusBadRequest, "Missing required parameter: name")
		return
	}
	if req.Version == "" {
		models.JSONErrorWithMessage(c, http.StatusBadRequest, "Missing required parameter: version")
		return
	}
	if err := service.ValidateEnvName(req.Name); err != nil {
		models.JSONErrorWithMessage(c, http.StatusBadRequest, "Invalid environment name: "+err.Error())
		return
	}

	// Check if environment with same version already exists
	key := fmt.Sprintf("%s-%s", req.Name, req.Version)
	_, _, err := ctrl.storage.Get(c.Request.Context(), key)
	if err == nil {
		models.JSONErrorWithMessage(c, http.StatusConflict, "Environment with same name and version already exists")
		return
	}

	// Parse status
	status := models.EnvStatusByName(req.Status)

	// Create environment object
	env := models.NewEnv(key, req.Name, req.Description, req.Version, req.CodeUrl)
	if req.DeployConfig != nil {
		if b, ok := req.DeployConfig["backend"].(string); ok && b != "" {
			env.Backend = b
		}
	}

	env.Tags = req.Tags
	env.BuildConfig = req.BuildConfig
	env.DeployConfig = req.DeployConfig
	env.Status = status
	env.CodeURL = req.CodeUrl
	env.Artifacts = req.Artifacts
	if owner := usernameFromRequest(c); owner != "" {
		env.Owner = owner
	}

	// Set labels
	labels := map[string]string{
		"name":    req.Name,
		"version": req.Version,
	}

	// Store to database
	if err := ctrl.storage.Create(c.Request.Context(), key, env, labels); err != nil {
		models.JSONErrorWithMessage(c, http.StatusInternalServerError, err.Error())
		return
	}

	// aci hook image build
	if ctrl.ciTrigger != nil {
		go ctrl.ciTrigger.Trigger(env)
	}

	// if image is already present in artifacts, trigger tools discovery directly
	if ctrl.toolsTrigger != nil && env.GetImage() != "" {
		go ctrl.toolsTrigger.Trigger(env)
	}

	models.JSONSuccess(c, true)
}

// UpdateEnv updates environment
// PUT /env/{envName}/{version}
func (ctrl *EnvController) UpdateEnv(c *gin.Context) {
	name := c.Param("envName")
	version := c.Param("version")

	key := fmt.Sprintf("%s-%s", name, version)

	// Check if environment exists
	env, resourceVersion, err := ctrl.storage.Get(c.Request.Context(), key)
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusNotFound, "Environment not found")
		return
	}
	wasReleased := env.Status == models.EnvStatusReleased

	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusBadRequest, "Failed to read request body")
		return
	}
	c.Request.Body = io.NopCloser(bytes.NewBuffer(body))

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		models.JSONErrorWithMessage(c, http.StatusBadRequest, "Invalid request format: "+err.Error())
		return
	}

	releasedToolsStatusOnly := false
	if wasReleased {
		if err := validateReleasedEnvUpdateKeys(raw); err != nil {
			models.JSONErrorWithMessage(c, http.StatusForbidden, "Cannot update released environment: "+err.Error())
			return
		}
		releasedToolsStatusOnly = true
	}

	var req struct {
		Name         string                 `json:"name"`
		Version      string                 `json:"version"`
		Description  *string                `json:"description"`
		Tags         []string               `json:"tags"`
		BuildConfig  map[string]interface{} `json:"buildConfig"`
		DeployConfig map[string]interface{} `json:"deployConfig"`
		Artifacts    []models.Artifact      `json:"artifacts"`
		Status       string                 `json:"status"`
		CodeUrl      string                 `json:"codeUrl"`
		Tools        []mcp.Tool             `json:"tools"`
	}

	if err := json.Unmarshal(body, &req); err != nil {
		models.JSONErrorWithMessage(c, http.StatusBadRequest, "Invalid request format: "+err.Error())
		return
	}

	oldImage := env.GetImage()

	// 仅当请求体包含 description 字段时更新，避免 tools/status 等部分 PUT（如 api-service UpdateEnvTools）清空描述
	if req.Description != nil {
		env.Description = *req.Description
	}

	if req.DeployConfig != nil {
		if b, ok := req.DeployConfig["backend"].(string); ok && b != "" {
			env.Backend = b
		}
	}
	if req.Tags != nil {
		env.Tags = req.Tags
	}
	if req.Artifacts != nil {
		env.Artifacts = req.Artifacts
	}
	if req.BuildConfig != nil {
		env.BuildConfig = req.BuildConfig
	}
	if req.DeployConfig != nil {
		env.DeployConfig = req.DeployConfig
	}
	if req.CodeUrl != "" {
		env.CodeURL = req.CodeUrl
	}
	// 已 Released 时忽略 api-service 回写的 Creating/Ready 等状态，但允许显式软删除。
	if req.Status != "" {
		nextStatus := models.EnvStatusByName(req.Status)
		if !wasReleased || nextStatus == models.EnvStatusDeleted {
			env.Status = nextStatus
		}
	}
	if req.Tools != nil {
		env.Tools = req.Tools
	}
	if owner := usernameFromRequest(c); owner != "" {
		env.Owner = owner
	}
	env.UpdatedAt = time.Now()

	// 使用路径参数，避免部分更新请求中 name/version 未传导致 labels 为空
	labels := map[string]string{
		"name":    name,
		"version": version,
	}

	// Update to database
	if err := ctrl.storage.Update(c.Request.Context(), key, env, resourceVersion, labels); err != nil {
		models.JSONErrorWithMessage(c, http.StatusInternalServerError, err.Error())
		return
	}

	// Released 下仅允许 api-service 回写 tools/status，避免再次触发构建或 tools 发现
	if !releasedToolsStatusOnly {
		// Code changes trigger image build
		if ctrl.ciTrigger != nil {
			go ctrl.ciTrigger.Trigger(env)
		}

		// Trigger tools discovery when image changes
		newImage := env.GetImage()
		if ctrl.toolsTrigger != nil && newImage != "" && newImage != oldImage {
			go ctrl.toolsTrigger.Trigger(env)
		}
	}

	models.JSONSuccess(c, true)
}

// validateReleasedEnvUpdateKeys 限制 Released 环境仅允许顶层字段 tools、status（供 api-service 等回写）。
func validateReleasedEnvUpdateKeys(raw map[string]json.RawMessage) error {
	if len(raw) == 0 {
		return fmt.Errorf("empty object")
	}
	for k := range raw {
		if k != "tools" && k != "status" {
			return fmt.Errorf("field %q is not allowed", k)
		}
	}
	return nil
}

type markInvalidEnvNamesDeletedRequest struct {
	DryRun      *bool `json:"dryRun"`
	SampleLimit int   `json:"sampleLimit"`
}

// MarkInvalidEnvNamesDeleted marks env rows with invalid names as Deleted.
// POST /admin/env/mark-invalid-names-deleted
func (ctrl *EnvController) MarkInvalidEnvNamesDeleted(c *gin.Context) {
	if !validateAdminKey(c) {
		return
	}

	deleter, ok := ctrl.storage.(invalidEnvNameDeleter)
	if !ok {
		models.JSONErrorWithMessage(c, http.StatusNotImplemented, "storage backend does not support this admin operation")
		return
	}

	req := markInvalidEnvNamesDeletedRequest{
		SampleLimit: 20,
	}
	if c.Request.Body != nil {
		if err := c.ShouldBindJSON(&req); err != nil && err != io.EOF {
			models.JSONErrorWithMessage(c, http.StatusBadRequest, "Invalid request format: "+err.Error())
			return
		}
	}

	dryRun := true
	if req.DryRun != nil {
		dryRun = *req.DryRun
	}

	result, err := deleter.MarkInvalidEnvNamesDeleted(c.Request.Context(), dryRun, req.SampleLimit)
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusInternalServerError, err.Error())
		return
	}
	models.JSONSuccess(c, result)
}

func validateAdminKey(c *gin.Context) bool {
	expected := strings.TrimSpace(os.Getenv("AENV_ADMIN_API_KEY"))
	if expected == "" && config.AppCf != nil {
		expected = strings.TrimSpace(config.AppCf.AEnvConfig.AdminAPIKey)
	}
	if expected == "" {
		models.JSONErrorWithMessage(c, http.StatusServiceUnavailable, "admin API key is not configured")
		return false
	}

	actual := strings.TrimSpace(c.GetHeader("X-Admin-Key"))
	if actual == "" || subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) != 1 {
		models.JSONErrorWithMessage(c, http.StatusUnauthorized, "invalid admin key")
		return false
	}
	return true
}

// GetEnvStatus gets environment status
// GET /env/{name}/{version}/status
func (ctrl *EnvController) GetEnvStatus(c *gin.Context) {
	name := c.Param("name")
	version := c.Param("version")

	key := fmt.Sprintf("%s-%s", name, version)

	env, _, err := ctrl.storage.Get(c.Request.Context(), key)
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusNotFound, "Environment not found")
		return
	}

	models.JSONSuccess(c, map[string]string{
		"status": models.EnvStatusNameByStatus(env.Status),
	})
}

// ReleaseEnv releases environment
// POST /env/{name}/{version}/release
func (ctrl *EnvController) ReleaseEnv(c *gin.Context) {
	name := c.Param("name")
	version := c.Param("version")

	key := fmt.Sprintf("%s-%s", name, version)

	// Get current environment
	env, resourceVersion, err := ctrl.storage.Get(c.Request.Context(), key)
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusNotFound, "Environment not found")
		return
	}

	// Check if already in released status
	if env.Status == models.EnvStatusReleased {
		models.JSONErrorWithMessage(c, http.StatusForbidden, "Environment already released")
		return
	}

	// Update status to released
	env.Status = models.EnvStatusReleased
	env.UpdatedAt = time.Now()

	// Update labels
	labels := map[string]string{
		"name":    name,
		"version": version,
	}

	// Update to database
	if err := ctrl.storage.Update(c.Request.Context(), key, env, resourceVersion, labels); err != nil {
		models.JSONErrorWithMessage(c, http.StatusInternalServerError, err.Error())
		return
	}

	models.JSONSuccess(c, true)
}

// GetEnvLatest returns the latest version of an environment along with all available versions.
// GET /env/{name}
func (ctrl *EnvController) GetEnvLatest(c *gin.Context) {
	name := c.Param("name")
	resp, err := ctrl.lookupEnvWithVersions(c.Request.Context(), name, "")
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusNotFound, "Environment not found")
		return
	}
	models.JSONSuccess(c, resp)
}

// GetEnvByVersion gets environment by version.
// GET /env/{name}/{version}
// The response includes a "versions" array listing all available versions.
func (ctrl *EnvController) GetEnvByVersion(c *gin.Context) {
	name := c.Param("name")
	version := c.Param("version")
	resp, err := ctrl.lookupEnvWithVersions(c.Request.Context(), name, version)
	if err == errEnvLookupNotFound {
		models.JSONErrorWithMessage(c, http.StatusNotFound, "Environment not found")
		return
	}
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusNotFound, "Environment version not found")
		return
	}
	models.JSONSuccess(c, resp)
}

// GetEnvDetailCompat gets environment details using query parameters instead of path parameters.
// GET /env-detail?name=...&version=...
func (ctrl *EnvController) GetEnvDetailCompat(c *gin.Context) {
	name := strings.TrimSpace(c.Query("name"))
	version := strings.TrimSpace(c.Query("version"))
	if name == "" {
		models.JSONErrorWithMessage(c, http.StatusBadRequest, "Missing required query parameter: name")
		return
	}

	resp, err := ctrl.lookupEnvWithVersions(c.Request.Context(), name, version)
	if err == errEnvLookupNotFound {
		models.JSONErrorWithMessage(c, http.StatusNotFound, "Environment not found")
		return
	}
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusNotFound, "Environment version not found")
		return
	}
	models.JSONSuccess(c, resp)
}

// EnvWithVersions 环境详情 + 该环境所有版本号列表
type EnvWithVersions struct {
	*models.Env
	Versions []string `json:"versions"` // 该环境的所有版本号
}

var errEnvLookupNotFound = fmt.Errorf("environment not found")

func (ctrl *EnvController) lookupEnvWithVersions(ctx context.Context, name, version string) (*EnvWithVersions, error) {
	versions, err := ctrl.storage.ListVersionsByName(ctx, name)
	if err != nil || len(versions) == 0 {
		return nil, errEnvLookupNotFound
	}
	sortVersions(versions)

	targetVersion := strings.TrimSpace(version)
	if strings.EqualFold(targetVersion, "latest") {
		targetVersion = ""
	}
	if targetVersion == "" {
		targetVersion = versions[0]
	}

	key := fmt.Sprintf("%s-%s", name, targetVersion)
	env, _, err := ctrl.storage.Get(ctx, key)
	if err != nil {
		return nil, err
	}

	return &EnvWithVersions{
		Env:      env,
		Versions: versions,
	}, nil
}

func sortVersions(v []string) {
	sort.Slice(v, func(i, j int) bool {
		return compareVersion(v[i], v[j]) > 0
	})
}

const (
	defaultPageSize = 10
	maxPageSize     = 100
)

// ListEnvs 服务端接口：返回全部环境，无分页，按 name 分组，带 versions 列表
// GET /env - 供服务端调用，还原最初版本
func (ctrl *EnvController) ListEnvs(c *gin.Context) {
	envs, err := ctrl.storage.ListAll(c.Request.Context(), nil)
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusInternalServerError, err.Error())
		return
	}

	// 按 name 分组
	byName := make(map[string][]*models.Env)
	for _, env := range envs {
		byName[env.Name] = append(byName[env.Name], env)
	}

	var result []*EnvWithVersions
	for _, group := range byName {
		if item := ctrl.buildEnvWithVersionsItem(group); item != nil {
			result = append(result, item)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Name < result[j].Name
	})

	models.JSONSuccess(c, result)
}

// ListEnvsPaged 前端接口：游标分页
// GET /env/list?cursor=&pageSize=10 - 供前端调用
func (ctrl *EnvController) ListEnvsPaged(c *gin.Context) {
	cursor := c.Query("cursor")
	pageSize := parsePageSize(c)

	total, err := ctrl.storage.CountDistinctNames(c.Request.Context(), nil)
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusInternalServerError, err.Error())
		return
	}

	names, hasMore, err := ctrl.storage.ListNamesPaginated(c.Request.Context(), nil, cursor, pageSize)
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusInternalServerError, err.Error())
		return
	}
	if len(names) == 0 {
		models.JSONCursorPage(c, []*EnvWithVersions{}, "", false, pageSize, total)
		return
	}

	envs, err := ctrl.storage.ListByNames(c.Request.Context(), names)
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusInternalServerError, err.Error())
		return
	}

	byName := make(map[string][]*models.Env)
	for _, env := range envs {
		if isSoftDeletedEnv(env) {
			continue
		}
		byName[env.Name] = append(byName[env.Name], env)
	}

	var items []*EnvWithVersions
	for _, name := range names {
		group := byName[name]
		if len(group) == 0 {
			continue
		}
		item := ctrl.buildEnvWithVersionsItem(group)
		if item != nil {
			items = append(items, item)
		}
	}

	nextCursor := ""
	if hasMore && len(items) > 0 {
		nextCursor = items[len(items)-1].Name
	}

	models.JSONCursorPage(c, items, nextCursor, hasMore, pageSize, total)
}

// SearchEnvs 前端搜索接口：按 name、tag 搜索，游标分页
// GET /env/search?name=xxx&tag=yyy&cursor=&pageSize=10
func (ctrl *EnvController) SearchEnvs(c *gin.Context) {
	nameKeyword := strings.TrimSpace(c.Query("name"))
	tag := strings.TrimSpace(c.Query("tag"))
	cursor := c.Query("cursor")
	pageSize := parsePageSize(c)

	total, err := ctrl.storage.CountSearchNames(c.Request.Context(), nameKeyword, tag)
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusInternalServerError, err.Error())
		return
	}

	names, hasMore, err := ctrl.storage.SearchNamesPaginated(c.Request.Context(), nameKeyword, tag, cursor, pageSize)
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusInternalServerError, err.Error())
		return
	}
	if len(names) == 0 {
		models.JSONCursorPage(c, []*EnvWithVersions{}, "", false, pageSize, total)
		return
	}

	envs, err := ctrl.storage.ListByNames(c.Request.Context(), names)
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusInternalServerError, err.Error())
		return
	}

	byName := make(map[string][]*models.Env)
	for _, env := range envs {
		if isSoftDeletedEnv(env) {
			continue
		}
		byName[env.Name] = append(byName[env.Name], env)
	}

	var items []*EnvWithVersions
	for _, name := range names {
		group := byName[name]
		if len(group) == 0 {
			continue
		}
		item := ctrl.buildEnvWithVersionsItem(group)
		if item != nil {
			items = append(items, item)
		}
	}

	nextCursor := ""
	if hasMore && len(items) > 0 {
		nextCursor = items[len(items)-1].Name
	}

	models.JSONCursorPage(c, items, nextCursor, hasMore, pageSize, total)
}

// buildEnvWithVersionsItem 从单个 name 的 env 列表构建 EnvWithVersions
func (ctrl *EnvController) buildEnvWithVersionsItem(group []*models.Env) *EnvWithVersions {
	if len(group) == 0 {
		return nil
	}
	var latestEnv *models.Env
	versionSet := make(map[string]struct{})
	for _, env := range group {
		versionSet[env.Version] = struct{}{}
		if latestEnv == nil || compareVersion(env.Version, latestEnv.Version) > 0 {
			latestEnv = env
		}
	}
	if latestEnv == nil {
		return nil
	}
	versions := make([]string, 0, len(versionSet))
	for v := range versionSet {
		versions = append(versions, v)
	}
	sortVersions(versions)
	return &EnvWithVersions{
		Env:      latestEnv,
		Versions: versions,
	}
}

func isSoftDeletedEnv(env *models.Env) bool {
	return env != nil && env.Status == models.EnvStatusDeleted
}

func parsePageSize(c *gin.Context) int {
	pageSize := defaultPageSize
	if v := c.Query("pageSize"); v != "" {
		if ps, err := strconv.Atoi(v); err == nil && ps > 0 {
			pageSize = ps
			if pageSize > maxPageSize {
				pageSize = maxPageSize
			}
		}
	}
	return pageSize
}

// ListEnvTags 返回当前所有环境的去重标签列表
// GET /env/tags
func (ctrl *EnvController) ListEnvTags(c *gin.Context) {
	withCount := c.Query("withCount") == "true"

	tagCounts := make(map[string]int)

	if tagLister, ok := ctrl.storage.(distinctTagLister); ok && !withCount {
		tags, err := tagLister.ListDistinctTags(c.Request.Context())
		if err != nil {
			models.JSONErrorWithMessage(c, http.StatusInternalServerError, err.Error())
			return
		}
		models.JSONSuccess(c, tags)
		return
	}

	err := ctrl.storage.ListAllChunked(c.Request.Context(), nil, 1000, func(envs []*models.Env) error {
		for _, env := range envs {
			if isSoftDeletedEnv(env) {
				continue
			}
			for _, tag := range env.Tags {
				tag = strings.TrimSpace(tag)
				if tag == "" {
					continue
				}
				tagCounts[tag]++
			}
		}
		return nil
	})
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusInternalServerError, err.Error())
		return
	}

	if withCount {
		type TagCount struct {
			Tag   string `json:"tag"`
			Count int    `json:"count"`
		}
		result := make([]TagCount, 0, len(tagCounts))
		for tag, count := range tagCounts {
			result = append(result, TagCount{Tag: tag, Count: count})
		}
		sort.Slice(result, func(i, j int) bool {
			if result[i].Count != result[j].Count {
				return result[i].Count > result[j].Count
			}
			return result[i].Tag < result[j].Tag
		})
		models.JSONSuccess(c, result)
		return
	}

	tags := make([]string, 0, len(tagCounts))
	for tag := range tagCounts {
		tags = append(tags, tag)
	}
	sort.Strings(tags)

	models.JSONSuccess(c, tags)
}

// compareVersion 语义版本比较: a < b 返回 -1, a == b 返回 0, a > b 返回 1
func compareVersion(a, b string) int {
	partsA := strings.Split(a, ".")
	partsB := strings.Split(b, ".")
	for i := 0; i < len(partsA) || i < len(partsB); i++ {
		var na, nb int
		if i < len(partsA) {
			na, _ = strconv.Atoi(strings.Trim(partsA[i], "vV"))
		}
		if i < len(partsB) {
			nb, _ = strconv.Atoi(strings.Trim(partsB[i], "vV"))
		}
		if na < nb {
			return -1
		}
		if na > nb {
			return 1
		}
	}
	return 0
}

func (ctrl *EnvController) PresignEnv(c *gin.Context) {
	if ctrl.ossStorage == nil {
		models.JSONErrorWithMessage(c, http.StatusServiceUnavailable, "OSS storage is not configured")
		return
	}
	name := c.Param("name")
	version := c.Param("version")
	style := c.Query("style")
	file := c.Query("file")

	key := fmt.Sprintf("%s-%s", name, version)
	url, err := ctrl.ossStorage.PresignEnv(key, style, file)
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusInternalServerError, err.Error())
		return
	}
	models.JSONSuccess(c, url)
}

func (ctrl *EnvController) AciCallback(c *gin.Context) {
	name := c.Param("name")
	version := c.Param("version")

	type Call struct {
		Image string `json:"image"`
	}
	var call Call
	if err := c.ShouldBindJSON(&call); err != nil {
		models.JSONErrorWithMessage(c, http.StatusBadRequest, "Invalid request format: "+err.Error())
	}
	imageUrl := call.Image
	if len(call.Image) == 0 {
		models.JSONErrorWithMessage(c, http.StatusBadRequest, "Missing environment image message")
		return
	}

	key := fmt.Sprintf("%s-%s", name, version)
	// Check if environment exists
	env, resourceVersion, err := ctrl.storage.Get(c.Request.Context(), key)
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusNotFound, "Environment not found")
		return
	}
	// Check environment status, if released then update is not allowed
	if env.Status == models.EnvStatusReleased {
		models.JSONErrorWithMessage(c, http.StatusForbidden, "Cannot update released environment")
		return
	}

	// If this update includes image field, build is complete and start reporting image, otherwise trigger pipeline
	haveChanged := false
	artifacts := env.Artifacts
	if artifacts == nil {
		artifacts = make([]models.Artifact, 0)
	}
	exist := false
	for idx := range artifacts {
		if artifacts[idx].Type == "image" {
			exist = true
			if artifacts[idx].Content != imageUrl {
				artifacts[idx].Content = imageUrl
				haveChanged = true
			}
		}
	}
	if !exist {
		artifacts = append(artifacts, models.Artifact{
			Id:      "",
			Type:    "image",
			Content: imageUrl,
		})
		haveChanged = true
	}

	// After update, try to trigger build pipeline
	if !haveChanged {
		models.JSONSuccess(c, nil)
		return
	}
	env.Artifacts = artifacts
	env.UpdatedAt = time.Now()

	// Update labels
	labels := map[string]string{
		"name":    name,
		"version": version,
	}
	// Update to database
	if err := ctrl.storage.Update(c.Request.Context(), key, env, resourceVersion, labels); err != nil {
		models.JSONErrorWithMessage(c, http.StatusInternalServerError, err.Error())
		return
	}

	if ctrl.toolsTrigger != nil {
		go ctrl.toolsTrigger.Trigger(env)
	}
}
