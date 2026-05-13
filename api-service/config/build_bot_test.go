package config

import "testing"

type testConfigProvider struct {
	values map[string]string
}

func (p testConfigProvider) Get(key string) (string, bool) {
	value, ok := p.values[key]
	return value, ok
}

func (p testConfigProvider) OnChange(_ string, _ CallbackFunc) {}

func (p testConfigProvider) GetClient() interface{} { return nil }

func TestBuildBotConfigLoadsFromAEnvBuildBotKey(t *testing.T) {
	var cfg ApplicationConfig
	store := NewConfigStore(testConfigProvider{values: map[string]string{
		"redis":          `{"host":"127.0.0.1","port":6379}`,
		"sandbox":        `{"api_key":"test-key"}`,
		"build_bot":      `{"port":7000,"targets":[{"ip":"10.0.0.1"}]}`,
		"aenv_build_bot": `{"port":9000,"targets":[{"ip":"10.0.0.2"}]}`,
	}})

	store.Init(&cfg)

	if cfg.BuildBotConfig == nil {
		t.Fatal("BuildBotConfig is nil")
	}
	if cfg.BuildBotConfig.Port != 9000 {
		t.Fatalf("BuildBotConfig.Port=%d want 9000", cfg.BuildBotConfig.Port)
	}
	if len(cfg.BuildBotConfig.Targets) != 1 {
		t.Fatalf("BuildBotConfig.Targets count=%d want 1", len(cfg.BuildBotConfig.Targets))
	}
	if got := cfg.BuildBotConfig.Targets[0].IP; got != "10.0.0.2" {
		t.Fatalf("BuildBotConfig.Targets[0].IP=%q want %q", got, "10.0.0.2")
	}
}

func TestBuildBotTargetsRequireConfiguredTargets(t *testing.T) {
	previous := AppCf.BuildBotConfig
	AppCf.BuildBotConfig = nil
	defer func() {
		AppCf.BuildBotConfig = previous
	}()

	httpTargets := BuildBotHTTPTargets(0)
	if len(httpTargets) != 0 {
		t.Fatalf("http target count=%d want 0", len(httpTargets))
	}
}

func TestBuildBotTargetsHonorConfigOverrides(t *testing.T) {
	previous := AppCf.BuildBotConfig
	AppCf.BuildBotConfig = &BuildBotConfig{
		Port: 9000,
		Targets: []BuildBotTarget{
			{IP: "10.0.0.1"},
			{IP: "10.0.0.2"},
		},
	}
	defer func() {
		AppCf.BuildBotConfig = previous
	}()

	httpTargets := BuildBotHTTPTargets(0)
	wantHTTP := []string{"http://10.0.0.1:9000", "http://10.0.0.2:9000"}
	if len(httpTargets) != len(wantHTTP) {
		t.Fatalf("http target count=%d want %d", len(httpTargets), len(wantHTTP))
	}
	for i := range wantHTTP {
		if httpTargets[i] != wantHTTP[i] {
			t.Fatalf("httpTargets[%d]=%q want %q", i, httpTargets[i], wantHTTP[i])
		}
	}

}
