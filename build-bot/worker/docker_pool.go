package worker

import (
	"encoding/json"
	"fmt"
	"strings"
)

func ParseDockerPoolsJSON(raw string) ([]DockerPool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var pools []DockerPool
	if err := json.Unmarshal([]byte(raw), &pools); err != nil {
		return nil, fmt.Errorf("parse docker pools json: %w", err)
	}
	seen := map[string]struct{}{}
	for i := range pools {
		pool := &pools[i]
		pool.ID = strings.TrimSpace(pool.ID)
		pool.Socket = strings.TrimSpace(pool.Socket)
		pool.WorkDir = strings.TrimSpace(pool.WorkDir)
		pool.HomeDir = strings.TrimSpace(pool.HomeDir)
		if pool.ID == "" {
			pool.ID = fmt.Sprintf("pool-%d", i+1)
		}
		if _, ok := seen[pool.ID]; ok {
			return nil, fmt.Errorf("duplicate docker pool id %q", pool.ID)
		}
		seen[pool.ID] = struct{}{}
		if pool.Socket == "" {
			return nil, fmt.Errorf("docker pool %q missing socket", pool.ID)
		}
		if pool.Workers <= 0 {
			return nil, fmt.Errorf("docker pool %q workers must be positive", pool.ID)
		}
	}
	return pools, nil
}
