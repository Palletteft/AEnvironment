package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strconv"
	"time"

	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
)

type configFile struct {
	Sandbox struct {
		APIKey string `json:"api_key"`
		APIURL string `json:"api_url"`
	} `json:"sandbox"`
}

func main() {
	template := flag.String("template", "base", "Sandbox template name")
	timeout := flag.Int("timeout", 3600, "Sandbox timeout in seconds")
	apiKeyFlag := flag.String("api-key", "", "Sandbox API key (overrides env/config)")
	apiURLFlag := flag.String("api-url", "", "Sandbox API URL (overrides env/config)")
	configPath := flag.String("config", "config.json", "Path to config.json for sandbox credentials fallback")
	zone := flag.String("zone", "", "Optional live zone: seatw or latam")
	flag.Parse()

	apiKey, apiURL, err := resolveCredentials(*apiKeyFlag, *apiURLFlag, *configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to resolve sandbox credentials: %v\n", err)
		os.Exit(1)
	}

	conn := sandbox.ConnectionConfig{
		APIKey: apiKey,
		APIURL: apiURL,
	}
	if *zone != "" {
		conn.Zone = sandbox.Zone(*zone)
	}

	ctx := context.Background()
	sb, err := sandbox.NewSandbox(ctx, sandbox.CreateOpts{
		Template: *template,
		Timeout:  *timeout,
		Metadata: map[string]string{
			"purpose":                   "ttl-demo",
			"created_by":                "create_sandbox_timeout_example.go",
			"requested_timeout_seconds": strconv.Itoa(*timeout),
			"created_at":                time.Now().UTC().Format(time.RFC3339),
		},
		ConnectionConfig: conn,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to create sandbox: %v\n", err)
		os.Exit(1)
	}

	info, err := sb.GetInfo()
	if err != nil {
		fmt.Fprintf(os.Stderr, "sandbox created, but failed to fetch sandbox info: %v\n", err)
		os.Exit(1)
	}

	output := map[string]any{
		"sandbox_id":       info.SandboxID,
		"template":         info.TemplateID,
		"state":            info.State,
		"started_at":       info.StartedAt.Format(time.RFC3339),
		"end_at":           info.EndAt.Format(time.RFC3339),
		"duration_seconds": int(info.EndAt.Sub(info.StartedAt).Seconds()),
		"metadata":         info.Metadata,
		"api_url":          apiURL,
		"note":             "sandbox is left running intentionally so you can inspect it in the sandbox UI",
	}

	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(output); err != nil {
		fmt.Fprintf(os.Stderr, "failed to print output: %v\n", err)
		os.Exit(1)
	}
}

func resolveCredentials(apiKeyFlag string, apiURLFlag string, configPath string) (string, string, error) {
	apiKey := firstNonEmpty(apiKeyFlag, os.Getenv("SANDBOX_API_KEY"))
	apiURL := firstNonEmpty(apiURLFlag, os.Getenv("SANDBOX_API_URL"))
	if apiKey != "" {
		return apiKey, apiURL, nil
	}

	cfg, err := loadConfig(configPath)
	if err != nil {
		return "", "", err
	}

	apiKey = firstNonEmpty(apiKey, cfg.Sandbox.APIKey)
	apiURL = firstNonEmpty(apiURL, cfg.Sandbox.APIURL)
	if apiKey == "" {
		return "", "", fmt.Errorf("missing sandbox api_key")
	}
	return apiKey, apiURL, nil
}

func loadConfig(path string) (*configFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var cfg configFile
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
