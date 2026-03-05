package service

import (
	"bytes"
	"fmt"
	"net/http"
	"time"

	"envhub/models"
)

// ToolsDiscoveryTrigger triggers tools discovery on the api-service side.
type ToolsDiscoveryTrigger interface {
	Trigger(env *models.Env)
}

// APIServiceToolsTrigger calls api-service POST /env/:name/:version/tools.
type APIServiceToolsTrigger struct {
	apiServiceAddr string
	httpClient     *http.Client
}

func NewAPIServiceToolsTrigger(apiServiceAddr string) *APIServiceToolsTrigger {
	return &APIServiceToolsTrigger{
		apiServiceAddr: apiServiceAddr,
		httpClient:     &http.Client{Timeout: 10 * time.Second},
	}
}

func (t *APIServiceToolsTrigger) Trigger(env *models.Env) {
	url := fmt.Sprintf("%s/env/%s/%s/tools", t.apiServiceAddr, env.Name, env.Version)
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader([]byte("{}")))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.httpClient.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
}
