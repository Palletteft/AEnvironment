# AEnvironment 学习笔记

## 一、平台全局概览

Compass Admin 是一个**大模型研发工作台**，由 5 个子项目组成：

| 项目 | 角色 | 语言 |
|---|---|---|
| astrolabe-web | 前端 | TypeScript (Next.js) |
| astrolabe-server | 后端控制面 | Python (FastAPI) |
| AEnvironment | Agent/RL 环境平台 | Python SDK + Go 服务 |
| datasets | 数据集 SDK | Python |
| tb-reader-service | TensorBoard 读取 | — |

各项目关系：`astrolabe-web → astrolabe-server → AEnvironment SDK / datasets SDK`

核心业务流程：
- **普通业务**：前端 → server CRUD → MySQL
- **评测执行**：server 创建任务 → lm-evaluation-harness 执行 → 回调 server
- **Agent 环境**：server 创建评测任务（`requires_aenv=1`）→ AEnvironment SDK 创建沙箱 → Agent 在沙箱中执行工具调用

---

## 二、AEnvironment 是什么

AEnvironment 是一个 **Agent 环境平台**，核心理念是 "Everything as Environment"——将代码沙箱、终端、知识库、下游 Agent 等统一抽象为可复用的"环境"，所有环境通过同一套 MCP 接口对外暴露。

### 解决了什么问题

没有 AEnvironment 之前，Compass Admin 只能做传统 LLM 评测（prompt → 模型 → 对答案 → 分数），无法评 Agent。Agent 评测的核心矛盾：Agent 需要执行任意代码，但平台不能让用户代码跑在服务器上。

AEnvironment 用**沙箱 Pod 隔离**解决了这个问题：
- Agent 在沙箱里可以执行命令、读写文件、装依赖
- Pod 销毁后一切清除，不影响平台
- MCP 协议提供统一的工具发现和调用标准

### 为什么需要

1. **隔离**：每个 Agent 跑在独立的 K8s Pod 里，互不影响
2. **安全**：Agent 的任意命令在沙箱中执行，不影响平台
3. **弹性**：Pod 用完就删，TTL 兜底，不泄漏资源
4. **标准化**：MCP 协议统一工具发现和调用，任何 Agent 框架都能用
5. **可观测**：实时日志、健康检查、链路追踪

---

## 三、架构总览

```
┌────────────────────────────────────────────────────────────┐
│  astrolabe-web (前端) ──→ astrolabe-server (后端)            │
│                                │                            │
│                    ┌───────────┼───────────┐                │
│                    ▼           ▼           ▼                │
│              Google Sheet  lm-eval    AEnvironment SDK      │
│              (传统评测)   (harness)   (Agent 评测)           │
│                                          │                  │
│                           ┌──────────────┼──────────────┐   │
│                           ▼              ▼              ▼   │
│                     api-service    MCP Proxy      BuildBot  │
│                     (Go, 控制面)   (Go, 路由)    (远程构建)  │
│                           │              │                  │
│                           ▼              │                  │
│                       Controller         │                  │
│                       (K8s 调度)         │                  │
│                           │              │                  │
│                           ▼              ▼                  │
│                      ┌──────────────────────┐               │
│                      │     K8s 集群          │               │
│                      │  ┌────────────────┐  │               │
│                      │  │  Sandbox Pod    │  │               │
│                      │  │  MCP Server     │◄─┘               │
│                      │  │  :8081          │                  │
│                      │  └────────────────┘                  │
│                      └──────────────────────────────────────┘
└────────────────────────────────────────────────────────────┘
```

### 控制面 vs 数据面分离

- **控制面**（api-service, 端口 8080）：负责 K8s Pod 的创建/删除/查询
- **数据面**（MCP Proxy, 端口 8081）：负责工具调用的 HTTP 路由代理

分离的原因：创建实例是低频操作（一次），工具调用是高频操作（Agent 每一步都要调），分开部署可以独立扩缩容。

---

## 四、MCP 协议

### MCP 是什么

MCP（Model Context Protocol）是 Anthropic 在 2024 年底发布的开放协议，定义了 AI 模型与外部工具/数据源之间的通信标准。

### 核心概念

- **传输层**：stdio（本地进程）、SSE（服务端推送）、Streamable HTTP（双向 HTTP 流，AEnvironment 用的）
- **消息格式**：JSON-RPC 2.0
- **标准操作**：`tools/list`（发现工具）、`tools/call`（执行工具）、`resources/list`、`prompts/list`、`initialize`（握手）

### MCP vs 传统 REST API

| | 传统 REST | MCP |
|---|---|---|
| 工具发现 | 每个工具一个端点，需提前知道 | `tools/list` 自动发现 |
| 集成成本 | O(N)，每个工具写适配 | O(1)，统一协议 |
| 工具描述 | 靠文档 | 自带 JSON Schema |
| 生态 | 碎片化 | LLM 框架原生支持 |

### FastMCP vs MCP

- **MCP**：协议规范（文档），定义了消息格式和交互流程
- **FastMCP**：MCP 的 Python 实现库，提供 `FastMCP`（服务端）和 `Client`（客户端）两个类

FastMCP 之于 MCP，就像 FastAPI 之于 HTTP 协议。

---

## 五、AEnvironment 三层工具来源

### 1. 内置沙箱工具（Go 实现）

10 个工具，在 api-service 的 `sandbox_tools.go` 中注册，MCP Proxy 直接拦截执行：

```
sandbox_execute_command  sandbox_read_file    sandbox_write_file
sandbox_read_file_bytes  sandbox_write_file_bytes  sandbox_write_files
sandbox_list_dir          sandbox_mkdir        sandbox_remove
sandbox_file_exists
```

### 2. Option A：手写 Python 工具

通过 `@register_tool` 装饰器注册，代码在 Pod 内的 MCP Server 进程中执行。

```python
@register_tool
def echo_tool(content: str) -> Dict[str, Any]:
    """接收输入内容并返回结构化响应"""
    return {"original_content": content, "processed_content": f"处理结果: {content}"}
```

### 3. Option B：聚合外部 MCP Server

通过 `mcp_config.json` 声明外部 MCP Server，`mcp_gateway.py` 自动连接并发现工具，生成 wrapper 函数注册到 ToolRegistry。

```json
{
  "mcpServers": {
    "duckduckgo": {
      "command": "uvx",
      "args": ["duckduckgo-mcp-server"]
    }
  }
}
```

三种来源的工具最终汇入同一个 `ToolRegistry`，Agent 看到的是统一的工具列表，不区分来源。

---

## 六、Tool vs Function vs Reward

### 通信协议对比

| | Tool | Function | Reward |
|---|---|---|---|
| 协议 | MCP tools/call | HTTP REST | HTTP POST /task/reward |
| 调用方 | Agent / LLM | 外部系统 | RL 训练框架 |
| 发现方式 | MCP tools/list | /functions/list | /functions/list |
| 注册方式 | `@register_tool` | `@register_function` | `@register_reward` |

### 为什么不能合并

- Tool 走 MCP，有标准化的发现和调用协议，LLM 自动发现
- Function 走 REST，外部系统（RL 框架、监控）按自己节奏主动调用，不需要 LLM 参与
- 关注点分离：Agent 关心的走 Tool，平台关心的走 Function

---

## 七、SDK 核心模块

### 1. ToolRegistry（tool.py）

全局单例，管理所有 `@register_tool` 注册的工具。装饰器自动完成：
- `inspect.signature()` 提取参数名、类型、默认值
- `get_type_hints()` 提取类型 → 映射为 JSON Schema
- `func.__doc__` 作为工具描述
- 打包为 `Tool` Pydantic 模型

### 2. FunctionRegistry（function_registry.py）

管理 `@register_function`、`@register_reward`、`@register_health` 注册的函数，将函数注册为 FastMCP 的自定义 HTTP 端点。

```python
@register_function            → /functions/{func_name}
@register_reward              → /task/reward
@register_health              → /health
```

### 3. Environment 客户端（environment.py）

核心类，异步上下文管理器，封装沙箱生命周期：

```
__init__ → initialize → _create_env_instance → wait_for_ready → _wait_for_healthy
→ call_tool / call_reward / call_function
→ release（删除实例 + 关闭 MCP 连接）
```

关键设计：
- **async context manager**：`__aexit__` 保证资源一定释放
- **控制面/数据面分离**：`aenv_control_url` vs `aenv_data_url`
- **健康检查轮询**：每 2 秒，超时 300 秒
- **MCP client 懒加载 + 复用**：`_get_mcp_client()`
- **asyncio.Lock 防重入**：`_ensure_initialized()`

### 4. URL 解析（endpoints.py）

根据环境（live/test）和覆盖参数，构建 5 个运行时 URL：

```python
AEnvRuntimeURLs(
    control_url,         # api-service
    data_url,            # MCP Proxy /mcp
    health_url,          # /health
    reward_url,          # /task/reward
    functions_base_url,  # /functions
)
```

### 5. Scheduler Client（scheduler_client.py）

与 api-service 的 HTTP 通信客户端，封装：
- `create_env_instance`（POST /env-instance）
- `get_env_instance`（GET /env-instance/{id}）
- `delete_env_instance`（DELETE /env-instance/{id}）
- `wait_for_status`（轮询直到目标状态）

重试机制：指数退避 + 随机抖动。

---

## 八、MCP Server（mcp_server.py）

沙箱 Pod 内的入口进程，基于 FastMCP：

1. `load_tools_from_directory(src/)`：用 `importlib` 动态执行 `.py` 文件，`@register_tool` 装饰器自动注册到 `ToolRegistry`
2. `_setup_tools()`：从 `ToolRegistry` 取出工具，逐个用 `self.mcp.tool()(tool_func)` 注册到 FastMCP
3. `self.mcp.run(transport="streamable-http", host="0.0.0.0", port=8081)`：启动 HTTP 服务

额外注册 `/functions/list` 自定义端点，按 reward/health/functions 三类返回注册的函数。

---

## 九、CLI 工具链

### aenv init

脚手架初始化，复制模板（`cli/templates/default/`）到目标目录，生成：
```
helloworld/
├── config.json          # 环境配置（name, version, buildConfig, deployConfig）
├── Dockerfile           # 基于基础镜像，ENTRYPOINT 启动 MCP Server
├── mcp_config.json      # Option B 的外部 MCP Server 配置
├── requirements.txt     # Python 依赖
├── servers.yaml         # MCP Gateway 配置文件
└── src/
    ├── custom_env.py    # 开发者写 @register_tool 的地方
    └── mcp_gateway.py   # 聚合外部 MCP Server 的引擎
```

### aenv run

本地启动 MCP Server（端口 8081）+ MCP Inspector（端口 6274），用于调试。

### aenv build

构建 Docker 镜像。两种模式：
- **本地构建**：调本地 Docker daemon
- **远程构建**：上传源码到 USS → BuildBot 触发远程构建 → 流式拉取构建日志

构建完成后回写镜像引用到 `config.json` 的 `artifacts` 字段。

### aenv push

上传源码到 USS + 把 `config.json` 注册到 EnvHub。

---

## 十、MCP 全链路

### 工具注册链路

```
你写 @register_tool
  → ToolRegistry 管理元数据
  → aenv build 打包进 Docker 镜像
  → aenv push 注册到 EnvHub
  → Pod 启动 → MCP Server 的 load_tools_from_directory
  → _setup_tools → self.mcp.tool()(tool_func)
  → FastMCP 内部注册表
```

### 工具调用链路

```
SDK call_tool("echo_tool", {"content": "hello"})
  → FastMCP Client (StreamableHttpTransport)
  → JSON-RPC 2.0 消息：{"method": "tools/call", "params": {"name": "echo_tool", ...}}
  → MCP Proxy (api-service)
    → 读 header: AEnvCore-MCPProxy-URL = http://10.0.0.42:8081
    → 转发到目标 Pod
  → Pod 内 MCP Server (FastMCP)
    → 查内部注册表，找到 echo_tool 函数
    → 执行 python 函数
    → 返回结果
```

### Header 路由机制

SDK 不能直连 Pod IP（10.0.0.x 是集群内部地址），MCP Proxy 通过 `AEnvCore-MCPProxy-URL` header 做路由代理。Header 信息在 `_wait_for_healthy()` 之前设置——`wait_for_status(RUNNING)` 返回了 Pod IP 后，立刻写入 `self.proxy_headers`。

---

## 十一、astrolabe-server 集成

### 数据库改动

- `compass_evaluate_tasks` 表：`+requires_aenv`、`+aenv_instance_id`
- `compass_admin_eval_category` 表：`+task_type`、`+requires_aenv`、`+agent_config`

### 5 个 API 端点

| 端点 | 用途 | 调用方 |
|---|---|---|
| GET /tasks/agent/running | 查询 Running 的 agent 任务 | eval 服务轮询 |
| POST /task/{id}/aenv-instance | 回写沙箱 instance_id | eval 服务 |
| GET /task/{id}/aenv-log | 读沙箱里的实时日志 | astrolabe-web 前端 |
| /inference_proxy/{id}/* | 代理推理请求 | 沙箱 Pod 里的 Agent |
| POST /evaluations/write/task | 创建任务（自动填入 requires_aenv） | 用户 |

### 分流逻辑

```
requires_aenv = 0  → 写 Google Sheet（老路，算法侧调度）
requires_aenv = 1  → eval 服务 + SDK（新路，AEnvironment 沙箱）
```

---

## 十二、Agent 评测完整链路

### SWE-Bench 评测例子

1. 用户在 astrolabe-web 创建评测任务（模型选 Claude Sonnet，基准选 SWE-Bench）
2. astrolabe-server 查 eval_category → task_type="agent", requires_aenv=1 → 写入 DB
3. eval 服务轮询到任务 → `Environment("swebench@2.0")` → SDK 创建沙箱 Pod
4. Pod 启动 → MCP Server 加载工具 → 健康检查通过 → 回写 `aenv_instance_id`
5. eval 服务在沙箱中 clone 代码仓库、写入 issue 描述
6. Agent 循环：模型决策 → `env.call_tool` → 在沙箱中执行 → 结果反馈 → 下一步
7. Agent 生成 patch → `env.call_reward` → 跑测试用例 → 出分数
8. `env.release()` 销毁沙箱 → 回写评测结果到 DB

### RL 训练例子

1. 每个 episode 创建一个全新沙箱（`Environment("tau2@1.5")`）
2. Agent 循环：模型推理 → 调工具 → 收奖励 → 观察更新 → 下一步
3. Episode 结束 → `model.update(total_reward)` → PPO 更新模型参数
4. 一万个 episode 后，模型学会了最优操作流程

---

## 十三、三种评测基准

| | SWE-Bench | TAU2-Bench | TerminalBench |
|---|---|---|---|
| 发布方 | Princeton | Meta | — |
| 测什么 | 修 bug 能力 | 业务操作能力 | 终端操作能力 |
| Agent 角色 | 软件工程师 | 客服/业务员 | 终端用户 |
| 核心挑战 | 理解大型代码仓库 | 理解 policy 文档 | 从裸终端输出中自主规划 |
| 工具来源 | 内置沙箱工具 | 环境动态注册 | 一个 tmux 终端 |
| 评估指标 | Resolved Rate | 任务完成率+奖励 | 任务完成率 |

---

## 十四、三类用户

```
你（环境平台开发者）
  → 提供 SDK + CLI + Go 服务 + EnvHub

算法工程师（评测用户）
  → 在 Web UI 上选模型 + 选基准 + 选环境 → 点提交 → 看分数
  → 不需要写代码

RL 训练工程师（训练用户）
  → 用 Python SDK 写训练循环
  → env.call_tool / env.call_reward → 驱动模型学习

环境开发者（环境创建者）
  → aenv init → 写工具 → aenv build → aenv push
  → 用你的 CLI 开发新环境并发布到 EnvHub
```

---

## 十五、关键设计决策

1. **控制面/数据面分离**：创建低频 / 调用高频，独立扩缩容
2. **async context manager**：保证资源释放，即使异常也不会泄漏
3. **两层健康检查**：Pod Running ≠ MCP Server 就绪，分开检查避免拿到未就绪的实例
4. **MCP Proxy 代理模式**：Pod IP 集群内部地址，SDK 从外部无法直连，Proxy 桥梁连接
5. **TTL 自动回收**：即使 eval 服务崩溃，沙箱到时间也会自动销毁
6. **ToolRegistry + FastMCP 两层注册**：ToolRegistry 提供框架无关的工具管理，FastMCP 提供 MCP 协议的暴露方式