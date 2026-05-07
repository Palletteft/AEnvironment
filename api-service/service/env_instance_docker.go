package service

import (
	"api-service/models"
	"context"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	backend "envhub/models"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
	"github.com/docker/go-connections/nat"
)

const (
	dockerHostIP   = "10.71.0.123"
	dockerHostPort = "2375"
)

type DockerEnvInstanceService struct {
	dockerHosts   []*dockerTarget
	instances     map[string]*models.EnvInstance
	instanceHosts map[string]*dockerTarget
	mu            sync.RWMutex
	rngMu         sync.Mutex
	rng           *rand.Rand
}

type dockerTarget struct {
	ip     string
	addr   string
	client *client.Client
}

func NewDockerEnvInstanceService() EnvInstanceService {
	return NewDockerEnvInstanceServiceWithHosts(nil)
}

func NewDockerEnvInstanceServiceWithHosts(hosts []string) EnvInstanceService {
	if len(hosts) == 0 {
		hosts = []string{fmt.Sprintf("tcp://%s:%s", dockerHostIP, dockerHostPort)}
	}

	targets := make([]*dockerTarget, 0, len(hosts))
	for _, host := range hosts {
		target, err := newDockerTarget(host)
		if err != nil {
			log.Printf("Skipping invalid Docker host %q: %v", host, err)
			continue
		}
		targets = append(targets, target)
		log.Printf("Docker host addr: %s", target.addr)
	}
	if len(targets) == 0 {
		log.Fatal("no valid Docker hosts configured")
	}

	return &DockerEnvInstanceService{
		dockerHosts:   targets,
		instances:     make(map[string]*models.EnvInstance),
		instanceHosts: make(map[string]*dockerTarget),
		rng:           rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

func newDockerTarget(raw string) (*dockerTarget, error) {
	host, addr, err := normalizeDockerHost(raw)
	if err != nil {
		return nil, err
	}
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation(), client.WithHost(addr))
	if err != nil {
		return nil, err
	}
	return &dockerTarget{
		ip:     host,
		addr:   addr,
		client: cli,
	}, nil
}

func normalizeDockerHost(raw string) (host string, addr string, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", fmt.Errorf("empty Docker host")
	}
	if !strings.Contains(raw, "://") {
		raw = "tcp://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", "", err
	}
	host = parsed.Hostname()
	if host == "" {
		return "", "", fmt.Errorf("missing host")
	}
	port := parsed.Port()
	if port == "" {
		port = dockerHostPort
	}
	return host, "tcp://" + net.JoinHostPort(host, port), nil
}

func (d *DockerEnvInstanceService) nextDockerTarget() *dockerTarget {
	d.rngMu.Lock()
	idx := d.rng.Intn(len(d.dockerHosts))
	d.rngMu.Unlock()
	return d.dockerHosts[idx]
}

func (d *DockerEnvInstanceService) targetForInstance(id string) *dockerTarget {
	d.mu.RLock()
	target := d.instanceHosts[id]
	d.mu.RUnlock()
	if target != nil {
		return target
	}
	if len(d.dockerHosts) == 1 {
		return d.dockerHosts[0]
	}
	return nil
}

func (d *DockerEnvInstanceService) CreateEnvInstance(req *backend.Env) (*models.EnvInstance, error) {
	ctx := context.Background()
	target := d.nextDockerTarget()

	image := req.GetImage()
	if image == "" {
		return nil, fmt.Errorf("no docker image found in env artifacts")
	}

	// Always try to pull the latest image to ensure it's available
	// This mimics 'docker run' behavior which auto-pulls missing images
	log.Printf("Pulling image %s on Docker host %s to ensure it's available...", image, target.addr)
	pullReader, err := target.client.ImagePull(ctx, image, types.ImagePullOptions{
		Platform: "linux/amd64",
	})
	if err != nil {
		// If pull fails, try to use local image (might already exist)
		log.Printf("Warning: failed to pull image %s: %v, will try to use local image", image, err)
	} else {
		defer pullReader.Close()
		// Silently consume the pull output (avoid cluttering logs)
		io.Copy(io.Discard, pullReader)
		log.Printf("Successfully pulled image %s", image)
	}

	containerName := fmt.Sprintf("aenv-%s-%d", req.Name, time.Now().Unix())

	config := &container.Config{
		Image: image,
		ExposedPorts: nat.PortSet{
			"8081/tcp": struct{}{},
		},
	}

	hostConfig := &container.HostConfig{
		AutoRemove: false,
		PortBindings: nat.PortMap{
			"8081/tcp": []nat.PortBinding{
				{
					HostIP:   "0.0.0.0",
					HostPort: "0",
				},
			},
		},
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

	resp, err := target.client.ContainerCreate(ctx, config, hostConfig, networkingConfig, nil, containerName)
	if err != nil {
		return nil, fmt.Errorf("failed to create container: %v", err)
	}

	if err := target.client.ContainerStart(ctx, resp.ID, types.ContainerStartOptions{}); err != nil {
		return nil, fmt.Errorf("failed to start container: %v", err)
	}

	containerJSON, err := target.client.ContainerInspect(ctx, resp.ID)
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

	accessIP := target.ip

	hostPort := ""
	if ports, ok := containerJSON.NetworkSettings.Ports["8081/tcp"]; ok && len(ports) > 0 {
		hostPort = ports[0].HostPort
	}

	instance := models.NewEnvInstanceWithStatus(
		resp.ID,
		req,
		models.EnvInstanceStatusRunning,
		accessIP,
		hostPort,
	)

	d.mu.Lock()
	d.instances[resp.ID] = instance
	d.instanceHosts[resp.ID] = target
	d.mu.Unlock()

	log.Printf("Created container %s (ID: %s) with image %s\n  Container IP: %s\n  Docker Host IP: %s\n  Host Port: %s\n  Access URL: http://%s:%s",
		containerName, resp.ID, image, containerIP, accessIP, hostPort, accessIP, hostPort)

	return instance, nil
}

func (d *DockerEnvInstanceService) GetEnvInstance(id string) (*models.EnvInstance, error) {
	d.mu.RLock()
	instance, exists := d.instances[id]
	d.mu.RUnlock()

	if !exists {
		return nil, fmt.Errorf("instance %s not found", id)
	}
	target := d.targetForInstance(id)
	if target == nil {
		return nil, fmt.Errorf("Docker host for instance %s not found", id)
	}

	ctx := context.Background()
	containerJSON, err := target.client.ContainerInspect(ctx, id)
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

	target := d.targetForInstance(id)
	if target == nil {
		return fmt.Errorf("Docker host for instance %s not found", id)
	}

	timeout := 10
	if err := target.client.ContainerStop(ctx, id, container.StopOptions{Timeout: &timeout}); err != nil {
		log.Printf("Warning: failed to stop container %s: %v", id, err)
	}

	if err := target.client.ContainerRemove(ctx, id, types.ContainerRemoveOptions{Force: true}); err != nil {
		return fmt.Errorf("failed to remove container: %v", err)
	}

	d.mu.Lock()
	delete(d.instances, id)
	delete(d.instanceHosts, id)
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

	var errors []error
	for _, target := range d.dockerHosts {
		log.Printf("Pulling image %s for warmup on Docker host %s", image, target.addr)
		reader, err := target.client.ImagePull(ctx, image, types.ImagePullOptions{})
		if err != nil {
			errors = append(errors, fmt.Errorf("%s: %v", target.addr, err))
			continue
		}
		if reader != nil {
			io.Copy(io.Discard, reader)
			reader.Close()
		}
	}
	if len(errors) > 0 {
		return fmt.Errorf("failed to pull image on %d Docker host(s): %v", len(errors), errors)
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
		target := d.instanceHosts[id]
		if target == nil {
			if len(d.dockerHosts) != 1 {
				errors = append(errors, fmt.Errorf("Docker host for container %s not found", id))
				continue
			}
			target = d.dockerHosts[0]
		}
		if err := target.client.ContainerStop(ctx, id, container.StopOptions{Timeout: &timeout}); err != nil {
			errors = append(errors, fmt.Errorf("failed to stop container %s: %v", id, err))
			continue
		}

		if err := target.client.ContainerRemove(ctx, id, types.ContainerRemoveOptions{Force: true}); err != nil {
			errors = append(errors, fmt.Errorf("failed to remove container %s: %v", id, err))
		}
	}

	d.instances = make(map[string]*models.EnvInstance)
	d.instanceHosts = make(map[string]*dockerTarget)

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

	if len(memStr) >= 2 {
		suffix := memStr[len(memStr)-2:]
		switch suffix {
		case "Gi", "gi", "GI":
			multiplier = 1024 * 1024 * 1024
			numStr = memStr[:len(memStr)-2]
		case "Mi", "mi", "MI":
			multiplier = 1024 * 1024
			numStr = memStr[:len(memStr)-2]
		case "Ki", "ki", "KI":
			multiplier = 1024
			numStr = memStr[:len(memStr)-2]
		default:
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
		}
	} else if len(memStr) > 0 {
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
