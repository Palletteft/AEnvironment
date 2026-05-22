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
	"fmt"

	"api-service/models"
	backendmodels "envhub/models"

	"api-service/service"
	"api-service/util"

	log "api-service/logger"
	"github.com/gin-gonic/gin"
)

// EnvInstanceController handles EnvInstance operations
type EnvInstanceController struct {
	serviceRegistry       *service.EnvInstanceServiceRegistry
	backendClient         *service.BackendClient
	redisClient           *service.RedisClient
	toolsDiscoveryService *service.ToolsDiscoveryService
}

// NewEnvInstanceController creates a new EnvInstance controller instance
func NewEnvInstanceController(
	serviceRegistry *service.EnvInstanceServiceRegistry,
	backendClient *service.BackendClient,
	redisClient *service.RedisClient,
	sandboxRegistry *service.SandboxRegistry,
) *EnvInstanceController {
	return &EnvInstanceController{
		serviceRegistry:       serviceRegistry,
		backendClient:         backendClient,
		redisClient:           redisClient,
		toolsDiscoveryService: service.NewToolsDiscoveryService(serviceRegistry, backendClient, sandboxRegistry),
	}
}

// CreateEnvInstanceRequest represents the request body for creating an EnvInstance
type CreateEnvInstanceRequest struct {
	EnvName              string            `json:"envName" binding:"required"`
	InstanceID           string            `json:"instance_id"`
	Datasource           string            `json:"datasource"`
	EnvironmentVariables map[string]string `json:"environment_variables"`
	Arguments            []string          `json:"arguments"`
	TTL                  string            `json:"ttl"`
	Owner                string            `json:"owner"`
	CPU                  string            `json:"cpu"`
	Memory               string            `json:"memory"`
}

type UpdateEnvWarmPoolRequest struct {
	WarmPoolSize *int32 `json:"warm_pool_size"`
}

// CreateEnvInstance creates a new EnvInstance
// POST /env-instance/
func (ctrl *EnvInstanceController) CreateEnvInstance(c *gin.Context) {
	var req CreateEnvInstanceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		backendmodels.JSONErrorWithMessage(c, 400, "Invalid request parameters: "+err.Error())
		return
	}

	name, version := util.SplitEnvNameVersion(req.EnvName)
	if name == "" {
		backendmodels.JSONErrorWithMessage(c, 400, "Invalid EnvName format: env name cannot be empty")
		return
	}
	backendEnv, err := ctrl.backendClient.GetEnv(name, version)
	if err != nil {
		backendmodels.JSONErrorWithMessage(c, 500, "Failed to find environment: "+err.Error())
		return
	}
	if backendEnv == nil {
		backendmodels.JSONErrorWithMessage(c, 404, "Environment not found: "+req.EnvName)
		return
	}
	if backendEnv.DeployConfig == nil {
		backendEnv.DeployConfig = make(map[string]interface{})
	}
	if req.Datasource != "" {
		// Prefer imagePrefix from DeployConfig, default to empty string
		imagePrefix := "docker.io/library/aenv"
		if value, ok := backendEnv.DeployConfig["imagePrefix"]; ok {
			if str, ok2 := value.(string); ok2 {
				imagePrefix = str
			}
		}
		secondImageName := imagePrefix + ":" + req.Datasource
		backendEnv.DeployConfig["secondImageName"] = secondImageName
		backendEnv.DeployConfig["dataSource"] = req.Datasource
	}
	if req.EnvironmentVariables != nil {
		backendEnv.DeployConfig["environment_variables"] = req.EnvironmentVariables
	}
	if req.Arguments != nil {
		backendEnv.DeployConfig["arguments"] = req.Arguments
	}
	if req.InstanceID == "" {
		if backendEnv.Backend != service.DefaultBackend {
			if req.CPU != "" {
				if _, err := service.ParseSandboxCPUCount(req.CPU); err != nil {
					backendmodels.JSONErrorWithMessage(c, 400, "Invalid cpu value: "+err.Error())
					return
				}
				backendEnv.DeployConfig["cpu"] = req.CPU
			}
			if req.Memory != "" {
				if _, err := service.ParseSandboxMemoryMB(req.Memory); err != nil {
					backendmodels.JSONErrorWithMessage(c, 400, "Invalid memory value: "+err.Error())
					return
				}
				backendEnv.DeployConfig["memory"] = req.Memory
			}
		}
	}
	// Set TTL for environment
	if req.TTL != "" {
		backendEnv.DeployConfig["ttl"] = req.TTL
	}
	// Set owner for controller to store in pod label
	if req.Owner != "" {
		backendEnv.DeployConfig["owner"] = req.Owner
	}
	if req.InstanceID != "" {
		backendEnv.DeployConfig["instance_id"] = req.InstanceID
	}
	// Resolve backend service from environment's backend field
	envInstanceService, err := ctrl.serviceRegistry.Get(backendEnv.Backend)
	if err != nil {
		backendmodels.JSONErrorWithMessage(c, 400, "Unsupported backend: "+backendEnv.Backend)
		return
	}
	envInstance, err := envInstanceService.CreateEnvInstance(backendEnv)
	if err != nil {
		backendmodels.JSONErrorWithMessage(c, 500, "Failed to create: "+err.Error())
		return
	}
	envInstance.Env = backendEnv

	// Set owner from DeployConfig if available (controller stores it in pod labels but doesn't return it)
	if backendEnv.DeployConfig != nil {
		if ownerValue, ok := backendEnv.DeployConfig["owner"]; ok {
			if ownerStr, ok := ownerValue.(string); ok && ownerStr != "" {
				envInstance.Owner = ownerStr
			}
		}
	}

	token := util.GetCurrentToken(c)
	if token != nil && ctrl.redisClient != nil {
		if result, err := ctrl.redisClient.StoreEnvInstanceToRedis(token.Token, envInstance); !result || err != nil {
			log.Warnf("failed to store EnvInstance in Redis: %v", err)
		}
	}
	// Construct response data
	backendmodels.JSONSuccess(c, envInstance)
}

// GetEnvInstance retrieves a single EnvInstance
// GET /env-instance/:id
func (ctrl *EnvInstanceController) GetEnvInstance(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		backendmodels.JSONErrorWithMessage(c, 400, "Missing id parameter")
		return
	}
	envInstance, err := ctrl.getInstanceFromAnyBackend(id)
	if err != nil {
		backendmodels.JSONErrorWithMessage(c, 500, "Failed to query: "+err.Error())
		return
	}
	backendmodels.JSONSuccess(c, envInstance)
}

// DeleteEnvInstance deletes an EnvInstance
// DELETE /env-instance/:id
func (ctrl *EnvInstanceController) DeleteEnvInstance(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		backendmodels.JSONErrorWithMessage(c, 400, "Missing id parameter")
		return
	}

	if err := ctrl.deleteInstanceFromAnyBackend(id); err != nil {
		backendmodels.JSONErrorWithMessage(c, 500, "Failed to delete: "+err.Error())
		return
	}
	backendmodels.JSONSuccess(c, "Deleted successfully")
	token := util.GetCurrentToken(c)
	if token != nil && ctrl.redisClient != nil {
		if result, err := ctrl.redisClient.RemoveEnvInstanceFromRedis(token.Token, id); !result || err != nil {
			log.Warnf("failed to remove EnvInstance in Redis: %v", err)
		}
	}
}

func (ctrl *EnvInstanceController) ListEnvInstances(c *gin.Context) {
	token := util.GetCurrentToken(c)
	if token == nil {
		backendmodels.JSONErrorWithMessage(c, 403, "token required")
		return
	}
	id := c.Param("id")

	// Handle wildcard "*" as "list all instances"
	if id == "*" {
		id = ""
	}

	if ctrl.redisClient != nil {
		var query = models.EnvInstance{Env: &backendmodels.Env{}}
		if id != "" {
			name, version := util.SplitEnvNameVersion(id)
			query.Env.Name = name
			query.Env.Version = version
		}
		instances, err := ctrl.redisClient.ListEnvInstancesFromRedis(token.Token, &query)
		if err == nil && len(instances) > 0 {
			// Check if any instance is missing version info, if so, fetch from service
			missingVersion := false
			for _, instance := range instances {
				if instance.Env == nil || instance.Env.Version == "" {
					missingVersion = true
					break
				}
			}
			if !missingVersion {
				backendmodels.JSONSuccess(c, instances)
				return
			}
			log.Warnf("some instances from redis are missing version info, falling back to service")
		} else if err != nil {
			log.Warnf("failed to list from redis: %v", err)
		}
	}

	// Extract envName from id or query parameter
	var envName string
	if id != "" {
		name, _ := util.SplitEnvNameVersion(id)
		envName = name
	} else {
		envName = c.Query("envName")
	}

	instances, err := ctrl.listInstancesFromAllBackends(envName)
	if err != nil {
		backendmodels.JSONErrorWithMessage(c, 500, err.Error())
		return
	}
	backendmodels.JSONSuccess(c, instances)
}

// DiscoverTools triggers tools discovery for the specified env in the background.
// POST /env/:name/:version/tools
func (ctrl *EnvInstanceController) DiscoverTools(c *gin.Context) {
	name := c.Param("name")
	version := c.Param("version")

	log.Infof("[DiscoverTools] received request name=%s version=%s", name, version)

	backendEnv, err := ctrl.backendClient.GetEnvByVersion(name, version)
	if err != nil {
		log.Errorf("[DiscoverTools] failed to find environment name=%s version=%s: %v", name, version, err)
		backendmodels.JSONErrorWithMessage(c, 500, "failed to find environment: "+err.Error())
		return
	}
	if backendEnv == nil {
		log.Warnf("[DiscoverTools] environment not found name=%s version=%s", name, version)
		backendmodels.JSONErrorWithMessage(c, 404, "environment not found")
		return
	}

	log.Infof("[DiscoverTools] triggering async tool discovery name=%s version=%s", name, version)
	go ctrl.toolsDiscoveryService.DiscoverAndUpdateTools(backendEnv)

	backendmodels.JSONSuccess(c, true)
}

func (ctrl *EnvInstanceController) UpdateWarmPoolSize(c *gin.Context) {
	name := c.Param("name")
	version := c.Param("version")
	if name == "" || version == "" {
		backendmodels.JSONErrorWithMessage(c, 400, "name and version are required")
		return
	}

	var req UpdateEnvWarmPoolRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		backendmodels.JSONErrorWithMessage(c, 400, "Invalid request parameters: "+err.Error())
		return
	}
	if req.WarmPoolSize == nil {
		backendmodels.JSONErrorWithMessage(c, 400, "warm_pool_size is required")
		return
	}
	if *req.WarmPoolSize < 0 {
		backendmodels.JSONErrorWithMessage(c, 400, "warm_pool_size must be >= 0")
		return
	}

	env, err := ctrl.backendClient.UpdateEnvWarmPoolSize(name, version, *req.WarmPoolSize)
	if err != nil {
		backendmodels.JSONErrorWithMessage(c, 500, "failed to update warm pool size: "+err.Error())
		return
	}
	backendmodels.JSONSuccess(c, env)
}

func (ctrl *EnvInstanceController) Warmup(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		backendmodels.JSONErrorWithMessage(c, 400, "env id required")
		return
	}
	name, version, err := util.SplitEnvNameVersionStrict(id)
	if err != nil {
		backendmodels.JSONErrorWithMessage(c, 400, "invalid env format, should be name@version")
		return
	}
	backendEnv, err := ctrl.backendClient.GetEnvByVersion(name, version)
	if err != nil {
		backendmodels.JSONErrorWithMessage(c, 500, "failed to warm up env instance: "+err.Error())
		return
	}
	if backendEnv == nil {
		backendmodels.JSONErrorWithMessage(c, 404, "can not find env by id: "+id)
		return
	}

	warmupService, err := ctrl.serviceRegistry.Get(backendEnv.Backend)
	if err != nil {
		backendmodels.JSONErrorWithMessage(c, 400, "Unsupported backend: "+backendEnv.Backend)
		return
	}
	err = warmupService.Warmup(backendEnv)
	if err != nil {
		backendmodels.JSONErrorWithMessage(c, 500, err.Error())
		return
	}
	backendmodels.JSONSuccess(c, backendEnv)
}

// getInstanceFromAnyBackend tries all registered backends to find an instance by ID.
func (ctrl *EnvInstanceController) getInstanceFromAnyBackend(id string) (*models.EnvInstance, error) {
	var lastErr error
	for _, svc := range ctrl.serviceRegistry.All() {
		inst, err := svc.GetEnvInstance(id)
		if err == nil {
			return inst, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("instance %s not found in any backend", id)
}

// deleteInstanceFromAnyBackend tries all registered backends to delete an instance by ID.
func (ctrl *EnvInstanceController) deleteInstanceFromAnyBackend(id string) error {
	var lastErr error
	for _, svc := range ctrl.serviceRegistry.All() {
		err := svc.DeleteEnvInstance(id)
		if err == nil {
			return nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return lastErr
	}
	return fmt.Errorf("instance %s not found in any backend", id)
}

// listInstancesFromAllBackends aggregates instances across all registered backends.
func (ctrl *EnvInstanceController) listInstancesFromAllBackends(envName string) ([]*models.EnvInstance, error) {
	var all []*models.EnvInstance
	for _, svc := range ctrl.serviceRegistry.All() {
		instances, err := svc.ListEnvInstances(envName)
		if err != nil {
			log.Warnf("failed to list instances from backend: %v", err)
			continue
		}
		all = append(all, instances...)
	}
	return all, nil
}
