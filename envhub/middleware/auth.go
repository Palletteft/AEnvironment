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

package middleware

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"

	"envhub/config"
	"envhub/service"
)

func compassBaseURL() string {
	if v := os.Getenv("COMPASS_BASE_URL"); v != "" {
		return v
	}
	return "https://compass.llm.test.shopee.io"
}

// AuthMiddleware validates the request against Compass SSO by forwarding
// Cookie and Authorization headers to /api/v1/auth/info.
// Requests carrying a matching X-Api-Key header (from config.AppCf.PipelineAPIKey)
// are allowed through without SSO validation (for service-to-service calls).
func AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if apiKey := config.AppCf.AEnvConfig.ServiceAPIKey; apiKey != "" && c.GetHeader("X-Api-Key") == apiKey {
			c.Next()
			return
		}

		// CLI token issued by /auth/cli-callback after SSO login.
		if cliToken := c.GetHeader("X-Cli-Token"); cliToken != "" {
			if _, ok := service.GlobalCliTokenStore.Lookup(cliToken); ok {
				c.Next()
				return
			}
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "cli token expired or invalid, please run `aenv login` again"})
			return
		}

		authURL := fmt.Sprintf("%s/api/v1/auth/info", compassBaseURL())

		req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, authURL, nil)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"message": "failed to build auth request"})
			return
		}

		// Forward Cookie and Authorization so Compass SSO can identify the caller.
		if cookie := c.GetHeader("Cookie"); cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		if auth := c.GetHeader("Authorization"); auth != "" {
			req.Header.Set("Authorization", auth)
		}

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"message": "failed to reach auth service"})
			return
		}
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusUnauthorized {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "unauthorized"})
			return
		}
		if resp.StatusCode != http.StatusOK {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "auth check failed"})
			return
		}

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"message": "failed to read auth response"})
			return
		}

		var result struct {
			Data struct {
				User interface{} `json:"user"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &result); err != nil || result.Data.User == nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "unauthorized"})
			return
		}

		c.Next()
	}
}
