package service

import "fmt"

const DefaultBackend = "sandbox"

// EnvInstanceServiceRegistry maps backend type names to their EnvInstanceService implementations.
// At runtime the correct service is resolved via the environment's Backend field.
type EnvInstanceServiceRegistry struct {
	services map[string]EnvInstanceService
}

func NewEnvInstanceServiceRegistry() *EnvInstanceServiceRegistry {
	return &EnvInstanceServiceRegistry{
		services: make(map[string]EnvInstanceService),
	}
}

func (r *EnvInstanceServiceRegistry) Register(backend string, svc EnvInstanceService) {
	r.services[backend] = svc
}

// Get returns the EnvInstanceService for the given backend.
// Falls back to DefaultBackend when backend is empty.
func (r *EnvInstanceServiceRegistry) Get(backend string) (EnvInstanceService, error) {
	if backend == "" {
		backend = DefaultBackend
	}
	svc, ok := r.services[backend]
	if !ok {
		return nil, fmt.Errorf("unsupported backend: %s", backend)
	}
	return svc, nil
}

// All returns every registered EnvInstanceService (used by cleanup, etc.).
func (r *EnvInstanceServiceRegistry) All() map[string]EnvInstanceService {
	return r.services
}
