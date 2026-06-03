# AEnvironment 架构

AEnvironment 是一个用于大规模管理 AI Agent 环境的分布式平台。

---

## 两大领域

AEnvironment 分为两大领域：

| 领域 | 职责 | 核心组件 |
|---|---|---|
| **Development Side（开发侧）** | 环境的创建、构建和元数据存储 | AEnv CLI → envhub |
| **Traffic Side（运行时侧）** | 运行时调度和工具执行 | api-service → SDK → 沙箱实例 |

---

## 一、Development Side（开发侧）

```
环境开发者 ──(edit env)──→ AEnv CLI ──(push env)──→ envhub ──(store meta)──→ Redis
                                                       │
                                                       └──(trigger CI 可选)──→ CI Pipeline
```

### 组件说明

| 组件 | 做什么 |
|---|---|
| **环境开发者** | 创建和管理环境的人 |
| **AEnv CLI** | 命令行工具：`init`、`build`、`push`、`run` |
| **envhub** | 中央注册服务，存储环境定义和镜像元数据 |
| **CI（可选）** | 可选的持续集成流程，用于构建和测试环境 |
| **Redis** | 环境配置元数据存储 |

### 工作流程

1. **编辑环境**：开发者用 AEnv CLI 编辑环境配置
2. **推送环境**：通过 `aenv push` 将环境推送到 envhub
3. **CI 集成（可选）**：envhub 可触发 CI 流程进行构建和测试
4. **元数据存储**：envhub 将环境元数据存入 Redis 以供快速检索

---

## 二、Traffic Side（运行时侧）

```
RL/Agent ──(1. create env)──→ AEnv SDK ──(2. request)──→ api-service
                                                              │
                                              ┌───────────────┼───────────────┐
                                              │               │               │
                                        (3. 创建沙箱)   (pull env meta)  (其他引擎)
                                              │               │               │
                                          Controller       envhub         未来引擎
                                              │
                                          (4. 调度 K8s)
                                              │
                                          K8s Pod
                                              │
                                          (5. 部署沙箱)
                                              │
                                          ┌───┴───┐
                                          │ 沙箱   │
                                          │ SDK    │
                                          │ MCP工具 │
                                          └───────┘
```

### 组件说明

| 组件 | 做什么 |
|---|---|
| **RL/Agent** | 使用环境的强化学习 Agent 或 AI Agent |
| **AEnv SDK** | 与平台交互的客户端 SDK |
| **api-service** | API 网关，管理环境实例 + MCP 代理 |
| **Controller** | K8s 编排层，管理 Pod 生命周期（仅支持 K8s） |
| **沙箱** | 运行中的环境实例，内部包含 AEnv SDK + MCP 工具 |

### 完整工作流程（12 步）

| 步骤 | 动作 |
|---|---|
| 1 | RL/Agent 通过 AEnv SDK 请求创建环境实例 |
| 2 | SDK 向 api-service 发送请求 |
| 3 | api-service 从 envhub 拉取环境元数据 |
| 4 | api-service 请求 Controller 创建沙箱 |
| 5 | Controller 通过 K8s 调度 Pod 创建 |
| 6 | K8s 部署沙箱实例 |
| 7 | AEnv SDK 通过 api-service（作为代理）调用工具 |
| 8 | api-service 将请求代理到沙箱内的 AEnv SDK |
| 9 | 沙箱内 SDK 执行 MCP 工具/函数 |
| 10-12 | 结果沿原路返回：沙箱 → api-service → 客户端 SDK → Agent |

---

## 三、沙箱引擎架构

AEnvironment 设计为支持**多种沙箱引擎**的可插拔架构。

### 沙箱引擎接口

```go
type EnvInstanceService interface {
   GetEnvInstance(id string) (*models.EnvInstance, error)
   CreateEnvInstance(req *backend.Env) (*models.EnvInstance, error)
   DeleteEnvInstance(id string) error
   ListEnvInstances(envName string) ([]*models.EnvInstance, error)
   Warmup(req *backend.Env) error
   Cleanup() error
}
```

### 当前实现：Kubernetes

Kubernetes 是当前唯一的生产级沙箱引擎：

- **Pod 管理**：创建、获取、列举、删除 Pod
- **模板系统**：支持单容器和双容器两种 Pod 模板
- **状态缓存**：内存中的 Pod 状态缓存
- **Watch API**：实时 Pod 状态更新

---

## 四、核心组件详解

### api-service

所有客户端请求的入口，提供统一接口。

| 功能 | 说明 |
|---|---|
| REST API | 环境管理标准 HTTP 端点 |
| MCP Gateway | MCP 协议支持，消息代理路由 |
| 沙箱引擎适配 | 适配不同沙箱引擎（K8s、ASandbox、E2B、Ray 等） |
| 代理通信 | 在客户端 SDK 和沙箱内 SDK 之间代理请求 |
| 认证 | API Key 和 Token 认证 |
| 限流 | 请求限流和配额 |

**目录结构：**
```
api-service/
├── controller/     # 请求处理（环境实例、MCP 代理）
├── middleware/     # 认证、日志、限流、指标
├── models/         # 数据模型
└── service/        # 业务逻辑
```

**端口：**
- `:8080` — 主 API 服务（控制面）
- `:8081` — MCP Gateway（数据面）

### Controller

管理环境生命周期，与 Kubernetes 交互。**仅支持 K8s 引擎。**

```
controller/
├── cmd/                        # 入口
├── controllers/                # K8s 控制器
├── pkg/
│   ├── aenvhub_http_server/   # HTTP 服务和 Pod 处理器
│   ├── http_server/            # Pod 模板工具
│   └── model/                  # 数据模型
└── deploy/
    └── pod_templates/          # Pod 模板定义
```

### envhub

环境定义和容器镜像的中央注册中心。

| 功能 | 说明 |
|---|---|
| 环境注册 | 存储和检索环境定义 |
| 镜像管理 | 容器镜像存储和分发 |
| 版本控制 | 语义化版本和版本历史 |
| 发现 | 搜索和浏览可用环境 |

---

## 五、数据流

### 开发侧流程

```
开发者 → CLI 编辑环境 → push 到 envhub → (可选 CI) → 存入 Redis
```

### 运行时流程

```
Agent → SDK: 创建环境实例
SDK → api-service: 创建请求
api-service → envhub: 拉取环境元数据
api-service → Controller: 创建沙箱
Controller → K8s: 调度 Pod
K8s → 沙箱: 部署
沙箱就绪 ← 逐层返回 ← Agent 收到通知

Agent → SDK: call_tool("search", {...})
SDK → api-service: 工具调用请求
api-service → 沙箱内 SDK: 代理请求
沙箱 → MCP Server: 执行工具函数
结果原路返回 → Agent
```

### 工具调用链路

```
Agent → env.call_tool("search", {...})
       → MCP Server: tools/call
              → 执行 Python 函数
              ← 返回结果
       ← ToolResult
```

---

## 六、Pod 模板

Controller 支持两种 Pod 模板：

### 单容器模板（默认）

单容器运行整个环境，MCP Server 在容器内暴露 `:8081` 端口，健康检查访问 `/health`。

### 双容器模板

主容器 + Sidecar 容器，通过 `emptyDir` 卷共享数据。适用于需要额外服务的场景。

---

## 七、安全模型

```
客户端 → API Gateway（DMZ 区）
              ↓
         api-service（私有网络）
              ↓
         Controller（私有网络）
              ↓
         沙箱 Pod（网络隔离，沙箱之间不互通）
```

---

## 八、可观测性

| 组件 | 关键指标 |
|---|---|
| **api-service** | 请求速率、延迟、错误率、活跃实例数 |
| **Controller** | Pod 操作数、缓存大小、引擎调用 |
| **envhub** | 推送/拉取耗时、缓存命中率、注册错误 |

---

## 九、高可用

Controller 通过 Kubernetes Lease 资源实现 Leader 选举：

- 只有 Leader 实例处理 HTTP 请求
- Leader 不可用时自动故障转移
- 多个 Standby 实例提供冗余

---

## 十、未来规划

- **新沙箱引擎**：ASandbox（高性能）、E2B（安全隔离）、Ray（分布式计算）、Firecracker（VM 级隔离）
- **日志系统**：实时日志流、结构化日志、集中收集
- **分布式追踪**：OpenTelemetry 支持
- **认证增强**：JWT、RBAC
