// main.go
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

package main

import (
	"log"
	"net/http"
	"time"

	appconfig "api-service/config"
	"api-service/constants"
	"api-service/controller"
	"api-service/dal"
	dalredis "api-service/dal/redis"
	"api-service/middleware"
	"api-service/service"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/spf13/pflag"
)

var (
	scheduleAddr  string
	scheduleType  string
	backendAddr   string
	redisAddr     string
	redisPassword string
	qps           int64
	// Token cache configuration
	tokenEnabled         bool
	tokenCacheMaxEntries int
	tokenCacheTTLMinutes int
	cleanupInterval      string
	// Sandbox configuration
	sandboxAPIKey string
	sandboxAPIURL string
	// Config center
	useConfigCenter bool
)

func init() {
	pflag.StringVar(&scheduleAddr, "schedule-addr", "", "Meta service address (host:port)")
	pflag.StringVar(&scheduleType, "schedule-type", "sandbox", "sandbox service schedule type, currently only 'k8s', 'standard' support")
	pflag.StringVar(&backendAddr, "backend-addr", "https://compass.llm.test.shopee.io/aenv-envhub/", "backend service address (host:port)")

	pflag.Int64Var(&qps, "qps", int64(100), "total qps limit")
	pflag.BoolVar(&tokenEnabled, "token-enabled", false, "token validate enabled")
	pflag.IntVar(&tokenCacheMaxEntries, "token-cache-max-entries", 1000, "Maximum number of token cache entries (default 1000)")
	pflag.IntVar(&tokenCacheTTLMinutes, "token-cache-ttl-minutes", 1, "Token cache TTL in minutes (default 1)")

	pflag.StringVar(&redisAddr, "redis-addr", "", "Redis address (host:port)")
	pflag.StringVar(&redisPassword, "redis-password", "", "Redis password")
	pflag.StringVar(&cleanupInterval, "cleanup-interval", "5m", "Cleanup service interval (e.g., 5m, 1h)")

	pflag.StringVar(&sandboxAPIKey, "sandbox-api-key", "", "Sandbox API key (required when schedule-type=sandbox)")
	pflag.StringVar(&sandboxAPIURL, "sandbox-api-url", "", "Sandbox API URL (optional, uses SDK default if empty)")
	pflag.BoolVar(&useConfigCenter, "use-config-center", false, "Load configuration from config center instead of flags")
}

func healthChecker(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"status": "healthy",
	})
}

func main() {
	pflag.Parse()

	// Main routing engine
	gin.SetMode(gin.ReleaseMode)
	mainRouter := gin.New()
	mainRouter.Use(gin.Recovery())

	// Register global metrics middleware
	mainRouter.Use(middleware.MetricsMiddleware())

	// Initialize logger
	logger := middleware.InitLogger("")
	defer func() {
		if err := logger.Sync(); err != nil {
			log.Printf("Failed to sync logger: %v", err)
		}
	}()
	mainRouter.Use(middleware.LoggingMiddleware(logger))

	// Initialize config center if enabled
	if useConfigCenter {
		appconfig.Init(constants.ConfigGroup, constants.ConfigProject, constants.ConfigEnvNamespaces)
		if err := dal.Init(); err != nil {
			log.Fatalf("Failed to initialize dal: %v", err)
		}
	}

	// Initialize Redis client: prefer config center, fall back to flags
	var redisClient *service.RedisClient
	if useConfigCenter && dalredis.Client != nil {
		redisClient = service.NewRedisClient(dalredis.Client)
	} else if redisAddr != "" {
		redisClient = service.InitRedis(redisAddr, redisPassword)
	}

	// Resolve sandbox config: prefer config center, fall back to flags
	sbAPIKey := sandboxAPIKey
	sbAPIURL := sandboxAPIURL
	if useConfigCenter && appconfig.AppCf.SandboxConfig != nil {
		if appconfig.AppCf.SandboxConfig.APIKey != "" {
			sbAPIKey = appconfig.AppCf.SandboxConfig.APIKey
		}
		if appconfig.AppCf.SandboxConfig.APIURL != "" {
			sbAPIURL = appconfig.AppCf.SandboxConfig.APIURL
		}
	}

	// Resolve backend addr: prefer config center, fall back to flags
	resolvedBackendAddr := backendAddr
	if useConfigCenter && appconfig.AppCf.BackendConfig != nil && appconfig.AppCf.BackendConfig.Addr != "" {
		resolvedBackendAddr = appconfig.AppCf.BackendConfig.Addr
	}

	ttl := time.Duration(tokenCacheTTLMinutes) * time.Minute
	backendClient, err := service.NewBackendClient(resolvedBackendAddr, tokenCacheMaxEntries, ttl)
	if err != nil {
		log.Fatalf("Failed to create backend client: %v", err)
	}

	var scheduleClient service.EnvInstanceService
	var envServiceController *controller.EnvServiceController
	var sandboxRegistry *service.SandboxRegistry
	switch scheduleType {
	case "k8s":
		scheduleClient = service.NewScheduleClient(scheduleAddr)
		envServiceController = controller.NewEnvServiceController(scheduleClient, backendClient, redisClient)
	case "standard":
		scheduleClient = service.NewEnvInstanceClient(scheduleAddr)
	case "faas":
		scheduleClient = service.NewFaaSClient(scheduleAddr)
	case "local":
		scheduleClient = service.NewDockerEnvInstanceService()
	case "sandbox":
		var sandboxStore service.SandboxStore
		if redisClient != nil {
			sandboxStore = service.NewRedisSandboxStore(redisClient.Client())
		} else {
			sandboxStore = service.NewMemorySandboxStore()
		}
		sandboxSvc := service.NewSandboxEnvInstanceService(sbAPIKey, sbAPIURL, sandboxStore)
		scheduleClient = sandboxSvc
		sandboxRegistry = sandboxSvc.Registry
	default:
		log.Fatalf("unsupported schedule type: %v", scheduleType)
	}

	envInstanceController := controller.NewEnvInstanceController(scheduleClient, backendClient, redisClient)

	// Main route configuration
	mainRouter.POST("/env-instance",
		middleware.AuthTokenMiddleware(tokenEnabled, backendClient),
		middleware.InstanceLimitMiddleware(redisClient),
		middleware.RateLimit(qps),
		envInstanceController.CreateEnvInstance)
	mainRouter.GET("/env-instance/:id/list", middleware.AuthTokenMiddleware(tokenEnabled, backendClient), envInstanceController.ListEnvInstances)
	mainRouter.GET("/env-instance/:id", middleware.AuthTokenMiddleware(tokenEnabled, backendClient), envInstanceController.GetEnvInstance)
	mainRouter.DELETE("/env-instance/:id", middleware.AuthTokenMiddleware(tokenEnabled, backendClient), envInstanceController.DeleteEnvInstance)
	mainRouter.POST("/env/:name/:version/tools", envInstanceController.DiscoverTools)

	// Service routes
	if envServiceController != nil {
		mainRouter.POST("/env-service",
			middleware.AuthTokenMiddleware(tokenEnabled, backendClient),
			middleware.RateLimit(qps),
			envServiceController.CreateEnvService)
		mainRouter.GET("/env-service/:id/list", middleware.AuthTokenMiddleware(tokenEnabled, backendClient), envServiceController.ListEnvServices)
		mainRouter.GET("/env-service/:id", middleware.AuthTokenMiddleware(tokenEnabled, backendClient), envServiceController.GetEnvService)
		mainRouter.DELETE("/env-service/:id", middleware.AuthTokenMiddleware(tokenEnabled, backendClient), envServiceController.DeleteEnvService)
		mainRouter.PUT("/env-service/:id", middleware.AuthTokenMiddleware(tokenEnabled, backendClient), envServiceController.UpdateEnvService)
	}

	mainRouter.GET("/health", healthChecker)
	mainRouter.GET("/metrics", gin.WrapH(promhttp.Handler()))

	// MCP dedicated routing engine
	mcpLogger := middleware.InitLogger("./log/api-service-mcp.log")
	mcpRouter := gin.New()
	mcpRouter.Use(gin.Recovery())
	mcpRouter.Use(middleware.LoggingMiddleware(mcpLogger))
	mcpGroup := mcpRouter.Group("/")
	controller.NewMCPGateway(mcpGroup, sandboxRegistry)

	// Start two services
	go func() {
		port := ":8080"
		log.Printf("main-router listening on port %s", port)
		if err := mainRouter.Run(port); err != nil {
			log.Fatalf("Failed to start main server: %v", err)
		}
	}()

	go func() {
		if err := mcpRouter.Run(":8081"); err != nil {
			log.Fatalf("Failed to start MCP server: %v", err)
		}
	}()

	// clean expired env instance
	interval, err := time.ParseDuration(cleanupInterval)
	if err != nil {
		log.Fatalf("Invalid cleanup interval: %v", err)
	}
	cleanManager := service.NewAEnvCleanManager(scheduleClient, interval).
		WithMetrics(middleware.IncrementCleanupSuccess, middleware.IncrementCleanupFailure)
	go cleanManager.Start()
	defer cleanManager.Stop()

	// Block main goroutine
	select {}
}
