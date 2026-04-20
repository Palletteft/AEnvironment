package main

import "testing"

func TestDefaultBackendAddrUsesTestOutsideLive(t *testing.T) {
	t.Setenv("env", "test")
	if got := defaultBackendAddr(); got != "https://compass.llm.test.shopee.io/aenv-envhub/" {
		t.Fatalf("unexpected backend addr for test env: %s", got)
	}
}

func TestDefaultBackendAddrUsesTestByDefault(t *testing.T) {
	t.Setenv("env", "")
	if got := defaultBackendAddr(); got != "https://compass.llm.test.shopee.io/aenv-envhub/" {
		t.Fatalf("unexpected backend addr for default env: %s", got)
	}
}

func TestDefaultBackendAddrUsesLiveInLive(t *testing.T) {
	t.Setenv("env", "live")
	if got := defaultBackendAddr(); got != "https://compass.llm.shopee.io/aenv-envhub/" {
		t.Fatalf("unexpected backend addr for live env: %s", got)
	}
}
