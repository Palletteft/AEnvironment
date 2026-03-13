package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/go-redis/redis/v8"
	log "github.com/sirupsen/logrus"
)

const sandboxKeyPrefix = "sandbox:"

// SandboxInstanceInfo holds the serializable metadata for a sandbox instance.
type SandboxInstanceInfo struct {
	EnvName       string            `json:"env_name"`
	EnvVersion    string            `json:"env_version"`
	Owner         string            `json:"owner"`
	CreatedAt     time.Time         `json:"created_at"`
	Template      string            `json:"template"`
	McpURL        string            `json:"mcp_url"`
	TunnelHeaders map[string]string `json:"tunnel_headers"`
}

// SandboxStore abstracts persistent storage for sandbox instance metadata.
type SandboxStore interface {
	Save(ctx context.Context, id string, info *SandboxInstanceInfo, ttl time.Duration) error
	Get(ctx context.Context, id string) (*SandboxInstanceInfo, error)
	Delete(ctx context.Context, id string) error
	List(ctx context.Context, envName string) (map[string]*SandboxInstanceInfo, error)
}

// --- Redis implementation ---

type RedisSandboxStore struct {
	client *redis.Client
}

func NewRedisSandboxStore(client *redis.Client) *RedisSandboxStore {
	return &RedisSandboxStore{client: client}
}

func (s *RedisSandboxStore) Save(ctx context.Context, id string, info *SandboxInstanceInfo, ttl time.Duration) error {
	data, err := json.Marshal(info)
	if err != nil {
		return fmt.Errorf("failed to marshal sandbox info: %w", err)
	}
	if err := s.client.Set(ctx, sandboxKeyPrefix+id, data, ttl).Err(); err != nil {
		return fmt.Errorf("failed to save sandbox info to redis: %w", err)
	}
	return nil
}

func (s *RedisSandboxStore) Get(ctx context.Context, id string) (*SandboxInstanceInfo, error) {
	data, err := s.client.Get(ctx, sandboxKeyPrefix+id).Bytes()
	if err == redis.Nil {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get sandbox info from redis: %w", err)
	}
	var info SandboxInstanceInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, fmt.Errorf("failed to unmarshal sandbox info: %w", err)
	}
	return &info, nil
}

func (s *RedisSandboxStore) Delete(ctx context.Context, id string) error {
	if err := s.client.Del(ctx, sandboxKeyPrefix+id).Err(); err != nil {
		return fmt.Errorf("failed to delete sandbox info from redis: %w", err)
	}
	return nil
}

func (s *RedisSandboxStore) List(ctx context.Context, envName string) (map[string]*SandboxInstanceInfo, error) {
	result := make(map[string]*SandboxInstanceInfo)
	var cursor uint64
	for {
		keys, nextCursor, err := s.client.Scan(ctx, cursor, sandboxKeyPrefix+"*", 100).Result()
		if err != nil {
			return nil, fmt.Errorf("failed to scan sandbox keys: %w", err)
		}
		for _, key := range keys {
			data, err := s.client.Get(ctx, key).Bytes()
			if err != nil {
				log.Warnf("failed to get sandbox key %s: %v", key, err)
				continue
			}
			var info SandboxInstanceInfo
			if err := json.Unmarshal(data, &info); err != nil {
				log.Warnf("failed to unmarshal sandbox key %s: %v", key, err)
				continue
			}
			if envName != "" && info.EnvName != envName {
				continue
			}
			id := strings.TrimPrefix(key, sandboxKeyPrefix)
			result[id] = &info
		}
		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}
	return result, nil
}

// --- In-memory implementation (fallback when no Redis) ---

type MemorySandboxStore struct {
	mu    sync.RWMutex
	items map[string]*SandboxInstanceInfo
}

func NewMemorySandboxStore() *MemorySandboxStore {
	return &MemorySandboxStore{
		items: make(map[string]*SandboxInstanceInfo),
	}
}

func (s *MemorySandboxStore) Save(_ context.Context, id string, info *SandboxInstanceInfo, _ time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *info
	s.items[id] = &cp
	return nil
}

func (s *MemorySandboxStore) Get(_ context.Context, id string) (*SandboxInstanceInfo, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if info, ok := s.items[id]; ok {
		cp := *info
		return &cp, nil
	}
	return nil, nil
}

func (s *MemorySandboxStore) Delete(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, id)
	return nil
}

func (s *MemorySandboxStore) List(_ context.Context, envName string) (map[string]*SandboxInstanceInfo, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make(map[string]*SandboxInstanceInfo, len(s.items))
	for id, info := range s.items {
		if envName != "" && info.EnvName != envName {
			continue
		}
		cp := *info
		result[id] = &cp
	}
	return result, nil
}
