package config

import "testing"

func TestBuildBotTargetsUseEmbeddedElevenHostDefaults(t *testing.T) {
	previous := AppCf.BuildBotConfig
	AppCf.BuildBotConfig = nil
	defer func() {
		AppCf.BuildBotConfig = previous
	}()

	httpTargets := BuildBotHTTPTargets(0)
	if len(httpTargets) != 11 {
		t.Fatalf("default http target count=%d want 11", len(httpTargets))
	}
	if got := httpTargets[0]; got != "http://10.161.52.101:8089" {
		t.Fatalf("first http target=%q", got)
	}

	dockerHosts := BuildBotDockerHosts(0)
	if len(dockerHosts) != 11 {
		t.Fatalf("default docker host count=%d want 11", len(dockerHosts))
	}
	if got := dockerHosts[0]; got != "tcp://10.161.52.101:2375" {
		t.Fatalf("first docker host=%q", got)
	}
}

func TestBuildBotTargetsHonorConfigOverrides(t *testing.T) {
	previous := AppCf.BuildBotConfig
	AppCf.BuildBotConfig = &BuildBotConfig{
		Port:       9000,
		DockerPort: 1234,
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

	dockerHosts := BuildBotDockerHosts(0)
	wantDocker := []string{"tcp://10.0.0.1:1234", "tcp://10.0.0.2:1234"}
	if len(dockerHosts) != len(wantDocker) {
		t.Fatalf("docker host count=%d want %d", len(dockerHosts), len(wantDocker))
	}
	for i := range wantDocker {
		if dockerHosts[i] != wantDocker[i] {
			t.Fatalf("dockerHosts[%d]=%q want %q", i, dockerHosts[i], wantDocker[i])
		}
	}
}
