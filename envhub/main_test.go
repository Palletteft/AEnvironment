package main

import "testing"

func TestDefaultAPIServiceAddrUsesTestOutsideLive(t *testing.T) {
	t.Setenv("env", "test")
	if got := defaultAPIServiceAddr(); got != "https://compass.llm.test.shopee.io/aenv-api-service" {
		t.Fatalf("unexpected api-service addr for test env: %s", got)
	}
}

func TestDefaultAPIServiceAddrUsesLiveInLive(t *testing.T) {
	t.Setenv("env", "live")
	if got := defaultAPIServiceAddr(); got != "https://compass.llm.shopee.io/aenv-api-service" {
		t.Fatalf("unexpected api-service addr for live env: %s", got)
	}
}
