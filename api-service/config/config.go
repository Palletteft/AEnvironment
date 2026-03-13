package config

type ApplicationConfig struct {
	RedisConfig    *RedisConfig    `json:"redis"`
	SandboxConfig  *SandboxConfig  `json:"sandbox,omitempty"`
	BackendConfig  *BackendConfig  `json:"backend,omitempty"`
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
