package config

import (
	"encoding/json"
	"envhub/utils/common"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/go-playground/validator/v10"
)

var (
	validate = validator.New()
)

// NewConfigStore create a new config store
// cfp ConfigProvider
func NewConfigStore(cfp ConfigProvider) ConfigStore {
	cs := &configStore{
		listeners: make(map[string][]CallbackFunc),
		cfp:       cfp,
	}
	return cs
}

func resolveConfigKey(field reflect.StructField, defaultKey string) string {
	if common.IsInLive() {
		if liveKey := field.Tag.Get("live"); liveKey != "" {
			return liveKey
		}
	}
	return defaultKey
}

// globalCf application global configs, include whole configs for applications.
// globalCf must be pointer
func (cs *configStore) Init(globalCf interface{}) {
	rV := reflect.ValueOf(globalCf)

	if rV.Kind() != reflect.Ptr {
		panic(fmt.Errorf("config store only support pointer type global config"))
	}
	rV = reflect.Indirect(rV)
	rT := rV.Type()

	for i := 0; i < rT.NumField(); i++ {
		fieldV := rV.Field(i)
		field := rT.Field(i)
		tag := field.Tag
		jsonTags := strings.Split(tag.Get("json"), ",")
		jsonKey := jsonTags[0]
		if jsonKey == "" {
			panic(fmt.Errorf("global config json tag is invalid"))
		}
		jsonKey = resolveConfigKey(field, jsonKey)
		isOmitempty := false
		// check json tags
		for _, tagValue := range jsonTags {
			if tagValue == "omitempty" {
				isOmitempty = true
			}
		}
		updateFunc := func() {
			v, ok := cs.cfp.Get(jsonKey)
			if !ok {
				if isOmitempty {
					return
				}
				panic(fmt.Errorf("value for config key=[%s] not exist", jsonKey))
			}
			switch fieldV.Kind() {
			case reflect.Ptr:
				newV := reflect.New(fieldV.Type().Elem())
				obj := newV.Interface()
				err := json.Unmarshal([]byte(v), &obj)
				if err != nil {
					panic(fmt.Errorf("invalid json value for config key=[%s]: %w", jsonKey, err))
				}
				fieldV.Set(newV)
			case reflect.Struct, reflect.Map, reflect.Slice, reflect.Interface:
				newV := reflect.New(fieldV.Type())
				obj := newV.Interface()
				err := json.Unmarshal([]byte(v), &obj)
				if err != nil {
					panic(fmt.Errorf("invalid json value for config key=[%s]", jsonKey))
				}
				fieldV.Set(newV.Elem())
			case reflect.Bool:
				fieldV.SetBool(v == "true")
			case reflect.String:
				fieldV.SetString(v)
			case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
				if i64v, err := strconv.ParseInt(v, 10, 64); err == nil {
					fieldV.SetInt(i64v)
				}
			case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
				if u64v, err := strconv.ParseUint(v, 10, 64); err == nil {
					fieldV.SetUint(u64v)
				}
			case reflect.Float32, reflect.Float64:
				if f64v, err := strconv.ParseFloat(v, 64); err == nil {
					fieldV.SetFloat(f64v)
				}
			}
		}
		updateFunc()

		cs.cfp.OnChange(jsonKey, func(e Event) {
			if e.EventType == ActionPut {
				fmt.Printf("updated config. key=[%s], val=%s\n", jsonKey, e.Value)
				updateFunc()
				fmt.Printf("after updated. global config=%+v\n", globalCf)
			} else if e.EventType == ActionDel {
				fmt.Printf("ignore config deleted. key=[%s]", jsonKey)
			}

			for _, cb := range cs.listeners[jsonKey] {
				cb(e)
			}
		})
	}
	if err := validate.Struct(globalCf); err != nil {
		// this check is only needed when your code could produce
		// an invalid value for validation such as interface with nil
		// value most including myself do not usually have code like this.
		if _, ok := err.(*validator.InvalidValidationError); ok {
			return
		}
		panic(fmt.Errorf("json validator failed=[%s]", err.Error()))
	}
}

func (cs *configStore) RegisterListener(key string, f CallbackFunc) {
	cs.listenerMu.Lock()
	defer cs.listenerMu.Unlock()
	cs.listeners[key] = append(cs.listeners[key], f)
}

func (cs *configStore) GetClient() (instance interface{}) {
	return cs.cfp.GetClient()
}
