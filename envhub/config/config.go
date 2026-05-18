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

package config

type AEnvConfig struct {
	ServiceAPIKey string `json:"service_api_key"`
	LogDir        string `json:"log_dir,omitempty"`
}

type ApplicationConfig struct {
	DBConfig   *DatabaseConfig `json:"database" live:"admin_database"`
	AEnvConfig AEnvConfig      `json:"aenv_config,omitempty"`
}

type DatabaseConfig struct {
	Port      int    `json:"port"`
	SlavePort int    `json:"be_slave_port"`
	Database  string `json:"database"`
	Password  string `json:"password"`
	Username  string `json:"username"`
	Host      string `json:"host"`
	SlaveHost string `json:"be_slave_host"`
	Charset   string `json:"charset"`
}
