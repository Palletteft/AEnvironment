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

package controller

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"envhub/models"
)

// GetPipelineTree returns the file tree for a code snapshot in S3/OSS.
// GET /pipeline/tree?s3_path=s3://bucket/prefix&path=&max_depth=3
func (ctrl *EnvController) GetPipelineTree(c *gin.Context) {
	if ctrl.ossStorage == nil {
		models.JSONErrorWithMessage(c, http.StatusServiceUnavailable, "OSS storage is not configured")
		return
	}

	s3Path := c.Query("s3_path")
	if s3Path == "" {
		models.JSONErrorWithMessage(c, http.StatusBadRequest, "s3_path is required")
		return
	}

	path := c.DefaultQuery("path", "")
	maxDepth := 3
	if v := c.Query("max_depth"); v != "" {
		if d, err := strconv.Atoi(v); err == nil && d >= 1 && d <= 20 {
			maxDepth = d
		}
	}

	tree, err := ctrl.ossStorage.ListTree(c.Request.Context(), s3Path, path, maxDepth)
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusBadGateway, err.Error())
		return
	}

	models.JSONSuccess(c, models.PipelineTreeData{
		S3Path: s3Path,
		Path:   path,
		Tree:   tree,
	})
}

// GetPipelineFile returns the content of a single file in a code snapshot.
// GET /pipeline/file?s3_path=s3://bucket/prefix&file_path=main.py
func (ctrl *EnvController) GetPipelineFile(c *gin.Context) {
	if ctrl.ossStorage == nil {
		models.JSONErrorWithMessage(c, http.StatusServiceUnavailable, "OSS storage is not configured")
		return
	}

	s3Path := c.Query("s3_path")
	if s3Path == "" {
		models.JSONErrorWithMessage(c, http.StatusBadRequest, "s3_path is required")
		return
	}

	filePath := c.Query("file_path")
	if filePath == "" {
		models.JSONErrorWithMessage(c, http.StatusBadRequest, "file_path is required")
		return
	}

	content, err := ctrl.ossStorage.GetFileContent(c.Request.Context(), s3Path, filePath)
	if err != nil {
		models.JSONErrorWithMessage(c, http.StatusBadGateway, err.Error())
		return
	}

	models.JSONSuccess(c, models.PipelineFileData{
		S3Path:   s3Path,
		FilePath: filePath,
		Content:  content,
	})
}
