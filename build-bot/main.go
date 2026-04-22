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
	flag.Parse()

	if err := os.MkdirAll(*workDir, 0755); err != nil {
		log.Fatalf("Failed to create work dir: %v", err)
	}

	pool := worker.NewPool(*workers, *workDir, *storeDir, *envhubBase, *pipelineAPIKey, *taskTimeout)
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
