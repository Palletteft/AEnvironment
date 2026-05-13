package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"build_bot/api"
	"build_bot/worker"
)

func main() {
	port := flag.Int("port", 8089, "HTTP server port")
	workers := flag.Int("workers", 10, "Number of concurrent build workers")
	workDir := flag.String("work-dir", "./workspace", "Working directory for builds")
	storeDir := flag.String("store-dir", "./tasks", "Directory to persist task state")
	envhubBase := flag.String("envhub", "https://compass.llm.test.shopee.io/aenv-envhub", "Envhub backend base URL (e.g. http://envhub.internal), leave empty to use direct HTTP download")
	pipelineAPIKey := flag.String("pipeline-api-key", "", "API key for envhub pipeline endpoints (X-Api-Key header)")
	taskTimeout := flag.Duration("task-timeout", 90*time.Minute, "Max duration for a single build task, 0 means no timeout")
	sandboxAPIKey := flag.String("sandbox-api-key", os.Getenv("SANDBOX_API_KEY"), "Agent Sandbox API key for auto template creation")
	sandboxAPIURL := flag.String("sandbox-api-url", os.Getenv("SANDBOX_API_URL"), "Agent Sandbox API URL for auto template creation")
	cosignCommand := flag.String("cosign-command", worker.DefaultCosignCommand, "Command used to sign built Docker images")
	cosignKey := flag.String("cosign-key", worker.DefaultCosignKey, "KMS key used by cosign when signing built Docker images")
	diskSoftPercent := flag.Int("disk-soft-percent", worker.DefaultGCConfig().DiskSoftPercent, "Disk usage percent that pauses starting queued builds")
	diskHardPercent := flag.Int("disk-hard-percent", worker.DefaultGCConfig().DiskHardPercent, "Disk usage percent that rejects new build triggers")
	diskResumePercent := flag.Int("disk-resume-percent", worker.DefaultGCConfig().DiskResumePercent, "Disk usage percent below which queued builds can resume")
	postBuildGCPercent := flag.Int("post-build-gc-percent", worker.DefaultGCConfig().PostBuildGCPercent, "Disk usage percent that triggers pool-local GC after a Docker pool becomes idle")
	gcInterval := flag.Duration("gc-interval", worker.DefaultGCConfig().GCInterval, "Interval for central Docker GC checks")
	gcIdleFor := flag.Duration("gc-idle-for", worker.DefaultGCConfig().GCIdleFor, "Minimum idle time before non-emergency Docker GC")
	gcTargetPercent := flag.Int("gc-target-percent", worker.DefaultGCConfig().GCTargetPercent, "Target disk usage percent used to calculate Docker builder cache keep-storage")
	dockerPoolsJSON := flag.String("docker-pools-json", "", "JSON array of Docker pool configs: [{\"id\":\"pool-1\",\"socket\":\"unix:///run/aenv-docker/docker-1.sock\",\"work_dir\":\"/data/build-bot/pools/1/workspace\",\"home_dir\":\"/data/build-bot/pools/1/home\",\"workers\":8}]")
	flag.Parse()

	if err := os.MkdirAll(*workDir, 0755); err != nil {
		log.Fatalf("Failed to create work dir: %v", err)
	}

	options := []worker.PoolOption{
		worker.WithImageSigner(worker.NewCosignImageSigner(*cosignCommand, *cosignKey)),
	}
	if *sandboxAPIKey != "" {
		options = append(options, worker.WithAutoSandboxTemplateManager(worker.NewSDKSandboxTemplateManager(*sandboxAPIKey, *sandboxAPIURL)))
	} else {
		log.Printf("warn: sandbox API key not configured; auto template creation will fail for envs without deploy_config.sandbox_template")
	}
	if *dockerPoolsJSON != "" {
		dockerPools, err := worker.ParseDockerPoolsJSON(*dockerPoolsJSON)
		if err != nil {
			log.Fatalf("Invalid docker pools config: %v", err)
		}
		options = append(options, worker.WithDockerPools(dockerPools))
	}

	gcConfig := worker.DefaultGCConfig()
	gcConfig.DiskSoftPercent = *diskSoftPercent
	gcConfig.DiskHardPercent = *diskHardPercent
	gcConfig.DiskResumePercent = *diskResumePercent
	gcConfig.PostBuildGCPercent = *postBuildGCPercent
	gcConfig.GCInterval = *gcInterval
	gcConfig.GCIdleFor = *gcIdleFor
	gcConfig.GCTargetPercent = *gcTargetPercent

	pool := worker.NewPoolWithGCConfig(*workers, *workDir, *storeDir, *envhubBase, *pipelineAPIKey, *taskTimeout, gcConfig, options...)
	pool.Start()

	server := api.NewServer(pool, *port)

	go func() {
		if err := server.Start(); err != nil {
			log.Fatalf("Server error: %v", err)
		}
	}()

	fmt.Printf("Build Bot started on :%d with %d workers\n", *port, *workers)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig

	fmt.Println("Shutting down...")
	pool.Stop()
}
