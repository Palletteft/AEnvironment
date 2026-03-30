// 针对已启动的 envhub 本地服务的 HTTP 接口测试
// 运行前请确保 envhub 已启动（默认端口 8080）
// 执行: ENVHUB_BASE_URL=http://127.0.0.1:8080 go test -v -run TestHTTP ./scripts/...
package scripts

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"
)

const defaultBaseURL = "http://127.0.0.1:8080"

func getBaseURL() string {
	if u := os.Getenv("ENVHUB_BASE_URL"); u != "" {
		return u
	}
	return defaultBaseURL
}

func httpGet(t *testing.T, path string) (*http.Response, []byte) {
	url := getBaseURL() + path
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return resp, buf.Bytes()
}

func httpPost(t *testing.T, path string, body interface{}) (*http.Response, []byte) {
	url := getBaseURL() + path
	var reqBody []byte
	if body != nil {
		reqBody, _ = json.Marshal(body)
	}
	resp, err := http.Post(url, "application/json", bytes.NewReader(reqBody))
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return resp, buf.Bytes()
}

func httpPut(t *testing.T, path string, body interface{}) (*http.Response, []byte) {
	url := getBaseURL() + path
	var reqBody []byte
	if body != nil {
		reqBody, _ = json.Marshal(body)
	}
	req, _ := http.NewRequest(http.MethodPut, url, bytes.NewReader(reqBody))
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("PUT %s: %v", url, err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return resp, buf.Bytes()
}

func TestHTTP_Health(t *testing.T) {
	resp, body := httpGet(t, "/health")
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /health status=%d body=%s", resp.StatusCode, string(body))
	}
	t.Logf("GET /health: %d %s", resp.StatusCode, string(body))
}

func TestHTTP_ListEnvs(t *testing.T) {
	resp, body := httpGet(t, "/env")
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /env status=%d body=%s", resp.StatusCode, string(body))
	}
	t.Logf("GET /env: %d", resp.StatusCode)
	var r struct {
		Success bool        `json:"success"`
		Data    interface{} `json:"data"`
	}
	json.Unmarshal(body, &r)
	if !r.Success {
		t.Errorf("GET /env success=false")
	}
	t.Logf("GET /env response: %s", string(body))
}

// TestHTTP_ListEnvs_WithVersions 验证 GET /env 服务端接口：按 name 分组，最新版本 + versions 列表
func TestHTTP_ListEnvs_WithVersions(t *testing.T) {
	name := fmt.Sprintf("list-versions-test-%d", time.Now().Unix())
	// 创建 1.0.0 和 2.0.0 两个版本
	httpPost(t, "/env", map[string]interface{}{"name": name, "version": "1.0.0", "codeUrl": "https://git.example.com"})
	httpPost(t, "/env", map[string]interface{}{"name": name, "version": "2.0.0", "codeUrl": "https://git.example.com"})

	// GET /env 服务端接口：返回全部，data 为数组
	resp, body := httpGet(t, "/env")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /env status=%d", resp.StatusCode)
	}
	var r struct {
		Success bool `json:"success"`
		Data    []struct {
			Name     string   `json:"name"`
			Version  string   `json:"version"`
			Versions []string `json:"versions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		t.Fatalf("parse response: %v", err)
	}
	if !r.Success {
		t.Fatal("success=false")
	}
	var found *struct {
		Name     string   `json:"name"`
		Version  string   `json:"version"`
		Versions []string `json:"versions"`
	}
	for i := range r.Data {
		if r.Data[i].Name == name {
			found = &r.Data[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("env %s not found in list", name)
	}
	if found.Version != "2.0.0" {
		t.Errorf("latest version want 2.0.0, got %s", found.Version)
	}
	if len(found.Versions) != 2 {
		t.Errorf("versions count want 2, got %d: %v", len(found.Versions), found.Versions)
	}
	t.Logf("GET /env 验证通过: name=%s latest=%s versions=%v", name, found.Version, found.Versions)
}

// TestHTTP_ListEnvsPaged 验证 GET /env/list 前端接口：游标分页
func TestHTTP_ListEnvsPaged(t *testing.T) {
	resp, body := httpGet(t, "/env/list")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /env/list status=%d", resp.StatusCode)
	}
	var r struct {
		Success bool `json:"success"`
		Data    struct {
			Items      interface{} `json:"items"`
			NextCursor string      `json:"nextCursor"`
			HasMore    bool        `json:"hasMore"`
			PageSize   int         `json:"pageSize"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		t.Fatalf("parse response: %v", err)
	}
	if !r.Success {
		t.Fatal("success=false")
	}
	if r.Data.PageSize != 10 && r.Data.PageSize != 0 {
		t.Logf("GET /env/list default pageSize=%d", r.Data.PageSize)
	}
	t.Logf("GET /env/list 验证通过: hasMore=%v nextCursor=%s", r.Data.HasMore, r.Data.NextCursor)
}

// TestHTTP_SearchEnvs 验证 GET /env/search 搜索接口
func TestHTTP_SearchEnvs(t *testing.T) {
	// 无参数搜索
	resp, body := httpGet(t, "/env/search")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /env/search status=%d", resp.StatusCode)
	}
	var r struct {
		Success bool `json:"success"`
		Data    struct {
			Items      interface{} `json:"items"`
			NextCursor string      `json:"nextCursor"`
			HasMore    bool        `json:"hasMore"`
			PageSize   int         `json:"pageSize"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		t.Fatalf("parse response: %v", err)
	}
	if !r.Success {
		t.Fatal("success=false")
	}
	t.Logf("GET /env/search 验证通过: pageSize=%d", r.Data.PageSize)
}

// TestHTTP_ListEnvTags 验证 GET /env/tags 返回去重标签列表
func TestHTTP_ListEnvTags(t *testing.T) {
	nameA := fmt.Sprintf("tags-test-a-%d", time.Now().UnixNano())
	nameB := fmt.Sprintf("tags-test-b-%d", time.Now().UnixNano())

	httpPost(t, "/env", map[string]interface{}{
		"name":    nameA,
		"version": "1.0.0",
		"tags":    []string{"shared-tag", "unique-tag-a"},
	})
	httpPost(t, "/env", map[string]interface{}{
		"name":    nameB,
		"version": "1.0.0",
		"tags":    []string{"shared-tag", "unique-tag-b"},
	})

	resp, body := httpGet(t, "/env/tags")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /env/tags status=%d body=%s", resp.StatusCode, string(body))
	}

	var r struct {
		Success bool     `json:"success"`
		Data    []string `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		t.Fatalf("parse response: %v", err)
	}
	if !r.Success {
		t.Fatal("success=false")
	}

	seen := make(map[string]int)
	for _, tag := range r.Data {
		seen[tag]++
	}
	for _, tag := range []string{"shared-tag", "unique-tag-a", "unique-tag-b"} {
		if seen[tag] == 0 {
			t.Fatalf("tag %q not found in response: %v", tag, r.Data)
		}
		if seen[tag] > 1 {
			t.Fatalf("tag %q duplicated in response: %v", tag, r.Data)
		}
	}

	t.Logf("GET /env/tags 验证通过: tags=%v", r.Data)
}

func TestHTTP_CreateEnv(t *testing.T) {
	// 使用时间戳避免重复创建冲突
	name := fmt.Sprintf("api-test-%d", time.Now().Unix())
	req := map[string]interface{}{
		"name":    name,
		"version": "1.0.0",
		"tags":    []string{"api-test"},
		"codeUrl": "https://git.example.com/api-test",
		"status":  "Init",
	}
	resp, body := httpPost(t, "/env", req)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("POST /env status=%d body=%s", resp.StatusCode, string(body))
	}
	t.Logf("POST /env: %d created %s-1.0.0", resp.StatusCode, name)

	// 重复创建应返回 409
	resp2, _ := httpPost(t, "/env", req)
	if resp2.StatusCode != http.StatusConflict {
		t.Errorf("POST /env duplicate expect 409 got %d", resp2.StatusCode)
	}
}

func TestHTTP_GetEnvByVersion(t *testing.T) {
	// 先创建
	name := fmt.Sprintf("get-test-%d", time.Now().Unix())
	httpPost(t, "/env", map[string]interface{}{
		"name": name, "version": "1.0.0", "codeUrl": "https://git.example.com",
	})

	resp, body := httpGet(t, fmt.Sprintf("/env/%s/1.0.0", name))
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /env/{name}/{version} status=%d body=%s", resp.StatusCode, string(body))
	}
	t.Logf("GET /env/%s/1.0.0: %d", name, resp.StatusCode)
}

func TestHTTP_EnvExists(t *testing.T) {
	name := fmt.Sprintf("exists-test-%d", time.Now().Unix())
	httpPost(t, "/env", map[string]interface{}{"name": name, "version": "1.0.0"})

	resp, body := httpGet(t, fmt.Sprintf("/env/%s/1.0.0/exists", name))
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /env/{name}/{version}/exists status=%d", resp.StatusCode)
	}
	var r struct {
		Data struct {
			Exists bool `json:"exists"`
		} `json:"data"`
	}
	json.Unmarshal(body, &r)
	if !r.Data.Exists {
		t.Errorf("env should exist")
	}
	t.Logf("GET /env/%s/1.0.0/exists: exists=%v", name, r.Data.Exists)

	// 不存在的 env
	resp2, body2 := httpGet(t, "/env/nonexist-xxx/9.9.9/exists")
	if resp2.StatusCode != http.StatusOK {
		t.Errorf("GET exists for nonexist status=%d", resp2.StatusCode)
	}
	json.Unmarshal(body2, &r)
	if r.Data.Exists {
		t.Errorf("nonexist env should have exists=false")
	}
}

func TestHTTP_GetEnvStatus(t *testing.T) {
	name := fmt.Sprintf("status-test-%d", time.Now().Unix())
	httpPost(t, "/env", map[string]interface{}{"name": name, "version": "1.0.0", "status": "Ready"})

	resp, body := httpGet(t, fmt.Sprintf("/env/%s/1.0.0/status", name))
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /env/{name}/{version}/status status=%d body=%s", resp.StatusCode, string(body))
	}
	t.Logf("GET /env/%s/1.0.0/status: %s", name, string(body))
}

func TestHTTP_UpdateEnv(t *testing.T) {
	name := fmt.Sprintf("update-test-%d", time.Now().Unix())
	httpPost(t, "/env", map[string]interface{}{
		"name": name, "version": "1.0.0", "tags": []string{"a"},
	})

	req := map[string]interface{}{
		"name": name, "version": "1.0.0",
		"tags": []string{"a", "b"},
		"deployConfig": map[string]interface{}{"memory": "4G"},
	}
	resp, body := httpPut(t, fmt.Sprintf("/env/%s/1.0.0", name), req)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("PUT /env/{name}/{version} status=%d body=%s", resp.StatusCode, string(body))
	}
	t.Logf("PUT /env/%s/1.0.0: %d", name, resp.StatusCode)
}

func TestHTTP_ReleaseEnv(t *testing.T) {
	name := fmt.Sprintf("release-test-%d", time.Now().Unix())
	httpPost(t, "/env", map[string]interface{}{"name": name, "version": "1.0.0"})

	resp, body := httpPost(t, fmt.Sprintf("/env/%s/1.0.0/release", name), nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("POST /env/{name}/{version}/release status=%d body=%s", resp.StatusCode, string(body))
	}
	t.Logf("POST /env/%s/1.0.0/release: %d", name, resp.StatusCode)

	// 重复 release 应返回 403
	resp2, _ := httpPost(t, fmt.Sprintf("/env/%s/1.0.0/release", name), nil)
	if resp2.StatusCode != http.StatusForbidden {
		t.Errorf("POST release again expect 403 got %d", resp2.StatusCode)
	}
}

func TestHTTP_AciCallback(t *testing.T) {
	name := fmt.Sprintf("aci-test-%d", time.Now().Unix())
	httpPost(t, "/env", map[string]interface{}{"name": name, "version": "1.0.0"})

	req := map[string]string{"image": "myimg:v1"}
	resp, body := httpPost(t, fmt.Sprintf("/env/%s/1.0.0/aci_trigger", name), req)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("POST /env/{name}/{version}/aci_trigger status=%d body=%s", resp.StatusCode, string(body))
	}
	t.Logf("POST /env/%s/1.0.0/aci_trigger: %d", name, resp.StatusCode)
}

func TestHTTP_GetEnvNotFound(t *testing.T) {
	resp, _ := httpGet(t, "/env/nonexist-env/9.9.9")
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET nonexist env expect 404 got %d", resp.StatusCode)
	}
}

func TestHTTP_DataLoad(t *testing.T) {
	resp, body := httpGet(t, "/data?scenario=swe-verify-images&instance=default")
	// 可能 200 或 400（取决于 datasource 配置）
	t.Logf("GET /data: %d %s", resp.StatusCode, string(body))
}
