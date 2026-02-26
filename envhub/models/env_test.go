/*
Copyright 2025.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package models

import (
	"encoding/json"
	"testing"
)

func TestEnvStatusByName(t *testing.T) {
	tests := []struct {
		name   string
		status EnvStatus
	}{
		{"init", EnvStatusInit},
		{"INIT", EnvStatusInit},
		{"pending", EnvStatusPending},
		{"creating", EnvStatusCreating},
		{"created", EnvStatusCreated},
		{"testing", EnvStatusTesting},
		{"verified", EnvStatusVerified},
		{"ready", EnvStatusReady},
		{"released", EnvStatusReleased},
		{"failed", EnvStatusFailed},
		{"unknown", EnvStatusInit},
		{"", EnvStatusInit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := EnvStatusByName(tt.name)
			if got != tt.status {
				t.Errorf("EnvStatusByName(%q) = %v, want %v", tt.name, got, tt.status)
			}
		})
	}
}

func TestEnvStatusNameByStatus(t *testing.T) {
	if got := EnvStatusNameByStatus(EnvStatusInit); got != "Init" {
		t.Errorf("EnvStatusNameByStatus(Init) = %s", got)
	}
	if got := EnvStatusNameByStatus(EnvStatusReady); got != "Ready" {
		t.Errorf("EnvStatusNameByStatus(Ready) = %s", got)
	}
	if got := EnvStatusNameByStatus(EnvStatusReleased); got != "Released" {
		t.Errorf("EnvStatusNameByStatus(Released) = %s", got)
	}
	// 未定义的 status 应回退到 "Init"
	if got := EnvStatusNameByStatus(EnvStatus(99)); got != "Init" {
		t.Errorf("EnvStatusNameByStatus(99) = %s, want Init", got)
	}
}

func TestNewEnv(t *testing.T) {
	env := NewEnv("id-1", "myenv", "desc", "1.0", "https://git.example.com")
	if env.ID != "id-1" || env.Name != "myenv" || env.Version != "1.0" {
		t.Errorf("identity: id=%s name=%s version=%s", env.ID, env.Name, env.Version)
	}
	if env.Description != "desc" || env.CodeURL != "https://git.example.com" {
		t.Errorf("meta: description=%s code_url=%s", env.Description, env.CodeURL)
	}
	if env.DeployType != "docker" {
		t.Errorf("deploy_type=%s", env.DeployType)
	}
	if env.Status != EnvStatusPending {
		t.Errorf("status=%v", env.Status)
	}
	if env.Tags == nil || len(env.Tags) != 0 {
		t.Errorf("tags=%v", env.Tags)
	}
	if env.Artifacts == nil || len(env.Artifacts) != 0 {
		t.Errorf("artifacts=%v", env.Artifacts)
	}
	if env.BuildConfig == nil || env.TestConfig == nil || env.DeployConfig == nil {
		t.Error("config maps should be non-nil")
	}
}

func TestEnv_AddTag_AddArtifact(t *testing.T) {
	env := NewEnv("k", "n", "", "v", "")
	env.AddTag("rl")
	env.AddTag("sandbox")
	if len(env.Tags) != 2 || env.Tags[0] != "rl" || env.Tags[1] != "sandbox" {
		t.Errorf("tags=%v", env.Tags)
	}
	env.AddArtifact(Artifact{Type: "image", Content: "img:latest"})
	if len(env.Artifacts) != 1 || env.Artifacts[0].Type != "image" || env.Artifacts[0].Content != "img:latest" {
		t.Errorf("artifacts=%+v", env.Artifacts)
	}
}

func TestEnv_SetBuildConfig_SetTestConfig_SetDeployConfig(t *testing.T) {
	env := NewEnv("k", "n", "", "v", "")
	env.SetBuildConfig("type", "docker")
	env.SetTestConfig("timeout", 60)
	env.SetDeployConfig("memory", "2G")
	if env.BuildConfig["type"] != "docker" {
		t.Errorf("build_config=%v", env.BuildConfig)
	}
	// SetTestConfig stores int 60, not float64 (JSON unmarshal uses float64)
	if env.TestConfig["timeout"] != 60 {
		t.Errorf("test_config=%v", env.TestConfig)
	}
	if env.DeployConfig["memory"] != "2G" {
		t.Errorf("deploy_config=%v", env.DeployConfig)
	}
}

func TestEnv_UpdateStatus(t *testing.T) {
	env := NewEnv("k", "n", "", "v", "")
	env.UpdateStatus(EnvStatusReady)
	if env.Status != EnvStatusReady {
		t.Errorf("status=%v", env.Status)
	}
}

func TestEnv_GetImage(t *testing.T) {
	env := NewEnv("k", "n", "", "v", "")
	if env.GetImage() != "" {
		t.Errorf("empty artifacts GetImage should return empty")
	}
	env.AddArtifact(Artifact{Type: "image", Content: "myimg:v1"})
	if got := env.GetImage(); got != "myimg:v1" {
		t.Errorf("GetImage() = %s", got)
	}
	env.AddArtifact(Artifact{Type: "IMAGE", Content: "other:v2"})
	if got := env.GetImage(); got != "myimg:v1" {
		t.Errorf("GetImage() should return first image, got %s", got)
	}
}

func TestEnv_GetMemory_GetCPU(t *testing.T) {
	env := NewEnv("k", "n", "", "v", "")
	if env.GetMemory() != "" || env.GetCPU() != "" {
		t.Errorf("empty config should return empty")
	}
	env.SetDeployConfig("memory", "2G")
	env.SetDeployConfig("cpu", "1C")
	if env.GetMemory() != "2G" || env.GetCPU() != "1C" {
		t.Errorf("GetMemory=%s GetCPU=%s", env.GetMemory(), env.GetCPU())
	}
}

func TestEnv_ToJSON_FromJSON(t *testing.T) {
	env := NewEnv("id-1", "myenv", "desc", "1.0", "https://git.example.com")
	env.AddTag("rl")
	data, err := env.ToJSON()
	if err != nil {
		t.Fatalf("ToJSON: %v", err)
	}
	var decoded Env
	if err := decoded.FromJSON(data); err != nil {
		t.Fatalf("FromJSON: %v", err)
	}
	if decoded.ID != env.ID || decoded.Name != env.Name || decoded.CodeURL != env.CodeURL {
		t.Errorf("decoded: id=%s name=%s code_url=%s", decoded.ID, decoded.Name, decoded.CodeURL)
	}
	if len(decoded.Tags) != 1 || decoded.Tags[0] != "rl" {
		t.Errorf("decoded tags=%v", decoded.Tags)
	}
}

func TestEnv_FromJSON_camelCase(t *testing.T) {
	// API 可能传 codeUrl / buildConfig 等驼峰
	raw := `{"id":"x","name":"n","version":"v","codeUrl":"https://u","buildConfig":{"a":1},"createdAt":"2025-01-01T00:00:00Z"}`
	var env Env
	if err := env.FromJSON([]byte(raw)); err != nil {
		t.Fatalf("FromJSON: %v", err)
	}
	if env.CodeURL != "https://u" {
		t.Errorf("code_url=%s", env.CodeURL)
	}
	if env.BuildConfig == nil || env.BuildConfig["a"] != float64(1) {
		t.Errorf("build_config=%v", env.BuildConfig)
	}
}

func TestEnvStatusRoundTrip(t *testing.T) {
	names := []string{"init", "pending", "creating", "created", "testing", "verified", "ready", "released", "failed", "unknown", ""}
	for _, n := range names {
		status := EnvStatusByName(n)
		back := EnvStatusNameByStatus(status)
		if EnvStatusByName(back) != status {
			t.Errorf("roundtrip %q -> status %v -> %q -> status %v", n, status, back, EnvStatusByName(back))
		}
	}
}

func TestArtifact_JSON(t *testing.T) {
	a := Artifact{Id: "1", Type: "docker", Content: "img:tag"}
	data, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	var b Artifact
	if err := json.Unmarshal(data, &b); err != nil {
		t.Fatal(err)
	}
	if b.Id != a.Id || b.Type != a.Type || b.Content != a.Content {
		t.Errorf("roundtrip: %+v vs %+v", a, b)
	}
}
