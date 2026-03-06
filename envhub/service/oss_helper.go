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

package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"

	"github.com/aws/aws-sdk-go/aws"
	awscreds "github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/s3"

	"envhub/models"
)

// ========== 接口定义 ==========

// OssService defines the interface for S3/OSS operations
type OssService interface {
	PresignEnv(env string, style string, file ...string) (string, error)
	ListTree(ctx context.Context, s3Path, path string, maxDepth int) ([]*models.PipelineTreeNode, error)
	GetFileContent(ctx context.Context, s3Path, filePath string) (string, error)
}

// OssConfig holds S3-compatible storage configuration
type OssConfig struct {
	Endpoint  string
	Bucket    string
	KeyPrefix string
	Region    string
	AccessKey string
	SecretKey string
}

// LoadOssConfigFromEnv loads configuration from environment variables
func LoadOssConfigFromEnv() *OssConfig {
	config := &OssConfig{
		Endpoint:  getEnvOrDefault("OSS_ENDPOINT", "https://proxy.uss.s3.sz.shopee.io"),
		Bucket:    getEnvOrDefault("OSS_BUCKET", "llm_env"),
		KeyPrefix: getEnvOrDefault("OSS_KEY_PREFIX", "aenv"),
		Region:    getEnvOrDefault("OSS_REGION", "default"),
		AccessKey: getEnvOrDefault("OSS_ACCESS_KEY_ID", "50074957"),
		SecretKey: getEnvOrDefault("OSS_ACCESS_KEY_SECRET", "WJdtMzJEvcHRbDjJfqMuvMWfJPhWEnZB"),
	}
	return config
}

func getEnvOrDefault(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

// IsOssConfigured checks if storage is properly configured
func IsOssConfigured(config *OssConfig) bool {
	return config.Bucket != ""
}

func makeS3Client(config *OssConfig) (*s3.S3, error) {
	sess, err := session.NewSession(&aws.Config{
		Region:           aws.String(config.Region),
		Endpoint:         aws.String(config.Endpoint),
		Credentials:      awscreds.NewStaticCredentials(config.AccessKey, config.SecretKey, ""),
		S3ForcePathStyle: aws.Bool(true),
	})
	if err != nil {
		return nil, fmt.Errorf("create S3 session: %w", err)
	}
	return s3.New(sess), nil
}

// ---------------------------------------------------------------------------
// Global S3 client (lazy init, used by readConfig / data_service)
// ---------------------------------------------------------------------------

var (
	globalS3Client  *s3.S3
	globalOssConfig *OssConfig
	s3ClientInitErr error
)

func initGlobalS3Client() {
	if globalS3Client != nil || globalOssConfig != nil {
		return
	}
	globalOssConfig = LoadOssConfigFromEnv()
	if IsOssConfigured(globalOssConfig) {
		globalS3Client, s3ClientInitErr = makeS3Client(globalOssConfig)
	}
}

// GetGlobalS3Client returns the global S3 client (initialized from environment)
func GetGlobalS3Client() (*s3.S3, error) {
	initGlobalS3Client()
	return globalS3Client, s3ClientInitErr
}

// GetGlobalOssConfig returns the global OSS config (initialized from environment)
func GetGlobalOssConfig() *OssConfig {
	initGlobalS3Client()
	return globalOssConfig
}

func readConfig(key string) string {
	initGlobalS3Client()
	if globalS3Client == nil || s3ClientInitErr != nil || !IsOssConfigured(globalOssConfig) {
		return ""
	}

	result, err := globalS3Client.GetObjectWithContext(context.TODO(), &s3.GetObjectInput{
		Bucket: aws.String(globalOssConfig.Bucket),
		Key:    aws.String(globalOssConfig.KeyPrefix + key),
	})
	if err != nil {
		return ""
	}
	defer result.Body.Close()

	var buffer bytes.Buffer
	_, err = io.Copy(&buffer, result.Body)
	if err != nil {
		return ""
	}
	return buffer.String()
}
