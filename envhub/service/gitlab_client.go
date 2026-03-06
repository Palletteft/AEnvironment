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
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// GitLabClient wraps GitLab API operations
type GitLabClient struct {
	BaseURL    string
	Token      string
	GroupID    string // Default group for auto-created projects
	HTTPClient *http.Client
}

// NewGitLabClient creates a new GitLab client from environment variables
func NewGitLabClient() *GitLabClient {
	baseURL := os.Getenv("GITLAB_API_BASE")
	if baseURL == "" {
		baseURL = "https://git.garena.com/api/v4"
	}

	return &GitLabClient{
		BaseURL:    baseURL,
		Token:      os.Getenv("GITLAB_TOKEN"),
		GroupID:    os.Getenv("GITLAB_GROUP_ID"), // e.g., "ai-infra"
		HTTPClient: &http.Client{},
	}
}

// IsConfigured checks if GitLab client is properly configured
func (c *GitLabClient) IsConfigured() bool {
	return c.Token != ""
}

// CreateProject creates a new GitLab project
func (c *GitLabClient) CreateProject(name, description string) (string, error) {
	payload := map[string]interface{}{
		"name":        name,
		"path":        name,
		"description": description,
		"visibility":  "private",
	}

	if c.GroupID != "" {
		payload["namespace_id"] = c.GroupID
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	req, err := http.NewRequest("POST", c.BaseURL+"/projects", bytes.NewBuffer(body))
	if err != nil {
		return "", err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("GitLab API error %d: %s", resp.StatusCode, string(bodyBytes))
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", err
	}

	httpURL, ok := result["http_url_to_repo"].(string)
	if !ok {
		return "", fmt.Errorf("invalid response: missing http_url_to_repo")
	}

	return httpURL, nil
}

// GetOrCreateProject gets existing project or creates new one
func (c *GitLabClient) GetOrCreateProject(name, description string) (string, error) {
	// Try to get existing project
	projectPath := name
	if c.GroupID != "" {
		projectPath = c.GroupID + "/" + name
	}

	req, err := http.NewRequest("GET", c.BaseURL+"/projects/"+url.PathEscape(projectPath), nil)
	if err != nil {
		return "", err
	}

	req.Header.Set("Authorization", "Bearer "+c.Token)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode == 200 {
		var result map[string]interface{}
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			return "", err
		}
		httpURL, _ := result["http_url_to_repo"].(string)
		return httpURL, nil
	}

	// Project doesn't exist, create it
	return c.CreateProject(name, description)
}

// UploadFile uploads a single file to GitLab repository
func (c *GitLabClient) UploadFile(projectPath, filePath, content, branch, commitMessage string) error {
	encodedPath := url.PathEscape(projectPath)
	encodedFilePath := url.PathEscape(filePath)

	apiURL := fmt.Sprintf("%s/projects/%s/repository/files/%s", c.BaseURL, encodedPath, encodedFilePath)

	payload := map[string]interface{}{
		"branch":         branch,
		"content":        content,
		"commit_message": commitMessage,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequest("POST", apiURL, bytes.NewBuffer(body))
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("GitLab API error %d: %s", resp.StatusCode, string(bodyBytes))
	}

	return nil
}

// UpdateFile updates an existing file in GitLab repository
func (c *GitLabClient) UpdateFile(projectPath, filePath, content, branch, commitMessage string) error {
	encodedPath := url.PathEscape(projectPath)
	encodedFilePath := url.PathEscape(filePath)

	apiURL := fmt.Sprintf("%s/projects/%s/repository/files/%s", c.BaseURL, encodedPath, encodedFilePath)

	payload := map[string]interface{}{
		"branch":         branch,
		"content":        content,
		"commit_message": commitMessage,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequest("PUT", apiURL, bytes.NewBuffer(body))
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("GitLab API error %d: %s", resp.StatusCode, string(bodyBytes))
	}

	return nil
}

// CreateOrUpdateFile creates or updates a file in GitLab
func (c *GitLabClient) CreateOrUpdateFile(projectPath, filePath, content, branch, commitMessage string) error {
	// Try to create first
	err := c.UploadFile(projectPath, filePath, content, branch, commitMessage)
	if err != nil && strings.Contains(err.Error(), "already exists") {
		// File exists, update it
		return c.UpdateFile(projectPath, filePath, content, branch, commitMessage)
	}
	return err
}

// CreateCommit creates a multi-file commit using Commits API
func (c *GitLabClient) CreateCommit(projectPath, branch string, files map[string]string, commitMessage string) error {
	encodedPath := url.PathEscape(projectPath)
	apiURL := fmt.Sprintf("%s/projects/%s/repository/commits", c.BaseURL, encodedPath)

	actions := make([]map[string]interface{}, 0, len(files))
	for filePath, content := range files {
		actions = append(actions, map[string]interface{}{
			"action":    "create",
			"file_path": filePath,
			"content":   content,
		})
	}

	payload := map[string]interface{}{
		"branch":         branch,
		"commit_message": commitMessage,
		"actions":        actions,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequest("POST", apiURL, bytes.NewBuffer(body))
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("GitLab API error %d: %s", resp.StatusCode, string(bodyBytes))
	}

	return nil
}

// CreateTag creates a tag in GitLab repository
func (c *GitLabClient) CreateTag(projectPath, tagName, ref, message string) error {
	encodedPath := url.PathEscape(projectPath)
	apiURL := fmt.Sprintf("%s/projects/%s/repository/tags", c.BaseURL, encodedPath)

	payload := map[string]interface{}{
		"tag_name": tagName,
		"ref":      ref,
		"message":  message,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequest("POST", apiURL, bytes.NewBuffer(body))
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("GitLab API error %d: %s", resp.StatusCode, string(bodyBytes))
	}

	return nil
}

// PushArchiveToGitLab extracts archive and pushes to GitLab using API
func (c *GitLabClient) PushArchiveToGitLab(archivePath, projectName, branch, tag, commitMessage string) (repoURL, commitSHA string, err error) {
	// Get or create project
	repoURL, err = c.GetOrCreateProject(projectName, "AEnv Environment: "+projectName)
	if err != nil {
		return "", "", fmt.Errorf("failed to get/create project: %w", err)
	}

	// Extract project path from URL
	projectPath := projectName
	if c.GroupID != "" {
		projectPath = c.GroupID + "/" + projectName
	}

	// Extract archive to temporary directory
	tmpDir, err := os.MkdirTemp("", "aenv-extract-*")
	if err != nil {
		return "", "", fmt.Errorf("failed to create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	if err := extractArchive(archivePath, tmpDir); err != nil {
		return "", "", fmt.Errorf("failed to extract archive: %w", err)
	}

	// Collect all files
	files := make(map[string]string)
	err = filepath.Walk(tmpDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}

		relPath, err := filepath.Rel(tmpDir, path)
		if err != nil {
			return err
		}

		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		// Use base64 for binary files if needed
		files[relPath] = string(content)
		return nil
	})

	if err != nil {
		return "", "", fmt.Errorf("failed to read files: %w", err)
	}

	// Create commit with all files
	if err := c.CreateCommit(projectPath, branch, files, commitMessage); err != nil {
		return "", "", fmt.Errorf("failed to create commit: %w", err)
	}

	// Get commit SHA (from latest commit)
	commitSHA, err = c.GetLatestCommitSHA(projectPath, branch)
	if err != nil {
		return "", "", fmt.Errorf("failed to get commit SHA: %w", err)
	}

	// Create tag if specified
	if tag != "" {
		if err := c.CreateTag(projectPath, tag, branch, "Release "+tag); err != nil {
			return "", "", fmt.Errorf("failed to create tag: %w", err)
		}
	}

	return repoURL, commitSHA, nil
}

// GetLatestCommitSHA gets the latest commit SHA for a branch
func (c *GitLabClient) GetLatestCommitSHA(projectPath, branch string) (string, error) {
	encodedPath := url.PathEscape(projectPath)
	apiURL := fmt.Sprintf("%s/projects/%s/repository/commits/%s", c.BaseURL, encodedPath, url.PathEscape(branch))

	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		return "", err
	}

	req.Header.Set("Authorization", "Bearer "+c.Token)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("GitLab API error %d: %s", resp.StatusCode, string(bodyBytes))
	}

	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", err
	}

	id, ok := result["id"].(string)
	if !ok {
		return "", fmt.Errorf("invalid response: missing commit id")
	}

	return id, nil
}

// Helper function to extract tar archive
func extractArchive(archivePath, destDir string) error {
	// This is a placeholder - you'll need to implement based on archive type
	// For now, assume it's already handled or use a library
	return fmt.Errorf("archive extraction not yet implemented")
}
