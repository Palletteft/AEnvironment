package config

import "testing"

func TestBuildBotTargetsUseEmbeddedTenHostDefaults(t *testing.T) {
	previous := AppCf.BuildBotConfig
	AppCf.BuildBotConfig = nil
	defer func() {
		AppCf.BuildBotConfig = previous
	}()

	httpTargets := BuildBotHTTPTargets(0)
	if len(httpTargets) != 10 {
		t.Fatalf("default http target count=%d want 10", len(httpTargets))
	}
	if got := httpTargets[0]; got != "http://10.161.52.102:8089" {
		t.Fatalf("first http target=%q", got)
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
