package config

import "sync"

// ConfigStore maintains a global config store for an application.
// 1. Init all configs in a global application config struct
// 2. Validate the config
// 3. Handle config update and trigger the registered config update listeners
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

// ConfigProvider abstracts the underlying config source.
type ConfigProvider interface {
	Get(key string) (string, bool)
	OnChange(key string, f CallbackFunc)
	GetClient() (instance interface{})
}

// CallbackFunc is called when a config key changes.
type CallbackFunc func(e Event)

type EventType int32

const (
	ActionPut EventType = iota
	ActionDel
)

type Event struct {
	Key       string
	Value     string
	EventType EventType
}

func (e Event) IsDelete() bool  { return e.EventType == ActionDel }
func (e Event) IsUpdate() bool  { return e.EventType == ActionPut }
