package config

import (
	"fmt"
	"io/ioutil"
	"sync"

	sdk "git.garena.com/shopee/platform/config-sdk-go"
)

func CCAdapter(client sdk.Namespace) ConfigProvider {
	a := &ccAdapter{
		ns:        client,
		callbacks: make(map[string][]func(e sdk.ItemEvent)),
	}
	_, ch, _ := a.ns.Watch()

	go func() {
		for event := range ch {
			// Changed items
			for _, iev := range event.ItemEvents() {
				switch iev.Type {
				case sdk.ItemPUT:
					// New or changed item
					fmt.Printf("key updated. [+] %s \n", iev.Key)

				case sdk.ItemDELETE:
					// Removed item
					fmt.Printf("key deleted. [-] %s \n", iev.Key)
				}
				for _, cb := range a.callbacks[iev.Key] {
					cb(iev)
				}
			}
		}
	}()
	return a
}

type ccAdapter struct {
	ns         sdk.Namespace
	callbacks  map[string][]func(e sdk.ItemEvent)
	callbackMu sync.RWMutex
}

func (a *ccAdapter) GetClient() (instance interface{}) {
	return a.ns
}

func (a *ccAdapter) Get(key string) (string, bool) {
	r := a.ns.GetAsReader(key)
	if r == nil {
		return "", false
	}
	bs, err := ioutil.ReadAll(r)

	if err != nil {
		if err == sdk.ErrNoSuchItem {
			return "", false
		}
		return "", false
	}
	rtnV := string(bs)
	return rtnV, true
}

func (a *ccAdapter) OnChange(key string, f CallbackFunc) {
	a.callbackMu.Lock()
	defer a.callbackMu.Unlock()
	a.callbacks[key] = append(a.callbacks[key], func(cce sdk.ItemEvent) {
		if a.ns.GetAsReader(key) == nil {
			return
		}
		bs, _ := ioutil.ReadAll(a.ns.GetAsReader(key))
		e := Event{
			Key:   cce.Key,
			Value: string(bs),
		}
		switch cce.Type {
		case sdk.ItemPUT:
			e.EventType = ActionPut
		case sdk.ItemDELETE:
			e.EventType = ActionDel
		}
		f(e)
	})
}
