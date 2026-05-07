package config

type ApplicationConfig struct {
	RedisConfig    *RedisConfig    `json:"redis"`
	SandboxConfig  *SandboxConfig  `json:"sandbox"`
	BackendConfig  *BackendConfig  `json:"backend,omitempty"`
	ScheduleConfig *ScheduleConfig `json:"schedule,omitempty"`
	BuildBotConfig *BuildBotConfig `json:"build_bot,omitempty"`
}

type RedisConfig struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Password string `json:"password,omitempty"`
}

type SandboxConfig struct {
	APIKey string `json:"api_key"`
	APIURL string `json:"api_url,omitempty"`
}

type BackendConfig struct {
	Addr string `json:"addr"`
}

type ScheduleConfig struct {
	Addr string `json:"addr"`
}

type BuildBotConfig struct {
	Targets    []BuildBotTarget `json:"targets,omitempty"`
	Port       int              `json:"port,omitempty"`
	DockerPort int              `json:"docker_port,omitempty"`
}

type BuildBotTarget struct {
	IP string `json:"ip"`
}
