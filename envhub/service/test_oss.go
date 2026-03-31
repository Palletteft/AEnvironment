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
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/s3"

	"envhub/models"
)

func TestPresignEnv(t *testing.T) {
	config := LoadOssConfigFromEnv()
	ossStorage, err := NewOssStorage(config)
	if err != nil {
		t.Fatal(err)
	}
	if ossStorage == nil {
		t.Skip("OSS storage is not configured, skipping test")
	}
	url, err := ossStorage.PresignEnv("mucustom-0.0.1", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Log("presign upload URL:", url)

	url, err = ossStorage.PresignEnv("mucustom-0.0.1", "read")
	if err != nil {
		t.Fatal(err)
	}
	t.Log("presign read URL:", url)
}

func TestReadConfig(t *testing.T) {
	val := readConfig("/datasource/swe-verify-images.json")
	t.Log("readConfig length:", len(val))
}

// testFiles is the fixture data uploaded to S3 before tree/file tests.
var testFiles = map[string]string{
	"main.py":                 "print('hello world')\n",
	"README.md":               "# Test Pipeline\n\nThis is a test project.\n",
	"requirements.txt":        "flask==2.3.0\nrequests>=2.28\n",
	"src/app.py":              "from flask import Flask\napp = Flask(__name__)\n",
	"src/utils.py":            "def helper():\n    return 42\n",
	"src/models/__init__.py":  "",
	"src/models/user.py":      "class User:\n    pass\n",
}

const testBucket = "pipeline_code"
const testS3Prefix = "_envhub_test"

func setupTestData(t *testing.T, svc *s3.S3) {
	t.Helper()
	for path, content := range testFiles {
		key := testS3Prefix + "/" + path
		_, err := svc.PutObject(&s3.PutObjectInput{
			Bucket: aws.String(testBucket),
			Key:    aws.String(key),
			Body:   strings.NewReader(content),
		})
		if err != nil {
			t.Fatalf("upload %s: %v", key, err)
		}
	}
	t.Logf("uploaded %d test files to s3://%s/%s", len(testFiles), testBucket, testS3Prefix)
}

func cleanupTestData(t *testing.T, svc *s3.S3) {
	t.Helper()
	var objects []*s3.ObjectIdentifier
	err := svc.ListObjectsV2Pages(&s3.ListObjectsV2Input{
		Bucket: aws.String(testBucket),
		Prefix: aws.String(testS3Prefix + "/"),
	}, func(page *s3.ListObjectsV2Output, _ bool) bool {
		for _, obj := range page.Contents {
			objects = append(objects, &s3.ObjectIdentifier{Key: obj.Key})
		}
		return true
	})
	if err != nil {
		t.Logf("cleanup list error: %v", err)
		return
	}
	if len(objects) == 0 {
		return
	}
	_, err = svc.DeleteObjects(&s3.DeleteObjectsInput{
		Bucket: aws.String(testBucket),
		Delete: &s3.Delete{Objects: objects, Quiet: aws.Bool(true)},
	})
	if err != nil {
		t.Logf("cleanup delete error: %v", err)
		return
	}
	t.Logf("cleaned up %d test objects", len(objects))
}

func printTree(t *testing.T, nodes []*models.PipelineTreeNode, indent string) {
	t.Helper()
	for _, n := range nodes {
		loaded := ""
		if n.ChildrenLoaded != nil {
			loaded = fmt.Sprintf(" (loaded=%v)", *n.ChildrenLoaded)
		}
		t.Logf("%s%s [%s] path=%s%s", indent, n.Name, n.Type, n.Path, loaded)
		if len(n.Children) > 0 {
			printTree(t, n.Children, indent+"  ")
		}
	}
}

func TestPipelineTreeAndFile(t *testing.T) {
	config := LoadOssConfigFromEnv()
	storage, err := NewOssStorage(config)
	if err != nil {
		t.Fatal(err)
	}
	if storage == nil {
		t.Skip("OSS storage is not configured, skipping test")
	}
	oss := storage.(*OssStorage)
	svc := oss.client

	// Setup & cleanup
	setupTestData(t, svc)
	t.Cleanup(func() { cleanupTestData(t, svc) })

	ctx := context.Background()
	s3Path := fmt.Sprintf("s3://%s/%s", testBucket, testS3Prefix)

	// --- ListTree: root, depth=1 ---
	t.Run("ListTree_root_depth1", func(t *testing.T) {
		tree, err := storage.ListTree(ctx, s3Path, "", 1)
		if err != nil {
			t.Fatal(err)
		}
		t.Log("tree (root, depth=1):")
		printTree(t, tree, "  ")

		var folders, files []string
		for _, n := range tree {
			if n.Type == "folder" {
				folders = append(folders, n.Name)
				if n.ChildrenLoaded != nil && *n.ChildrenLoaded {
					t.Errorf("folder %q children_loaded should be false at depth 1", n.Name)
				}
			} else {
				files = append(files, n.Name)
			}
		}
		if len(folders) != 1 || folders[0] != "src" {
			t.Errorf("expected 1 folder [src], got %v", folders)
		}
		if len(files) != 3 {
			t.Errorf("expected 3 root files, got %d: %v", len(files), files)
		}
	})

	// --- ListTree: root, depth=3 (full recursive) ---
	t.Run("ListTree_root_depth3", func(t *testing.T) {
		tree, err := storage.ListTree(ctx, s3Path, "", 3)
		if err != nil {
			t.Fatal(err)
		}
		t.Log("tree (root, depth=3):")
		printTree(t, tree, "  ")

		// Find src folder and verify children loaded
		var srcNode *models.PipelineTreeNode
		for _, n := range tree {
			if n.Name == "src" && n.Type == "folder" {
				srcNode = n
				break
			}
		}
		if srcNode == nil {
			t.Fatal("src folder not found")
		}
		if srcNode.ChildrenLoaded == nil || !*srcNode.ChildrenLoaded {
			t.Error("src.children_loaded should be true at depth 3")
		}
		// src/ should have: folder "models", files "app.py" & "utils.py"
		var srcFolders, srcFiles []string
		for _, c := range srcNode.Children {
			if c.Type == "folder" {
				srcFolders = append(srcFolders, c.Name)
			} else {
				srcFiles = append(srcFiles, c.Name)
			}
		}
		if len(srcFolders) != 1 || srcFolders[0] != "models" {
			t.Errorf("src/ folders: want [models], got %v", srcFolders)
		}
		if len(srcFiles) != 2 {
			t.Errorf("src/ files: want 2, got %d: %v", len(srcFiles), srcFiles)
		}
	})

	// --- ListTree: sub-path ---
	t.Run("ListTree_subpath_src", func(t *testing.T) {
		tree, err := storage.ListTree(ctx, s3Path, "src", 2)
		if err != nil {
			t.Fatal(err)
		}
		t.Log("tree (path=src, depth=2):")
		printTree(t, tree, "  ")
		if len(tree) == 0 {
			t.Error("expected non-empty tree for src/")
		}
	})

	// --- GetFileContent: root file ---
	t.Run("GetFileContent_root_file", func(t *testing.T) {
		content, err := storage.GetFileContent(ctx, s3Path, "main.py")
		if err != nil {
			t.Fatal(err)
		}
		expected := testFiles["main.py"]
		if content != expected {
			t.Errorf("main.py content mismatch:\n  got:    %q\n  expect: %q", content, expected)
		}
		t.Logf("main.py => %q", content)
	})

	// --- GetFileContent: nested file ---
	t.Run("GetFileContent_nested_file", func(t *testing.T) {
		content, err := storage.GetFileContent(ctx, s3Path, "src/models/user.py")
		if err != nil {
			t.Fatal(err)
		}
		expected := testFiles["src/models/user.py"]
		if content != expected {
			t.Errorf("user.py content mismatch:\n  got:    %q\n  expect: %q", content, expected)
		}
		t.Logf("src/models/user.py => %q", content)
	})

	// --- GetFileContent: not found ---
	t.Run("GetFileContent_not_found", func(t *testing.T) {
		_, err := storage.GetFileContent(ctx, s3Path, "nonexistent.txt")
		if err == nil {
			t.Error("expected error for nonexistent file, got nil")
		} else {
			t.Logf("expected error: %v", err)
		}
	})

	// --- GetFileContent: path traversal blocked ---
	t.Run("GetFileContent_path_traversal", func(t *testing.T) {
		_, err := storage.GetFileContent(ctx, s3Path, "../etc/passwd")
		if err == nil {
			t.Error("expected error for path traversal, got nil")
		} else {
			t.Logf("expected error: %v", err)
		}
	})
}
