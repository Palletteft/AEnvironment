# EnvHub API 文档

> 供调用方参考的 EnvHub 服务 API 说明文档

**Base URL**: `http://localhost:8080`（默认端口 8080，可通过 `--port` 参数修改）

**通用响应格式**:

```json
{
  "success": true,
  "code": 0,
  "message": "",
  "data": { ... }
}
```

**错误响应**:

```json
{
  "success": false,
  "code": 400,
  "message": "错误描述",
  "data": null
}
```

---

## 一、环境管理 API

### 1.1 获取环境列表（服务端）

**用途**: 供服务端调用，返回全部环境，无分页。

| 项目 | 说明 |
|------|------|
| 方法 | `GET` |
| 路径 | `/env` |
| 参数 | 无 |

**响应示例**:

```json
{
  "success": true,
  "code": 0,
  "message": "",
  "data": [
    {
      "id": "prod-2.0.0",
      "name": "prod",
      "version": "2.0.0",
      "versions": ["2.0.0", "1.0.0"],
      "backend": "sandbox",
      "owner": "",
      "description": "",
      "tags": ["production"],
      "code_url": "https://git.example.com/repo",
      "status": 8,
      "artifacts": [],
      "build_config": {},
      "deploy_config": {},
      "created_at": "2025-01-01T00:00:00Z",
      "updated_at": "2025-01-01T00:00:00Z"
    }
  ]
}
```

**说明**: 按 `name` 分组，每个环境返回最新版本详情及该环境的所有版本号列表 `versions`。

---

### 1.2 获取环境列表（前端分页）

**用途**: 供前端调用，游标分页。

| 项目 | 说明 |
|------|------|
| 方法 | `GET` |
| 路径 | `/env/list` |
| 参数 | 见下表 |

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| cursor | string | 否 | 上一页返回的 `nextCursor`，首页传空或不传 |
| pageSize | int | 否 | 每页条数，默认 10，最大 100 |

**请求示例**:

```
GET /env/list
GET /env/list?pageSize=20
GET /env/list?cursor=prod&pageSize=10
```

**响应示例**:

```json
{
  "success": true,
  "code": 0,
  "message": "",
  "data": {
    "items": [
      {
        "id": "prod-2.0.0",
        "name": "prod",
        "version": "2.0.0",
        "versions": ["2.0.0", "1.0.0"],
        "backend": "sandbox",
        "tags": ["production"],
        "status": 8,
        ...
      }
    ],
    "nextCursor": "staging",
    "hasMore": true,
    "pageSize": 10
  }
}
```

---

### 1.3 搜索环境

**用途**: 按环境名称、标签搜索，支持游标分页。

| 项目 | 说明 |
|------|------|
| 方法 | `GET` |
| 路径 | `/env/search` |
| 参数 | 见下表 |

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| name | string | 否 | 环境名称模糊匹配（包含即匹配） |
| tag | string | 否 | 标签精确匹配 |
| cursor | string | 否 | 分页游标 |
| pageSize | int | 否 | 每页条数，默认 10，最大 100 |

**请求示例**:

```
GET /env/search
GET /env/search?name=prod
GET /env/search?tag=production
GET /env/search?name=prod&tag=production&pageSize=20
GET /env/search?name=prod&cursor=prod-2&pageSize=10
```

**响应格式**: 与 1.2 相同，返回 `items`、`nextCursor`、`hasMore`、`pageSize`。

---

### 1.4 获取环境标签列表

**用途**: 返回当前所有环境的去重标签列表，供前端筛选。

| 项目 | 说明 |
|------|------|
| 方法 | `GET` |
| 路径 | `/env/tags` |

**请求示例**:

```
GET /env/tags
```

**响应示例**:

```json
{
  "success": true,
  "code": 0,
  "message": "",
  "data": ["docker", "mcp", "sandbox"]
}
```

---

### 1.5 创建环境

| 项目 | 说明 |
|------|------|
| 方法 | `POST` |
| 路径 | `/env` |
| Content-Type | `application/json` |

**请求体**:

```json
{
  "name": "prod",
  "version": "1.0.0",
  "tags": ["production", "stable"],
  "codeUrl": "https://git.example.com/repo",
  "buildConfig": {},
  "deployConfig": {},
  "artifacts": [],
  "status": "Init"
}
```

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| name | string | 是 | 环境名称 |
| version | string | 是 | 版本号 |
| tags | []string | 否 | 标签列表 |
| codeUrl | string | 否 | 代码仓库 URL |
| buildConfig | object | 否 | 构建配置 |
| deployConfig | object | 否 | 部署配置 |
| artifacts | []Artifact | 否 | 制品列表 |
| status | string | 否 | 状态：Init/Pending/Creating/Created/Testing/Verified/Ready/Released/Failed |

**响应**: `{ "success": true, "data": true }`

**参数校验**: `name` 和 `version` 为必填项，未传或为空时返回 400。

**错误**:
- `400 Bad Request`: 请求格式错误 / 缺少必填参数 name 或 version
- `409 Conflict`: 同名同版本环境已存在

---

### 1.6 更新环境

| 项目 | 说明 |
|------|------|
| 方法 | `PUT` |
| 路径 | `/env/{name}/{version}` |
| Content-Type | `application/json` |

**路径参数**: `name` 环境名称，`version` 版本号

**请求体**: 与创建接口相同，各字段可选，仅传需要更新的字段。

**响应**: `{ "success": true, "data": true }`

**错误**:
- `404 Not Found`: 环境不存在
- `403 Forbidden`: 环境已发布，不可更新

---

### 1.7 获取环境最新版本

**用途**: 不指定版本号，直接获取该环境的最新版本详情及所有版本列表。

| 项目 | 说明 |
|------|------|
| 方法 | `GET` |
| 路径 | `/env/{name}` |

**请求示例**:

```
GET /env/prod
```

**响应示例**:

```json
{
  "success": true,
  "code": 0,
  "message": "",
  "data": {
    "id": "prod-2.0.0",
    "name": "prod",
    "version": "2.0.0",
    "versions": ["2.0.0", "1.0.0"],
    "backend": "sandbox",
    "owner": "",
    "description": "",
    "tags": ["production"],
    "code_url": "https://git.example.com/repo",
    "status": 8,
    "artifacts": [],
    "build_config": {},
    "deploy_config": {},
    "created_at": "2025-01-01T00:00:00Z",
    "updated_at": "2025-01-01T00:00:00Z"
  }
}
```

**说明**: 自动选取语义版本号最大的版本。响应中 `versions` 字段包含该环境的所有版本号（降序）。

### 1.7A 兼容模式获取环境详情

**用途**: 当环境名包含 `/`、`%`、`?`、`#`、空格等 URL 路径保留字符时，使用 query 参数查询详情，避免 path 参数被错误切分或截断。

| 项目 | 说明 |
|------|------|
| 方法 | `GET` |
| 路径 | `/env-detail` |

**查询参数**:

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| name | string | 是 | 环境名称，使用 query 传递 |
| version | string | 否 | 版本号；不传时返回最新版本 |

**请求示例**:

```
GET /env-detail?name=bad%2Fname%25%3F%23+env
GET /env-detail?name=bad%2Fname%25%3F%23+env&version=1.0.0
```

**响应格式**: 与 `GET /env/{name}` 和 `GET /env/{name}/{version}` 相同。

---

### 1.7 获取环境指定版本

| 项目 | 说明 |
|------|------|
| 方法 | `GET` |
| 路径 | `/env/{name}/{version}` |

**请求示例**:

```
GET /env/prod/1.0.0
```

**响应示例**:

```json
{
  "success": true,
  "code": 0,
  "message": "",
  "data": {
    "id": "prod-1.0.0",
    "name": "prod",
    "version": "1.0.0",
    "versions": ["2.0.0", "1.0.0"],
    "backend": "sandbox",
    "owner": "",
    "description": "",
    "tags": ["production"],
    "code_url": "https://git.example.com/repo",
    "status": 8,
    "artifacts": [],
    "build_config": {},
    "deploy_config": {},
    "created_at": "2025-01-01T00:00:00Z",
    "updated_at": "2025-01-01T00:00:00Z"
  }
}
```

**说明**: 返回指定版本的详情。响应中同样包含 `versions` 字段。

---

### 1.8 检查环境是否存在（原 1.7）

| 项目 | 说明 |
|------|------|
| 方法 | `GET` |
| 路径 | `/env/{name}/{version}/exists` |

**响应示例**:

```json
{
  "success": true,
  "data": {
    "exists": true,
    "status": 8
  }
}
```

`exists` 为 `false` 时无 `status` 字段。

---

### 1.9 获取环境状态

| 项目 | 说明 |
|------|------|
| 方法 | `GET` |
| 路径 | `/env/{name}/{version}/status` |

**响应示例**:

```json
{
  "success": true,
  "data": {
    "status": "Ready"
  }
}
```

**状态枚举**: Init, Pending, Creating, Created, Testing, Verified, Ready, Released, Failed

---

### 1.10 发布环境

| 项目 | 说明 |
|------|------|
| 方法 | `POST` |
| 路径 | `/env/{name}/{version}/release` |
| 请求体 | 无 |

**响应**: `{ "success": true, "data": true }`

**错误**:
- `404 Not Found`: 环境不存在
- `403 Forbidden`: 环境已发布

---

### 1.11 获取环境存储签名 URL

| 项目 | 说明 |
|------|------|
| 方法 | `POST` |
| 路径 | `/env/{name}/{version}/sign` |

**说明**: 生成 OSS 预签名 URL，用于环境存储的上传/下载。需配置 OSS 后可用。

**响应**: `{ "success": true, "data": "env-key" }`

---

### 1.12 ACI 构建回调

| 项目 | 说明 |
|------|------|
| 方法 | `POST` |
| 路径 | `/env/{name}/{version}/aci_trigger` |
| Content-Type | `application/json` |

**请求体**:

```json
{
  "image": "registry.example.com/prod:1.0.0"
}
```

**说明**: CI 构建完成后回调，用于更新环境镜像信息。需配置 template-id 和 callback-url。

---

## 二、数据源 API

### 2.1 加载数据

| 项目 | 说明 |
|------|------|
| 方法 | `GET` |
| 路径 | `/data` |

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| scenario | string | 是 | 场景 |
| instance | string | 是 | 实例标识 |

**请求示例**: `GET /data?scenario=xxx&instance=yyy`

**响应**: `{ "success": true, "data": { ... } }`

---

## 三、健康检查

### 3.1 主服务健康检查

| 项目 | 说明 |
|------|------|
| 方法 | `GET` |
| 路径 | `/health` |

**响应**: `{ "status": "ok", ... }`

---

### 3.2 指标服务健康检查

| 项目 | 说明 |
|------|------|
| 方法 | `GET` |
| 路径 | `:9091/health` |

**说明**: 指标服务默认端口 9091，可通过 `--metrics-port` 修改。

---

## 四、代码浏览 API（Pipeline）

### 4.1 获取代码文件树

**用途**: 浏览存储在 S3 中的代码快照目录结构，供前端展示文件树。

| 项目 | 说明 |
|------|------|
| 方法 | `GET` |
| 路径 | `/pipeline/tree` |
| 参数 | 见下表 |

| 参数 | 类型 | 必填 | 默认值 | 说明 |
|------|------|------|--------|------|
| s3_path | string | 是 | - | S3 路径，如 `s3://pipeline_code/ns/repo/v001` |
| path | string | 否 | `""` | 子目录相对路径，默认为根目录 |
| max_depth | int | 否 | `3` | 递归深度，范围 1-6 |

**请求示例**:

```
GET /pipeline/tree?s3_path=s3://pipeline_code/myenv/v1
GET /pipeline/tree?s3_path=s3://pipeline_code/myenv/v1&path=src&max_depth=2
```

**响应示例**:

```json
{
  "success": true,
  "code": 0,
  "message": "",
  "data": {
    "s3_path": "s3://pipeline_code/myenv/v1",
    "path": "",
    "tree": [
      {
        "name": "src",
        "type": "folder",
        "path": "src",
        "children": [
          {
            "name": "models",
            "type": "folder",
            "path": "src/models",
            "children": [
              { "name": "__init__.py", "type": "file", "path": "src/models/__init__.py" },
              { "name": "user.py", "type": "file", "path": "src/models/user.py" }
            ],
            "children_loaded": true
          },
          { "name": "app.py", "type": "file", "path": "src/app.py" },
          { "name": "utils.py", "type": "file", "path": "src/utils.py" }
        ],
        "children_loaded": true
      },
      { "name": "main.py", "type": "file", "path": "main.py" },
      { "name": "README.md", "type": "file", "path": "README.md" },
      { "name": "requirements.txt", "type": "file", "path": "requirements.txt" }
    ]
  }
}
```

**节点字段说明**:

| 字段 | 类型 | 说明 |
|------|------|------|
| name | string | 文件/文件夹名 |
| type | string | `file` 或 `folder` |
| path | string | 相对于 S3 prefix 的完整路径 |
| children | []node | 子节点（仅 folder） |
| children_loaded | bool | 子节点是否已加载（超出 max_depth 时为 false） |

**排序规则**: 文件夹在前，文件在后，同类型按名称字母排序。

---

### 4.2 获取代码文件内容

**用途**: 读取 S3 中某个文件的文本内容，供前端代码预览。

| 项目 | 说明 |
|------|------|
| 方法 | `GET` |
| 路径 | `/pipeline/file` |
| 参数 | 见下表 |

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| s3_path | string | 是 | S3 路径，如 `s3://pipeline_code/ns/repo/v001` |
| file_path | string | 是 | 文件相对路径，如 `src/app.py` |

**请求示例**:

```
GET /pipeline/file?s3_path=s3://pipeline_code/myenv/v1&file_path=main.py
```

**响应示例**:

```json
{
  "success": true,
  "code": 0,
  "message": "",
  "data": {
    "s3_path": "s3://pipeline_code/myenv/v1",
    "file_path": "main.py",
    "content": "print('hello world')\n"
  }
}
```

**安全限制**: `file_path` 不允许包含 `..`，不允许前后有空格。

**错误**:
- `400 Bad Request`: 缺少必填参数或 file_path 不合法
- `502 Bad Gateway`: S3 读取失败（如文件不存在）
- `503 Service Unavailable`: OSS/S3 未配置

---

## 五、数据模型

### Env 环境对象

| 字段 | 类型 | 说明 |
|------|------|------|
| id | string | 逻辑标识，格式 `name-version` |
| name | string | 环境名称 |
| version | string | 版本号 |
| backend | string | 后端容器类型: sandbox / k8s / standard / faas / local |
| owner | string | 所有者 |
| description | string | 描述 |
| tags | []string | 标签 |
| code_url | string | 代码仓库 URL |
| status | int | 状态枚举值 |
| artifacts | []Artifact | 制品列表 |
| build_config | object | 构建配置 |
| deploy_config | object | 部署配置 |
| created_at | string | 创建时间 ISO8601 |
| updated_at | string | 更新时间 ISO8601 |

### EnvWithVersions（列表项）

在 Env 基础上增加 `versions` 字段：

| 字段 | 类型 | 说明 |
|------|------|------|
| versions | []string | 该环境的所有版本号，按语义版本从大到小排序 |

### Artifact 制品

| 字段 | 类型 | 说明 |
|------|------|------|
| id | string | 制品 ID |
| type | string | 类型 |
| content | string | 内容 |

### PipelineTreeNode 文件树节点

| 字段 | 类型 | 说明 |
|------|------|------|
| name | string | 文件/文件夹名称 |
| type | string | `file` 或 `folder` |
| path | string | 相对于 S3 prefix 的路径 |
| children | []PipelineTreeNode | 子节点列表（仅 folder，可选） |
| children_loaded | bool | 子节点是否已加载（超出 max_depth 时为 false） |

---

## 六、HTTP 状态码

| 状态码 | 说明 |
|--------|------|
| 200 | 成功 |
| 400 | 请求参数错误 |
| 403 | 禁止操作（如已发布环境不可更新） |
| 404 | 资源不存在 |
| 409 | 冲突（如重复创建） |
| 500 | 服务器内部错误 |
| 503 | 服务不可用（如 OSS 未配置） |
