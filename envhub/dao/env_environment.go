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

package dao

import (
	"database/sql/driver"
	"errors"
	"time"
)

// JSONBytes custom type for JSON columns, implements sql.Scanner and driver.Valuer
type JSONBytes []byte

// Value implements driver.Valuer
func (j JSONBytes) Value() (driver.Value, error) {
	if len(j) == 0 {
		return nil, nil
	}
	return []byte(j), nil
}

// Scan implements sql.Scanner
func (j *JSONBytes) Scan(value interface{}) error {
	if value == nil {
		*j = nil
		return nil
	}
	var b []byte
	switch v := value.(type) {
	case []byte:
		b = v
	case string:
		b = []byte(v)
	default:
		return errors.New("invalid type for JSON column")
	}
	*j = append((*j)[0:0], b...)
	return nil
}

// MarshalJSON implements json.Marshaler
func (j JSONBytes) MarshalJSON() ([]byte, error) {
	if len(j) == 0 {
		return []byte("null"), nil
	}
	return j, nil
}

// UnmarshalJSON implements json.Unmarshaler
func (j *JSONBytes) UnmarshalJSON(data []byte) error {
	if j == nil {
		return errors.New("JSONBytes: UnmarshalJSON on nil pointer")
	}
	*j = append((*j)[0:0], data...)
	return nil
}

// EnvEnvironment GORM entity for env_environment table
type EnvEnvironment struct {
	ID              int64     `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	Name            string    `gorm:"column:name;size:256;not null;uniqueIndex:uk_name_version" json:"name"`
	Version         string    `gorm:"column:version;size:64;not null;uniqueIndex:uk_name_version" json:"version"`
	DeployType      string    `gorm:"column:deploy_type;size:64;not null;default:docker" json:"deploy_type"`
	Backend         string    `gorm:"column:backend;size:32;not null;default:sandbox" json:"backend"`
	Owner           string    `gorm:"column:owner;size:64;not null;default:''" json:"owner"`
	Description     *string   `gorm:"column:description;size:512" json:"description"`
	CodeURL         *string   `gorm:"column:code_url;size:4000" json:"code_url"`
	Tags            JSONBytes `gorm:"column:tags;type:json" json:"tags"`
	Artifacts       JSONBytes `gorm:"column:artifacts;type:json" json:"artifacts"`
	BuildConfig     JSONBytes `gorm:"column:build_config;type:json" json:"build_config"`
	TestConfig      JSONBytes `gorm:"column:test_config;type:json" json:"test_config"`
	DeployConfig    JSONBytes `gorm:"column:deploy_config;type:json" json:"deploy_config"`
	Tools           JSONBytes `gorm:"column:tools;type:json" json:"tools"`
	Status          string    `gorm:"column:status;size:32;not null;default:Init" json:"status"`
	ResourceVersion int64     `gorm:"column:resource_version;not null;default:1" json:"resource_version"`
	CreatedAt       time.Time `gorm:"column:created_at;autoCreateTime" json:"created_at"`
	UpdatedAt       time.Time `gorm:"column:updated_at;autoUpdateTime" json:"updated_at"`
}

// TableName overrides table name
func (EnvEnvironment) TableName() string {
	return "env_environment"
}
