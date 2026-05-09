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

package service

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestScheduleClientServiceURLEscapesServiceName(t *testing.T) {
	scheduleClient := NewScheduleClient("http://scheduler.test/")

	got, err := scheduleClient.serviceURL(" svc/name?x=1 ")
	if err != nil {
		t.Fatalf("serviceURL returned error: %v", err)
	}

	want := "http://scheduler.test/services/svc%2Fname%3Fx=1"
	if got != want {
		t.Fatalf("expected escaped service URL %q, got %q", want, got)
	}
}

func TestScheduleClientServicesURLEncodesEnvName(t *testing.T) {
	scheduleClient := NewScheduleClient("http://scheduler.test/")

	got := scheduleClient.servicesURL(" env/name?x=1 ")

	want := "http://scheduler.test/services?envName=env%2Fname%3Fx%3D1"
	if got != want {
		t.Fatalf("expected encoded services URL %q, got %q", want, got)
	}
}

func TestFilter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("method=%s want GET", r.Method)
		}
		if r.URL.Path != "/pods" {
			t.Fatalf("path=%s want /pods", r.URL.Path)
		}
		if got := r.URL.Query().Get("filter"); got != "expired" {
			t.Fatalf("filter=%q want expired", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"code":0,"data":[{"id":"pod-1","status":"Running"}]}`))
	}))
	defer server.Close()

	scheduleClient := NewScheduleClient(server.URL)
	allPods, err := scheduleClient.FilterPods()
	if err != nil {
		t.Fatal(err)
	}
	if allPods == nil || len(*allPods) != 1 {
		t.Fatalf("expected 1 pod, got %#v", allPods)
	}
	if (*allPods)[0].ID != "pod-1" {
		t.Fatalf("expected pod-1, got %#v", (*allPods)[0])
	}
}
