package config

import (
	"sync"
)

// ConfigStore configstore maintain a global config store for an application. it will
// 1. init all configs in a global application config struct
// 2. validate the config using https://github.com/go-playground/validator
// 3. handle config update and trigger the registered config update listeners
type ConfigStore interface {
	Init(appCf interface{})
	RegisterListener(key string, f CallbackFunc)
	GetClient() (instance interface{})
}

type configStore struct {
	cfp        ConfigProvider
	listeners  map[string][]CallbackFunc
	listenerMu sync.RWMutex
}

// ConfigProvider config store only support Config Provider implements following apis
type ConfigProvider interface {
	Get(key string) (string, bool)
	OnChange(key string, f CallbackFunc)
	GetClient() (instance interface{})
}

// CallbackFunc callback will be called when a config is updated
type CallbackFunc func(e Event)

// EventType event type
type EventType int32

// event type enum
const (
	ActionPut EventType = iota
	ActionDel
)

// Event content
type Event struct {
	Key       string
	Value     string
	EventType EventType
}

// IsDelete event is delete
func (e Event) IsDelete() bool {
	return e.EventType == ActionDel
}

// IsUpdate event is update
func (e Event) IsUpdate() bool {
	return e.EventType == ActionPut
}
