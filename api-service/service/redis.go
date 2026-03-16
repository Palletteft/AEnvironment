// service/redis.go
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
	"api-service/models"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/go-redis/redis/v8"
)

var RedisClientInstance *RedisClient

type RedisClient struct {
	client *redis.Client
	ctx    context.Context
}

func (rc *RedisClient) Client() *redis.Client {
	return rc.client
}

// NewRedisClient wraps an existing *redis.Client into the service-level RedisClient.
// This is the primary way to create a RedisClient after dal/redis.Init() has run.
func NewRedisClient(client *redis.Client) *RedisClient {
	if client == nil {
		return nil
	}
	rc := &RedisClient{
		client: client,
		ctx:    context.Background(),
	}
	RedisClientInstance = rc
	return rc
}

// StoreEnvInstanceToRedis stores EnvInstance to Redis (signature unchanged)
func StoreEnvInstanceToRedis(token string, envInstance *models.EnvInstance) (bool, error) {
	return RedisClientInstance.StoreEnvInstanceToRedis(token, envInstance)
}

func envInstanceIndexKey(token string) string {
	return "envinstance_index:" + token
}

func envInstanceDataKey(token, envName, envVersion, instanceID string) string {
	return token + ":" + envName + ":" + envVersion + ":" + instanceID
}

func (r *RedisClient) StoreEnvInstanceToRedis(token string, envInstance *models.EnvInstance) (bool, error) {
	key := envInstanceDataKey(token, envInstance.Env.Name, envInstance.Env.Version, envInstance.ID)
	value, err := json.Marshal(envInstance)
	if err != nil {
		return false, fmt.Errorf("failed to marshal EnvInstance for Redis: %v", err)
	}

	if err := r.client.Set(r.ctx, key, value, 0).Err(); err != nil {
		return false, fmt.Errorf("failed to store EnvInstance in Redis: %v", err)
	}
	r.client.SAdd(r.ctx, envInstanceIndexKey(token), key)
	return true, nil
}

// RemoveEnvInstanceFromRedis removes EnvInstance from Redis (signature unchanged)
func RemoveEnvInstanceFromRedis(token string, envInstanceId string) (bool, error) {
	return RedisClientInstance.RemoveEnvInstanceFromRedis(token, envInstanceId)
}

func (r *RedisClient) RemoveEnvInstanceFromRedis(token string, envInstanceId string) (bool, error) {
	indexKey := envInstanceIndexKey(token)
	members, err := r.client.SMembers(r.ctx, indexKey).Result()
	if err != nil {
		return false, fmt.Errorf("failed to list instance index: %v", err)
	}
	for _, key := range members {
		if strings.HasSuffix(key, ":"+envInstanceId) {
			r.client.Del(r.ctx, key)
			r.client.SRem(r.ctx, indexKey, key)
			log.Printf("Deleted key: %s", key)
		}
	}
	return true, nil
}

// GetCurrentInstanceCount gets current instance count (signature unchanged)
func GetCurrentInstanceCount(token string) (int, error) {
	return RedisClientInstance.GetCurrentInstanceCount(token)
}

func (r *RedisClient) GetCurrentInstanceCount(token string) (int, error) {
	instances, err := r.ListEnvInstancesFromRedis(token, nil)
	if err != nil {
		return 0, err
	}
	return len(instances), nil
}

// ListEnvInstancesFromRedis lists instances by token and conditions (signature unchanged)
func ListEnvInstancesFromRedis(token string, envInstance *models.EnvInstance) ([]models.EnvInstance, error) {
	return RedisClientInstance.ListEnvInstancesFromRedis(token, envInstance)
}

func (r *RedisClient) ListEnvInstancesFromRedis(token string, envInstance *models.EnvInstance) ([]models.EnvInstance, error) {
	indexKey := envInstanceIndexKey(token)
	members, err := r.client.SMembers(r.ctx, indexKey).Result()
	if err != nil {
		return nil, fmt.Errorf("failed to list instance index for token %s: %v", token, err)
	}

	if len(members) == 0 {
		return []models.EnvInstance{}, nil
	}

	// Filter keys by envName/version/ID if specified
	var keys []string
	for _, key := range members {
		if !r.matchesFilter(key, token, envInstance) {
			continue
		}
		keys = append(keys, key)
	}

	if len(keys) == 0 {
		return []models.EnvInstance{}, nil
	}

	values, err := r.client.MGet(r.ctx, keys...).Result()
	if err != nil {
		return nil, fmt.Errorf("failed to MGet values from Redis: %v", err)
	}

	var instances []models.EnvInstance
	for i, key := range keys {
		val := values[i]
		if val == nil {
			r.client.SRem(r.ctx, indexKey, key)
			continue
		}
		valueStr, ok := val.(string)
		if !ok {
			continue
		}
		var instance models.EnvInstance
		if err := json.Unmarshal([]byte(valueStr), &instance); err != nil {
			log.Printf("Failed to unmarshal value for key %s: %v", key, err)
			continue
		}
		instances = append(instances, instance)
	}

	log.Printf("Found %d EnvInstance(s) for token %s", len(instances), token)
	return instances, nil
}

// matchesFilter checks if a key (token:name:version:id) matches the optional filter.
func (r *RedisClient) matchesFilter(key, token string, envInstance *models.EnvInstance) bool {
	if envInstance == nil {
		return true
	}
	prefix := token + ":"
	if !strings.HasPrefix(key, prefix) {
		return false
	}
	rest := key[len(prefix):]
	parts := strings.SplitN(rest, ":", 3)
	if len(parts) < 3 {
		return false
	}
	name, version, id := parts[0], parts[1], parts[2]
	if envInstance.Env != nil && envInstance.Env.Name != "" && name != envInstance.Env.Name {
		return false
	}
	if envInstance.Env != nil && envInstance.Env.Version != "" && version != envInstance.Env.Version {
		return false
	}
	if envInstance.ID != "" && id != envInstance.ID {
		return false
	}
	return true
}

