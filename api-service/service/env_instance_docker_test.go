package service

import "testing"

func TestNormalizeDockerHost(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		wantHost string
		wantAddr string
	}{
		{
			name:     "host without scheme gets default docker port",
			raw:      "10.0.0.1",
			wantHost: "10.0.0.1",
			wantAddr: "tcp://10.0.0.1:2375",
		},
		{
			name:     "explicit port is preserved and normalized to tcp",
			raw:      "http://10.0.0.2:1234",
			wantHost: "10.0.0.2",
			wantAddr: "tcp://10.0.0.2:1234",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host, addr, err := normalizeDockerHost(tt.raw)
			if err != nil {
				t.Fatalf("normalizeDockerHost(%q): %v", tt.raw, err)
			}
			if host != tt.wantHost {
				t.Fatalf("host=%q want %q", host, tt.wantHost)
			}
			if addr != tt.wantAddr {
				t.Fatalf("addr=%q want %q", addr, tt.wantAddr)
			}
		})
	}
}

func TestDockerEnvInstanceServiceSelectsFromHostPool(t *testing.T) {
	svc, ok := NewDockerEnvInstanceServiceWithHosts([]string{
		"tcp://10.0.0.1:2375",
		"tcp://10.0.0.2:2375",
	}).(*DockerEnvInstanceService)
	if !ok {
		t.Fatalf("expected *DockerEnvInstanceService")
	}

	for i := 0; i < 20; i++ {
		target := svc.nextDockerTarget()
		if target.ip != "10.0.0.1" && target.ip != "10.0.0.2" {
			t.Fatalf("target=%q is not in host pool", target.ip)
		}
	}
}

func TestDockerEnvInstanceServiceKeepsOldFixedHostFallback(t *testing.T) {
	svc, ok := NewDockerEnvInstanceService().(*DockerEnvInstanceService)
	if !ok {
		t.Fatalf("expected *DockerEnvInstanceService")
	}
	if len(svc.dockerHosts) != 1 {
		t.Fatalf("default docker target count=%d want 1", len(svc.dockerHosts))
	}
	if got := svc.dockerHosts[0].ip; got != dockerHostIP {
		t.Fatalf("default docker target ip=%q want %q", got, dockerHostIP)
	}
}

func TestDockerEnvInstanceServiceUsesSingleHostFallbackWhenRouteMissing(t *testing.T) {
	svc, ok := NewDockerEnvInstanceServiceWithHosts([]string{
		"tcp://10.0.0.1:2375",
	}).(*DockerEnvInstanceService)
	if !ok {
		t.Fatalf("expected *DockerEnvInstanceService")
	}

	target := svc.targetForInstance("container-created-before-pool-routing")
	if target == nil {
		t.Fatalf("expected single-host service to fall back to its only Docker host")
	}
	if target.ip != "10.0.0.1" {
		t.Fatalf("fallback target=%q want 10.0.0.1", target.ip)
	}
}

func TestDockerEnvInstanceServiceRequiresRouteForMultiHostPool(t *testing.T) {
	svc, ok := NewDockerEnvInstanceServiceWithHosts([]string{
		"tcp://10.0.0.1:2375",
		"tcp://10.0.0.2:2375",
	}).(*DockerEnvInstanceService)
	if !ok {
		t.Fatalf("expected *DockerEnvInstanceService")
	}

	if target := svc.targetForInstance("unknown-container"); target != nil {
		t.Fatalf("unexpected multi-host fallback target=%q", target.ip)
	}

	svc.instanceHosts["known-container"] = svc.dockerHosts[1]
	target := svc.targetForInstance("known-container")
	if target == nil || target.ip != "10.0.0.2" {
		t.Fatalf("mapped target=%v want 10.0.0.2", target)
	}
}
