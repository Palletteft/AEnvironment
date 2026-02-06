package service

import (
	"api-service/models"
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	backend "envhub/models"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
)

type DockerEnvInstanceService struct {
	dockerClient *client.Client
	instances    map[string]*models.EnvInstance
	mu           sync.RWMutex
}

func NewDockerEnvInstanceService() EnvInstanceService {
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation(), client.WithHost("tcp://10.130.44.146:2375"))
	if err != nil {
		log.Fatal(err)
		//return nil, fmt.Errorf("failed to create docker client: %v", err)
	}

	return &DockerEnvInstanceService{
		dockerClient: cli,
		instances:    make(map[string]*models.EnvInstance),
	}
}

func (d *DockerEnvInstanceService) CreateEnvInstance(req *backend.Env) (*models.EnvInstance, error) {
	ctx := context.Background()

	image := req.GetImage()
	if image == "" {
		return nil, fmt.Errorf("no docker image found in env artifacts")
	}

	containerName := fmt.Sprintf("aenv-%s-%d", req.Name, time.Now().Unix())

	config := &container.Config{
		Image: image,
	}

	hostConfig := &container.HostConfig{
		AutoRemove: false,
	}

	memory := req.GetMemory()
	if memory != "" {
		memoryBytes, err := parseMemory(memory)
		if err == nil && memoryBytes >= 6*1024*1024 {
			hostConfig.Resources.Memory = memoryBytes
		} else if err == nil {
			log.Printf("Warning: memory limit %d bytes is too low (minimum 6MB), skipping memory limit", memoryBytes)
		}
	}

	cpu := req.GetCPU()
	if cpu != "" {
		cpuQuota, err := parseCPU(cpu)
		if err == nil && cpuQuota > 0 {
			hostConfig.Resources.CPUQuota = cpuQuota
			hostConfig.Resources.CPUPeriod = 100000
		}
	}

	networkingConfig := &network.NetworkingConfig{}

	resp, err := d.dockerClient.ContainerCreate(ctx, config, hostConfig, networkingConfig, nil, containerName)
	if err != nil {
		return nil, fmt.Errorf("failed to create container: %v", err)
	}

	if err := d.dockerClient.ContainerStart(ctx, resp.ID, types.ContainerStartOptions{}); err != nil {
		return nil, fmt.Errorf("failed to start container: %v", err)
	}

	containerJSON, err := d.dockerClient.ContainerInspect(ctx, resp.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect container: %v", err)
	}

	containerIP := containerJSON.NetworkSettings.IPAddress
	if containerIP == "" && len(containerJSON.NetworkSettings.Networks) > 0 {
		for _, network := range containerJSON.NetworkSettings.Networks {
			containerIP = network.IPAddress
			break
		}
	}

	accessIP := containerIP
	if accessIP == "" {
		accessIP = "127.0.0.1"
	}

	instance := models.NewEnvInstanceWithStatus(
		resp.ID,
		req,
		models.EnvInstanceStatusRunning,
		accessIP,
	)

	d.mu.Lock()
	d.instances[resp.ID] = instance
	d.mu.Unlock()

	log.Printf("Created container %s (ID: %s) with image %s\n  Container IP: %s\n  Access IP: %s\n  Access URL: http://%s:8081",
		containerName, resp.ID, image, containerIP, accessIP, accessIP)

	return instance, nil
}

func (d *DockerEnvInstanceService) GetEnvInstance(id string) (*models.EnvInstance, error) {
	d.mu.RLock()
	instance, exists := d.instances[id]
	d.mu.RUnlock()

	if !exists {
		return nil, fmt.Errorf("instance %s not found", id)
	}

	ctx := context.Background()
	containerJSON, err := d.dockerClient.ContainerInspect(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect container: %v", err)
	}

	if containerJSON.State.Running {
		instance.UpdateStatus(models.EnvInstanceStatusRunning)
	} else if containerJSON.State.Status == "exited" {
		instance.UpdateStatus(models.EnvInstanceStatusTerminated)
	} else {
		instance.UpdateStatus(models.EnvInstanceStatusFailed)
	}

	return instance, nil
}

func (d *DockerEnvInstanceService) DeleteEnvInstance(id string) error {
	ctx := context.Background()

	timeout := 10
	if err := d.dockerClient.ContainerStop(ctx, id, container.StopOptions{Timeout: &timeout}); err != nil {
		log.Printf("Warning: failed to stop container %s: %v", id, err)
	}

	if err := d.dockerClient.ContainerRemove(ctx, id, types.ContainerRemoveOptions{Force: true}); err != nil {
		return fmt.Errorf("failed to remove container: %v", err)
	}

	d.mu.Lock()
	delete(d.instances, id)
	d.mu.Unlock()

	log.Printf("Deleted container %s", id)

	return nil
}

func (d *DockerEnvInstanceService) ListEnvInstances(envName string) ([]*models.EnvInstance, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	var result []*models.EnvInstance
	for _, instance := range d.instances {
		if envName == "" || instance.Env.Name == envName {
			result = append(result, instance)
		}
	}

	return result, nil
}

func (d *DockerEnvInstanceService) Warmup(req *backend.Env) error {
	ctx := context.Background()
	image := req.GetImage()
	if image == "" {
		return fmt.Errorf("no docker image found in env artifacts")
	}

	log.Printf("Pulling image %s for warmup", image)
	_, err := d.dockerClient.ImagePull(ctx, image, types.ImagePullOptions{})
	if err != nil {
		return fmt.Errorf("failed to pull image: %v", err)
	}

	log.Printf("Successfully pulled image %s", image)
	return nil
}

func (d *DockerEnvInstanceService) Cleanup() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	ctx := context.Background()
	var errors []error

	timeout := 10
	for id := range d.instances {
		if err := d.dockerClient.ContainerStop(ctx, id, container.StopOptions{Timeout: &timeout}); err != nil {
			errors = append(errors, fmt.Errorf("failed to stop container %s: %v", id, err))
			continue
		}

		if err := d.dockerClient.ContainerRemove(ctx, id, types.ContainerRemoveOptions{Force: true}); err != nil {
			errors = append(errors, fmt.Errorf("failed to remove container %s: %v", id, err))
		}
	}

	d.instances = make(map[string]*models.EnvInstance)

	if len(errors) > 0 {
		return fmt.Errorf("cleanup completed with errors: %v", errors)
	}

	log.Printf("Cleanup completed successfully")
	return nil
}

func parseMemory(memStr string) (int64, error) {
	if memStr == "" {
		return 0, fmt.Errorf("empty memory string")
	}

	var multiplier int64 = 1
	numStr := memStr

	if len(memStr) > 0 {
		lastChar := memStr[len(memStr)-1]
		switch lastChar {
		case 'G', 'g':
			multiplier = 1024 * 1024 * 1024
			numStr = memStr[:len(memStr)-1]
		case 'M', 'm':
			multiplier = 1024 * 1024
			numStr = memStr[:len(memStr)-1]
		case 'K', 'k':
			multiplier = 1024
			numStr = memStr[:len(memStr)-1]
		case 'B', 'b':
			multiplier = 1
			numStr = memStr[:len(memStr)-1]
		}
	}

	var num int64
	_, err := fmt.Sscanf(numStr, "%d", &num)
	if err != nil {
		return 0, fmt.Errorf("failed to parse memory value '%s': %v", memStr, err)
	}

	if num <= 0 {
		return 0, fmt.Errorf("memory value must be positive, got %d", num)
	}

	result := num * multiplier
	return result, nil
}

func parseCPU(cpuStr string) (int64, error) {
	var num float64
	numStr := cpuStr

	if len(cpuStr) > 0 && (cpuStr[len(cpuStr)-1] == 'C' || cpuStr[len(cpuStr)-1] == 'c') {
		numStr = cpuStr[:len(cpuStr)-1]
	}

	_, err := fmt.Sscanf(numStr, "%f", &num)
	if err != nil {
		return 0, err
	}

	return int64(num * 100000), nil
}
