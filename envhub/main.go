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
	"envhub/clients"
	"envhub/config"
	"envhub/constant"
	"envhub/dal"
	log "envhub/logger"
	"envhub/tracing"
	"envhub/utils/common"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/spf13/pflag"

	"envhub/controller"
	"envhub/middleware"
	"envhub/models"
	"envhub/service"
)

var (
	serverPort  int
	metricsPort int

	storageBackend string

	templateId     string
	callbackURL    string
	apiServiceAddr string
	logDirOverride string
)

func defaultAPIServiceAddr() string {
	if common.IsInLive() {
		return "https://compass.llm.shopee.io/aenv-api-service"
	}
	return "https://compass.llm.test.shopee.io/aenv-api-service"
}

func init() {
	pflag.IntVar(&serverPort, "port", 8080, "Server port")
	pflag.IntVar(&metricsPort, "metrics-port", 9091, "Metrics port")
	pflag.StringVar(&storageBackend, "storage-backend", "mysql", "Env storage backend")
	pflag.StringVar(&templateId, "template-id", "", "Template ID for pipeline or workflow (optional)")
	pflag.StringVar(&callbackURL, "callback-url", "", "Callback URL to notify after operation completion (optional)")
	pflag.StringVar(&apiServiceAddr, "api-service-addr", defaultAPIServiceAddr(), "api-service address for tools discovery (optional, e.g. http://localhost:8080)")
	pflag.StringVar(&logDirOverride, "log-dir", "", "Log directory override, defaults to aenv_config.log_dir or /data/log")
}

func main() {
	// Parse command line arguments
	pflag.Parse()

	config.Init()

	logFilePath := resolveLogFilePath()
	err := log.InitLoggerWithFile(logFilePath)
	if err != nil {
		panic(err)
	}
	tracing.Init()

	err = dal.Init()
	if err != nil {
		panic(err)
	}

	//dao.Init()

	// Initialize monitoring metrics
	metrics := models.NewMetrics()
	metricsController := controller.NewMetricsController(metrics)

	// Initialize storage service
	envStorage, err := newEnvStorage(storageBackend)
	if err != nil {
		log.Errorf("Failed to initialize env storage: %v", err)
	}

	// Initialize health checker
	healthChecker := controller.NewEnvStorageHealthChecker(envStorage)

	// Initialize OSS storage with configuration (optional)
	ossConfig := service.LoadOssConfigFromEnv()
	ossStorage, err := service.NewOssStorage(ossConfig)
	if err != nil {
		log.Errorf("Failed to initialize OSS storage: %v", err)
	}
	if ossStorage == nil {
		log.Errorf("OSS storage is not configured, OSS-related features will be disabled")
	}

	var ciTrigger service.CITrigger
	if templateId != "" && callbackURL != "" {
		ciTrigger = clients.ACITrigger{
			TemplateId:  templateId,
			CallbackURL: callbackURL,
		}
	}

	var toolsTrigger service.ToolsDiscoveryTrigger
	if apiServiceAddr != "" {
		toolsTrigger = service.NewAPIServiceToolsTrigger(apiServiceAddr)
	}

	// Initialize controllers
	envController := controller.NewEnvController(envStorage, ossStorage, ciTrigger, toolsTrigger)

	healthController := controller.NewHealthController(metrics, healthChecker)
	dataController := controller.NewDatasourceController()
	// TODO: TokenController needs to be updated to use Redis instead of MetaService
	// tokenController := controller.NewTokenController(service.NewTokenStorage())

	// Start main service
	go func() {
		gin.SetMode(gin.ReleaseMode)
		r := gin.New()
		r.Use(gin.Logger())
		r.Use(gin.Recovery())
		r.Use(middleware.MetricsMiddleware(metrics))
		r.Use(middleware.TraceMiddleware())
		// Initialize logger
		logger := middleware.InitLogger(logFilePath)
		defer func() {
			if err := logger.Sync(); err != nil {
				log.Infof("Failed to sync logger: %v", err)
			}
		}()
		r.Use(middleware.LoggingMiddleware(logger))

		// Register routes
		envController.RegisterEnvRoutes(r)
		dataController.RegisterDataRoutes(r)
		controller.RegisterAuthRoutes(r)
		// TODO: Re-enable token routes when TokenStorage is migrated to Redis
		// tokenController.RegisterTokenRoutes(r)

		// Health check endpoint
		r.GET("/health", healthController.Health)

		// Start main server
		addr := fmt.Sprintf(":%d", serverPort)
		log.Infof("Starting main server on %s with storageBackend %s", addr, storageBackend)
		if err := r.Run(addr); err != nil {
			log.Errorf("Failed to start main server: %v", err)
		}
	}()

	// Start metrics service
	go func() {
		mr := gin.New()
		mr.Use(gin.Recovery())

		// Prometheus metrics endpoint
		mr.GET("/metrics", metricsController.PrometheusHandler())

		// Metrics health check endpoint
		mr.GET("/health", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{
				"status": "metrics server healthy",
			})
		})

		metricsAddr := fmt.Sprintf(":%d", metricsPort)
		log.Infof("Starting metrics server on %s", metricsAddr)
		if err := mr.Run(metricsAddr); err != nil {
			log.Errorf("Failed to start metrics server: %v", err)
		}
	}()

	// Block main goroutine
	select {}
}

func resolveLogFilePath() string {
	logDir := strings.TrimSpace(logDirOverride)
	if logDir == "" {
		if common.Env() == "dev" {
			logDir = constant.DefaultLocalLogDir
		} else {
			logDir = strings.TrimSpace(config.AppCf.AEnvConfig.LogDir)
		}
	}
	if logDir == "" {
		logDir = constant.DefaultLogDir
	}
	return filepath.Join(logDir, constant.DefaultLogFileName)
}

func newEnvStorage(backend string) (service.EnvStorage, error) {
	switch strings.ToLower(backend) {
	case "", "mysql":
		return service.NewMySQLEnvStorage()
	default:
		return nil, fmt.Errorf("unsupported storage backend %s, only mysql is supported", backend)
	}
}
