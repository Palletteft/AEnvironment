package config

import (
	"encoding/json"
	"fmt"
	"os"
)

// LocalFileProvider reads config from a local JSON file.
// Each top-level key in the JSON corresponds to a config key.
type LocalFileProvider struct {
	data map[string]json.RawMessage
}

func NewLocalFileProvider(path string) (*LocalFileProvider, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file %s: %w", path, err)
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("failed to parse config file %s: %w", path, err)
	}
	return &LocalFileProvider{data: data}, nil
}

func (p *LocalFileProvider) Get(key string) (string, bool) {
	v, ok := p.data[key]
	if !ok {
		return "", false
	}
	return string(v), true
}

func (p *LocalFileProvider) OnChange(_ string, _ CallbackFunc) {}

func (p *LocalFileProvider) GetClient() interface{} { return nil }
