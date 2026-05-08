package config

import (
	"context"
	"envhub/constant"
	"envhub/utils/common"
	"fmt"
	"time"

	sdk "git.garena.com/shopee/platform/config-sdk-go"
)

var (
	AppCf   = &ApplicationConfig{}
	CfStore ConfigStore
)

func Init() {
	if common.IsInLive() {
		CfStore = initStoreForConfigCenter(constant.ConfigGroup, constant.ConfigProject, constant.ConfigNameSpaceLive, constant.ConfigSecretLive)
	} else if common.IsInLiveish() {
		CfStore = initStoreForConfigCenter(constant.ConfigGroup, constant.ConfigProject, constant.ConfigNameSpaceLiveish, constant.ConfigSecretLiveish)
	} else {
		CfStore = initStoreForConfigCenter(constant.ConfigGroup, constant.ConfigProject, constant.ConfigNameSpaceTest, constant.ConfigSecretTest)
	}
	CfStore.Init(AppCf)
}

func initStoreForConfigCenter(group, project, name, secret string) ConfigStore {
	if secret == "" {
		panic(fmt.Errorf("missing config center namespace secret for namespace %s", name))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var client sdk.Client
	var err error
	client, err = sdk.Connect(ctx)
	if err != nil {
		panic(err)
	}

	var ns sdk.Namespace
	ns, _, err = client.Subscribe(
		sdk.NewNamespaceIdentity(group, project, name),
		sdk.WithNamespaceSecret(secret),
	)
	if err != nil {
		panic(err)
	}

	CfStore = NewConfigStore(CCAdapter(ns))
	return CfStore
}
