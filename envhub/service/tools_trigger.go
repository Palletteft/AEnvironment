package service

import (
	"bytes"
	"fmt"
	"log"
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
	envKey := fmt.Sprintf("%s@%s", env.Name, env.Version)
	url := fmt.Sprintf("%s/env/%s/%s/tools", t.apiServiceAddr, env.Name, env.Version)

	const maxRetries = 3
	var lastErr error

	for attempt := 0; attempt < maxRetries; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt*2) * time.Second)
		}

		req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader([]byte("{}")))
		if err != nil {
			log.Printf("tools trigger [%s]: failed to create request: %v", envKey, err)
			return
		}
		req.Header.Set("Content-Type", "application/json")

		resp, err := t.httpClient.Do(req)
		if err != nil {
			lastErr = err
			log.Printf("tools trigger [%s]: attempt %d/%d failed: %v", envKey, attempt+1, maxRetries, err)
			continue
		}
		resp.Body.Close()

		if resp.StatusCode == http.StatusOK {
			log.Printf("tools trigger [%s]: triggered successfully", envKey)
			return
		}
		lastErr = fmt.Errorf("status %d", resp.StatusCode)
		log.Printf("tools trigger [%s]: attempt %d/%d got status %d", envKey, attempt+1, maxRetries, resp.StatusCode)
	}

	log.Printf("tools trigger [%s]: all %d retries failed: %v", envKey, maxRetries, lastErr)
}
