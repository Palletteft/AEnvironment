package config

import (
	"context"
	"log"
	"os"
	"time"

	sdk "git.garena.com/shopee/platform/config-sdk-go"
)

var (
	AppCf   = &ApplicationConfig{}
	CfStore ConfigStore
)

func Env() string {
	env := os.Getenv("env")
	if env == "" {
		env = "dev"
	}
	return env
}

func IsInLive() bool    { return Env() == "live" }
func IsInLiveish() bool { return Env() == "liveish" }

func Init(group, project string, envNS map[string][2]string) {
	env := Env()
	nsPair, ok := envNS[env]
	if !ok {
		nsPair = envNS["dev"]
	}
	nsName, nsSecret := nsPair[0], nsPair[1]
	if nsSecret == "" {
		log.Fatalf("missing config center namespace secret for env=%s", env)
	}
	log.Printf("loading config from config center: group=%s, project=%s, namespace=%s", group, project, nsName)
	CfStore = initStoreForConfigCenter(group, project, nsName, nsSecret)
	CfStore.Init(AppCf)
}

func initStoreForConfigCenter(group, project, name, secret string) ConfigStore {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := sdk.Connect(ctx)
	if err != nil {
		panic(err)
	}

	ns, _, err := client.Subscribe(
		sdk.NewNamespaceIdentity(group, project, name),
		sdk.WithNamespaceSecret(secret),
	)
	if err != nil {
		panic(err)
	}

	CfStore = NewConfigStore(CCAdapter(ns))
	return CfStore
}
