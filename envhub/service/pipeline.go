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
	"context"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/s3"

	"envhub/models"
)

// parseS3Path parses "s3://bucket/prefix", "oss://bucket/prefix",
// or an HTTP/HTTPS URL like "https://host/bucket/prefix".
func parseS3Path(s3Path string) (bucket, prefix string, err error) {
	for _, scheme := range []string{"s3://", "oss://"} {
		if strings.HasPrefix(s3Path, scheme) {
			rest := strings.TrimLeft(s3Path[len(scheme):], "/")
			parts := strings.SplitN(rest, "/", 2)
			bucket = parts[0]
			if bucket == "" {
				return "", "", fmt.Errorf("bucket name is empty in path: %s", s3Path)
			}
			if len(parts) > 1 {
				prefix = strings.TrimRight(parts[1], "/")
			}
			return bucket, prefix, nil
		}
	}
	// HTTP/HTTPS URL: path is /bucket/prefix...
	if strings.HasPrefix(s3Path, "http://") || strings.HasPrefix(s3Path, "https://") {
		// strip scheme and host, keep path
		withoutScheme := s3Path[strings.Index(s3Path, "://")+3:]
		slashIdx := strings.Index(withoutScheme, "/")
		if slashIdx < 0 {
			return "", "", fmt.Errorf("no path found in HTTP URL: %s", s3Path)
		}
		pathPart := strings.TrimLeft(withoutScheme[slashIdx:], "/")
		parts := strings.SplitN(pathPart, "/", 2)
		bucket = parts[0]
		if bucket == "" {
			return "", "", fmt.Errorf("bucket name is empty in HTTP URL: %s", s3Path)
		}
		if len(parts) > 1 {
			prefix = strings.TrimRight(parts[1], "/")
		}
		return bucket, prefix, nil
	}
	return "", "", fmt.Errorf("s3_path must start with s3://, oss://, http://, or https://")
}

// ---------------------------------------------------------------------------
// ListTree
// ---------------------------------------------------------------------------

// ListTree returns a recursive file/folder tree for the given S3 path.
func (s *OssStorage) ListTree(ctx context.Context, s3Path, path string, maxDepth int) ([]*models.PipelineTreeNode, error) {
	bucket, s3Prefix, err := parseS3Path(s3Path)
	if err != nil {
		return nil, err
	}
	path = strings.Trim(path, "/")
	return listTreeRecursive(ctx, s.client, bucket, s3Prefix, path, 0, maxDepth)
}

func listTreeRecursive(
	ctx context.Context,
	svc *s3.S3,
	bucket, s3Prefix, path string,
	depth, maxDepth int,
) ([]*models.PipelineTreeNode, error) {
	prefix := s3Prefix
	if path != "" {
		prefix = s3Prefix + "/" + path
	}
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}

	var nodes []*models.PipelineTreeNode
	seenDirs := make(map[string]struct{})

	var continuationToken *string
	for {
		input := &s3.ListObjectsV2Input{
			Bucket:            aws.String(bucket),
			Prefix:            aws.String(prefix),
			Delimiter:         aws.String("/"),
			ContinuationToken: continuationToken,
		}

		result, err := svc.ListObjectsV2WithContext(ctx, input)
		if err != nil {
			return nil, fmt.Errorf("list objects: %w", err)
		}

		// Folders (common prefixes)
		for _, cp := range result.CommonPrefixes {
			dirKey := strings.TrimRight(aws.StringValue(cp.Prefix), "/")
			if dirKey == "" || !strings.HasPrefix(dirKey, s3Prefix) {
				continue
			}
			rel := strings.TrimLeft(dirKey[len(s3Prefix):], "/")
			if rel == "" {
				continue
			}
			if _, seen := seenDirs[rel]; seen {
				continue
			}
			seenDirs[rel] = struct{}{}

			name := rel[strings.LastIndex(rel, "/")+1:]

			node := &models.PipelineTreeNode{
				Name: name,
				Type: "folder",
				Path: rel,
			}
			if depth+1 < maxDepth {
				children, err := listTreeRecursive(ctx, svc, bucket, s3Prefix, rel, depth+1, maxDepth)
				if err != nil {
					return nil, err
				}
				node.Children = children
				node.ChildrenLoaded = boolPtr(true)
			} else {
				node.ChildrenLoaded = boolPtr(false)
			}
			nodes = append(nodes, node)
		}

		// Files (direct children only)
		for _, obj := range result.Contents {
			key := aws.StringValue(obj.Key)
			if key == "" || key == prefix || key == strings.TrimRight(prefix, "/") {
				continue
			}
			suffix := ""
			if strings.HasPrefix(key, prefix) {
				suffix = key[len(prefix):]
			}
			if suffix == "" || strings.Contains(suffix, "/") {
				continue
			}
			rel := strings.TrimLeft(key[len(s3Prefix):], "/")
			nodes = append(nodes, &models.PipelineTreeNode{
				Name: suffix,
				Type: "file",
				Path: rel,
			})
		}

		if !aws.BoolValue(result.IsTruncated) {
			break
		}
		continuationToken = result.NextContinuationToken
	}

	// Sort: folders first, then alphabetically by name
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Type != nodes[j].Type {
			return nodes[i].Type == "folder"
		}
		return strings.ToLower(nodes[i].Name) < strings.ToLower(nodes[j].Name)
	})
	return nodes, nil
}

// ---------------------------------------------------------------------------
// GetFileContent
// ---------------------------------------------------------------------------

// GetFileContent reads a single file from S3 and returns its content as a string.
func (s *OssStorage) GetFileContent(ctx context.Context, s3Path, filePath string) (string, error) {
	if filePath == "" || strings.TrimSpace(filePath) != filePath || strings.Contains(filePath, "..") {
		return "", fmt.Errorf("file_path is required and must be a clean relative path")
	}

	bucket, s3Prefix, err := parseS3Path(s3Path)
	if err != nil {
		return "", err
	}

	key := s3Prefix + "/" + strings.TrimLeft(filePath, "/")

	result, err := s.client.GetObjectWithContext(ctx, &s3.GetObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return "", fmt.Errorf("get object %s: %w", filePath, err)
	}
	defer result.Body.Close()

	body, err := io.ReadAll(result.Body)
	if err != nil {
		return "", fmt.Errorf("read file %s: %w", filePath, err)
	}
	return string(body), nil
}

func boolPtr(v bool) *bool {
	return &v
}
