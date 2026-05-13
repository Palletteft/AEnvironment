package controller

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type closeNotifyRecorder struct {
	*httptest.ResponseRecorder
	closeNotify chan bool
}

func newCloseNotifyRecorder() *closeNotifyRecorder {
	return &closeNotifyRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		closeNotify:      make(chan bool, 1),
	}
}

func (r *closeNotifyRecorder) CloseNotify() <-chan bool {
	return r.closeNotify
}

func TestNewBuildBotProxyNormalizesTargets(t *testing.T) {
	proxy := NewBuildBotProxy([]string{
		"10.161.52.102",
		"http://10.161.52.103:8089",
		"10.161.52.102",
	})
	want := []string{"http://10.161.52.102:8089", "http://10.161.52.103:8089"}
	if len(proxy.targets) != len(want) {
		t.Fatalf("unexpected target count: got %d want %d (%v)", len(proxy.targets), len(want), proxy.targets)
	}
	for i := range want {
		if proxy.targets[i] != want[i] {
			t.Fatalf("targets[%d]=%q want %q", i, proxy.targets[i], want[i])
		}
	}
}

func TestBuildBotProxySetTargetsReloadsPoolAndPrunesTaskRoutes(t *testing.T) {
	proxy := NewBuildBotProxy([]string{"10.161.52.102", "10.161.52.103"})
	proxy.recordTaskRoute("old-task", "http://10.161.52.102:8089")

	proxy.SetTargets([]string{"10.161.52.104"})

	if len(proxy.targets) != 1 {
		t.Fatalf("target count=%d want 1", len(proxy.targets))
	}
	if got := proxy.targets[0]; got != "http://10.161.52.104:8089" {
		t.Fatalf("target=%q want %q", got, "http://10.161.52.104:8089")
	}
	if got := proxy.targetForTask("old-task"); got != "" {
		t.Fatalf("old task route=%q want empty", got)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/build-bot/tasks/old-task/stream", nil)
	req.Header.Set(headerBuildBotTarget, "10.161.52.102")
	if got := proxy.targetFromHeader(req); got != "" {
		t.Fatalf("removed header target=%q want empty", got)
	}
}

func TestBuildBotProxyRoutesTaskStreamToTriggerTarget(t *testing.T) {
	gin.SetMode(gin.TestMode)

	type backendState struct {
		taskID      string
		triggerBody string
		streams     int
	}

	newBackend := func(state *backendState) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/api/trigger":
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Fatalf("read trigger body: %v", err)
				}
				state.triggerBody = string(body)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte(`{"task_id":"` + state.taskID + `","message":"queued"}`))
			case r.Method == http.MethodGet && r.URL.Path == "/api/tasks/"+state.taskID+"/stream":
				state.streams++
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte("event: done\ndata: success\n\n"))
			default:
				http.NotFound(w, r)
			}
		}))
	}

	backendOneState := &backendState{taskID: "task-one"}
	backendOne := newBackend(backendOneState)
	defer backendOne.Close()

	backendTwoState := &backendState{taskID: "task-two"}
	backendTwo := newBackend(backendTwoState)
	defer backendTwo.Close()

	proxy := NewBuildBotProxy([]string{backendOne.URL, backendTwo.URL})
	router := gin.New()
	proxy.RegisterRoutes(router.Group("/api/build-bot"))

	triggerReq := httptest.NewRequest(http.MethodPost, "/api/build-bot/trigger", strings.NewReader(`{"env_name":"env","version":"v1","uss_url":"uss://"}`))
	triggerReq.Header.Set("Content-Type", "application/json")
	triggerResp := newCloseNotifyRecorder()
	router.ServeHTTP(triggerResp, triggerReq)
	if triggerResp.Code != http.StatusAccepted {
		t.Fatalf("trigger status=%d body=%s", triggerResp.Code, triggerResp.Body.String())
	}
	selectedTarget := triggerResp.Header().Get(headerBuildBotTarget)
	var selectedState *backendState
	switch selectedTarget {
	case backendOne.URL:
		selectedState = backendOneState
	case backendTwo.URL:
		selectedState = backendTwoState
	default:
		t.Fatalf("target header=%q is not in pool", selectedTarget)
	}

	var triggerBody map[string]string
	if err := json.Unmarshal(triggerResp.Body.Bytes(), &triggerBody); err != nil {
		t.Fatalf("decode trigger response: %v", err)
	}
	expectedTriggerBody := map[string]string{"task_id": selectedState.taskID, "message": "queued"}
	if len(triggerBody) != len(expectedTriggerBody) {
		t.Fatalf("trigger response changed shape: got %#v want %#v", triggerBody, expectedTriggerBody)
	}
	for key, want := range expectedTriggerBody {
		if got := triggerBody[key]; got != want {
			t.Fatalf("trigger response %s=%q want %q", key, got, want)
		}
	}
	if _, ok := triggerBody["build_bot_target"]; ok {
		t.Fatalf("trigger response should match build-bot contract without build_bot_target: %#v", triggerBody)
	}

	var forwardedTrigger map[string]interface{}
	if err := json.Unmarshal([]byte(selectedState.triggerBody), &forwardedTrigger); err != nil {
		t.Fatalf("decode forwarded trigger body: %v", err)
	}
	expectedForwarded := map[string]interface{}{
		"env_name":                 "env",
		"version":                  "v1",
		"uss_url":                  "uss://",
		"prepare_sandbox_template": true,
	}
	if len(forwardedTrigger) != len(expectedForwarded) {
		t.Fatalf("forwarded trigger body=%#v want %#v", forwardedTrigger, expectedForwarded)
	}
	for key, want := range expectedForwarded {
		if got := forwardedTrigger[key]; got != want {
			t.Fatalf("forwarded trigger body %s=%#v want %#v", key, got, want)
		}
	}

	streamReq := httptest.NewRequest(http.MethodGet, "/api/build-bot/tasks/"+selectedState.taskID+"/stream", nil)
	streamResp := newCloseNotifyRecorder()
	router.ServeHTTP(streamResp, streamReq)
	if streamResp.Code != http.StatusOK {
		t.Fatalf("stream status=%d body=%s", streamResp.Code, streamResp.Body.String())
	}
	if selectedState.streams != 1 {
		t.Fatalf("stream was not routed to trigger backend, count=%d", selectedState.streams)
	}
}

func TestBuildBotProxyRetriesUnavailableTargetWithRandomFallback(t *testing.T) {
	gin.SetMode(gin.TestMode)

	unavailable := httptest.NewServer(http.NotFoundHandler())
	unavailableURL := unavailable.URL
	unavailable.Close()

	var healthyStreams int
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/tasks/task-retry/stream":
			healthyStreams++
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: done\ndata: success\n\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer healthy.Close()

	proxy := NewBuildBotProxy([]string{unavailableURL, healthy.URL})
	router := gin.New()
	proxy.RegisterRoutes(router.Group("/api/build-bot"))

	streamReq := httptest.NewRequest(http.MethodGet, "/api/build-bot/tasks/task-retry/stream", nil)
	streamReq.Header.Set(headerBuildBotTarget, unavailableURL)
	streamResp := newCloseNotifyRecorder()
	router.ServeHTTP(streamResp, streamReq)
	if streamResp.Code != http.StatusOK {
		t.Fatalf("stream status=%d body=%s", streamResp.Code, streamResp.Body.String())
	}
	if healthyStreams != 1 {
		t.Fatalf("stream was not retried on healthy backend, count=%d", healthyStreams)
	}
}

func TestBuildBotProxyRetriesTriggerWithOriginalRequestBody(t *testing.T) {
	gin.SetMode(gin.TestMode)

	unavailable := httptest.NewServer(http.NotFoundHandler())
	unavailableURL := unavailable.URL
	unavailable.Close()

	var healthyTriggerBody string
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/trigger" {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read retried trigger body: %v", err)
		}
		healthyTriggerBody = string(body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"task_id":"task-retry","message":"queued"}`))
	}))
	defer healthy.Close()

	proxy := NewBuildBotProxy([]string{unavailableURL, healthy.URL})
	router := gin.New()
	router.POST("/api/build-bot/trigger", func(c *gin.Context) {
		proxy.forward(c, unavailableURL, "/api/trigger")
	})

	reqBody := `{"env_name":"env","version":"retry","uss_url":"uss://"}`
	triggerReq := httptest.NewRequest(http.MethodPost, "/api/build-bot/trigger", strings.NewReader(reqBody))
	triggerReq.Header.Set("Content-Type", "application/json")
	triggerResp := newCloseNotifyRecorder()
	router.ServeHTTP(triggerResp, triggerReq)

	if triggerResp.Code != http.StatusAccepted {
		t.Fatalf("trigger status=%d body=%s", triggerResp.Code, triggerResp.Body.String())
	}
	if got := triggerResp.Header().Get(headerBuildBotTarget); got != healthy.URL {
		t.Fatalf("target header=%q want %q", got, healthy.URL)
	}
	if healthyTriggerBody != reqBody {
		t.Fatalf("retried trigger body=%s want %s", healthyTriggerBody, reqBody)
	}
	if got := triggerResp.Body.String(); got != `{"task_id":"task-retry","message":"queued"}` {
		t.Fatalf("trigger response body=%s", got)
	}
}

func TestBuildBotProxyAllowsReturnedTargetHeaderForTaskStream(t *testing.T) {
	gin.SetMode(gin.TestMode)

	backendOne := httptest.NewServer(http.NotFoundHandler())
	defer backendOne.Close()

	var backendTwoStreams int
	backendTwo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/tasks/task-two/stream" {
			backendTwoStreams++
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: done\ndata: success\n\n"))
			return
		}
		http.NotFound(w, r)
	}))
	defer backendTwo.Close()

	proxy := NewBuildBotProxy([]string{backendOne.URL, backendTwo.URL})
	router := gin.New()
	proxy.RegisterRoutes(router.Group("/api/build-bot"))

	streamReq := httptest.NewRequest(http.MethodGet, "/api/build-bot/tasks/task-two/stream", nil)
	streamReq.Header.Set(headerBuildBotTarget, backendTwo.URL)
	streamResp := newCloseNotifyRecorder()
	router.ServeHTTP(streamResp, streamReq)
	if streamResp.Code != http.StatusOK {
		t.Fatalf("stream status=%d body=%s", streamResp.Code, streamResp.Body.String())
	}
	if backendTwoStreams != 1 {
		t.Fatalf("stream was not routed by target header, count=%d", backendTwoStreams)
	}
}
