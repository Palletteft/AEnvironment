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

package models

// PipelineTreeNode represents a file or folder node in the code tree.
type PipelineTreeNode struct {
	Name           string              `json:"name"`
	Type           string              `json:"type"` // "file" or "folder"
	Path           string              `json:"path,omitempty"`
	Children       []*PipelineTreeNode `json:"children,omitempty"`
	ChildrenLoaded *bool               `json:"children_loaded,omitempty"`
}

// PipelineTreeData is the response payload for the tree endpoint.
type PipelineTreeData struct {
	S3Path string              `json:"s3_path"`
	Path   string              `json:"path"`
	Tree   []*PipelineTreeNode `json:"tree"`
}

// PipelineFileData is the response payload for the file endpoint.
type PipelineFileData struct {
	S3Path   string `json:"s3_path"`
	FilePath string `json:"file_path"`
	Content  string `json:"content"`
}
