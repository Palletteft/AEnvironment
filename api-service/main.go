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
	qps int64
	// Token cache configuration
	tokenEnabled         bool
	tokenCacheMaxEntries int
	tokenCacheTTLMinutes int
	cleanupInterval      string
	buildBotPort         int
	buildBotDockerPort   int
)

func defaultBackendAddr() string {
	if appconfig.IsInLive() {
		return "https://compass.llm.shopee.io/aenv-envhub/"
	}
	return "https://compass.llm.test.shopee.io/aenv-envhub/"
}

func init() {
	pflag.Int64Var(&qps, "qps", int64(100), "total qps limit")
	pflag.BoolVar(&tokenEnabled, "token-enabled", false, "token validate enabled")
	pflag.IntVar(&tokenCacheMaxEntries, "token-cache-max-entries", 1000, "Maximum number of token cache entries (default 1000)")
	pflag.IntVar(&tokenCacheTTLMinutes, "token-cache-ttl-minutes", 1, "Token cache TTL in minutes (default 1)")

	pflag.StringVar(&cleanupInterval, "cleanup-interval", "5m", "Cleanup service interval (e.g., 5m, 1h)")
	pflag.IntVar(&buildBotPort, "build-bot-port", 0, "Build-bot worker HTTP port override")
	pflag.IntVar(&buildBotDockerPort, "build-bot-docker-port", 0, "Build-bot Docker daemon port override for pooled local backend")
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

	// Initialize config center and data access layer
	appconfig.Init(constants.ConfigGroup, constants.ConfigProject, constants.ConfigEnvNamespaces)
	if err := dal.Init(); err != nil {
		log.Fatalf("Failed to initialize dal: %v", err)
	}

	// Redis client from config center
	var redisClient *service.RedisClient
	if dalredis.Client != nil {
		redisClient = service.NewRedisClient(dalredis.Client)
	}

	// Sandbox config from config center
	var sbAPIKey, sbAPIURL string
	if appconfig.AppCf.SandboxConfig != nil {
		sbAPIKey = appconfig.AppCf.SandboxConfig.APIKey
		sbAPIURL = appconfig.AppCf.SandboxConfig.APIURL
	}

	// Backend addr from config center, with env-aware default
	backendAddr := defaultBackendAddr()
	if appconfig.AppCf.BackendConfig != nil && appconfig.AppCf.BackendConfig.Addr != "" {
		backendAddr = appconfig.AppCf.BackendConfig.Addr
	}

	ttl := time.Duration(tokenCacheTTLMinutes) * time.Minute
	backendClient, err := service.NewBackendClient(backendAddr, tokenCacheMaxEntries, ttl)
	if err != nil {
		log.Fatalf("Failed to create backend client: %v", err)
	}

	// Build service registry: register all available backends
	serviceRegistry := service.NewEnvInstanceServiceRegistry()
	buildBotServiceRegistry := service.NewEnvInstanceServiceRegistry()
	buildBotCleanupRegistry := service.NewEnvInstanceServiceRegistry()

	// sandbox backend (always available via config center)
	var sandboxRegistry *service.SandboxRegistry
	var sandboxTemplateController *controller.SandboxTemplateController
	{
		var sandboxStore service.SandboxStore
		if redisClient != nil {
			sandboxStore = service.NewRedisSandboxStore(redisClient.Client())
		} else {
			sandboxStore = service.NewMemorySandboxStore()
		}
		sandboxSvc := service.NewSandboxEnvInstanceService(sbAPIKey, sbAPIURL, sandboxStore)
		serviceRegistry.Register("sandbox", sandboxSvc)
		buildBotServiceRegistry.Register("sandbox", sandboxSvc)
		sandboxRegistry = sandboxSvc.Registry
		sandboxTemplateController = controller.NewSandboxTemplateController(
			service.NewSandboxTemplateService(sbAPIKey, sbAPIURL),
		)
	}

	// k8s / standard / faas backends require schedule addr from config center
	var envServiceController *controller.EnvServiceController
	if appconfig.AppCf.ScheduleConfig != nil && appconfig.AppCf.ScheduleConfig.Addr != "" {
		scheduleAddr := appconfig.AppCf.ScheduleConfig.Addr
		k8sClient := service.NewScheduleClient(scheduleAddr)
		serviceRegistry.Register("k8s", k8sClient)
		buildBotServiceRegistry.Register("k8s", k8sClient)
		envServiceController = controller.NewEnvServiceController(k8sClient, backendClient, redisClient)

		standardClient := service.NewEnvInstanceClient(scheduleAddr)
		faasClient := service.NewFaaSClient(scheduleAddr)
		serviceRegistry.Register("standard", standardClient)
		serviceRegistry.Register("faas", faasClient)
		buildBotServiceRegistry.Register("standard", standardClient)
		buildBotServiceRegistry.Register("faas", faasClient)
	}

	// local backend (always available)
	serviceRegistry.Register("local", service.NewDockerEnvInstanceService())
	dockerHosts := appconfig.BuildBotDockerHosts(buildBotDockerPort)
	buildBotLocalService := service.NewDockerEnvInstanceServiceWithHosts(dockerHosts)
	buildBotServiceRegistry.Register("local", buildBotLocalService)
	buildBotCleanupRegistry.Register("build-bot-local", buildBotLocalService)

	envInstanceController := controller.NewEnvInstanceController(serviceRegistry, backendClient, redisClient, sandboxRegistry)
	buildBotEnvInstanceController := controller.NewEnvInstanceController(buildBotServiceRegistry, backendClient, redisClient, sandboxRegistry)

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
	mainRouter.POST("/sandbox-template",
		middleware.AuthTokenMiddleware(tokenEnabled, backendClient),
		middleware.RateLimit(qps),
		sandboxTemplateController.Create)
	mainRouter.GET("/sandbox-template/:name",
		middleware.AuthTokenMiddleware(tokenEnabled, backendClient),
		sandboxTemplateController.Get)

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

	buildBotTargets := appconfig.BuildBotHTTPTargets(buildBotPort)
	log.Printf("build-bot proxy target pool loaded: %d target(s)", len(buildBotTargets))
	buildBotProxy := controller.NewBuildBotProxy(buildBotTargets)
	buildBotGroup := mainRouter.Group("/build-bot",
		middleware.AuthTokenMiddleware(tokenEnabled, backendClient),
		middleware.RateLimit(qps))
	buildBotProxy.RegisterRoutes(buildBotGroup)
	buildBotEnvGroup := mainRouter.Group("/build-bot/env-instance")
	buildBotEnvGroup.POST("",
		middleware.AuthTokenMiddleware(tokenEnabled, backendClient),
		middleware.InstanceLimitMiddleware(redisClient),
		middleware.RateLimit(qps),
		buildBotEnvInstanceController.CreateEnvInstance)
	buildBotEnvGroup.GET("/:id/list", middleware.AuthTokenMiddleware(tokenEnabled, backendClient), buildBotEnvInstanceController.ListEnvInstances)
	buildBotEnvGroup.GET("/:id", middleware.AuthTokenMiddleware(tokenEnabled, backendClient), buildBotEnvInstanceController.GetEnvInstance)
	buildBotEnvGroup.DELETE("/:id", middleware.AuthTokenMiddleware(tokenEnabled, backendClient), buildBotEnvInstanceController.DeleteEnvInstance)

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
	cleanManager := service.NewAEnvCleanManager(serviceRegistry, interval).
		WithMetrics(middleware.IncrementCleanupSuccess, middleware.IncrementCleanupFailure)
	go cleanManager.Start()
	defer cleanManager.Stop()
	buildBotCleanManager := service.NewAEnvCleanManager(buildBotCleanupRegistry, interval).
		WithMetrics(middleware.IncrementCleanupSuccess, middleware.IncrementCleanupFailure)
	go buildBotCleanManager.Start()
	defer buildBotCleanManager.Stop()

	// Block main goroutine
	select {}
}
