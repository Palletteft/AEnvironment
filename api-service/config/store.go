package config

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

func NewConfigStore(cfp ConfigProvider) ConfigStore {
	return &configStore{
		listeners: make(map[string][]CallbackFunc),
		cfp:       cfp,
	}
}

func (cs *configStore) Init(globalCf interface{}) {
	rV := reflect.ValueOf(globalCf)
	if rV.Kind() != reflect.Ptr {
		panic(fmt.Errorf("config store only supports pointer type global config"))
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
		isOmitempty := false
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
				if err := json.Unmarshal([]byte(v), &obj); err != nil {
					panic(fmt.Errorf("invalid json value for config key=[%s]: %w", jsonKey, err))
				}
				fieldV.Set(newV)
			case reflect.Struct, reflect.Map, reflect.Slice, reflect.Interface:
				newV := reflect.New(fieldV.Type())
				obj := newV.Interface()
				if err := json.Unmarshal([]byte(v), &obj); err != nil {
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
			} else if e.EventType == ActionDel {
				fmt.Printf("ignore config deleted. key=[%s]\n", jsonKey)
			}
			cs.listenerMu.RLock()
			callbacks := append([]CallbackFunc(nil), cs.listeners[jsonKey]...)
			cs.listenerMu.RUnlock()
			for _, cb := range callbacks {
				cb(e)
			}
		})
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
