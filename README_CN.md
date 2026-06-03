# AEnvironment

**"Everything as Environment"（万物皆环境）** — 面向 Agentic RL 和 Agent 的生产级环境平台

---

## 项目简介

AEnvironment 是面向 **Agentic RL（智能体强化学习）时代**的统一环境平台，核心理念是 **"Everything as Environment"**。通过扩展标准化的 MCP 协议，AEnvironment 为环境提供者、算法开发者和 Agent 开发者提供了开箱即用的基础设施，让他们专注于 Agent 能力本身，而非环境搭建的繁琐细节。

在蚂蚁集团内部，AEnvironment 作为关键的环境层技术，与 AReaL 强化学习框架深度集成，支撑大规模 Agentic RL 训练和 Agent 服务部署。

---

## 核心理念：万物皆环境

AEnvironment 把**一切都抽象为「环境」**——从简单的工具函数到复杂的多智能体系统，都通过统一的 `Environment` 接口访问。这种统一抽象让能力可以像积木一样注册、组合、替换，使 Benchmark 集成、RL 训练和 Agent 部署无缝汇聚在同一套基础设施上。

### 关键特性

| 特性 | 说明 |
|---|---|
| **内置 Benchmark** | 开箱即用的评测环境：TAU2-Bench、SWE-Bench、Terminal-Bench |
| **Agentic RL 训练集成** | 原生 MCP 支持 + OpenAI Agent SDK 兼容 |
| **Agent as Environment** | 把 Agent 本身当作环境，支持多 Agent 编排 |
| **快速开发到生产** | 定义工具 → 构建 → 部署，统一低门槛的 API 抽象 |

---

## 使用场景

### 场景一：Mini Program IDE（小程序 IDE）

构建 AI 驱动的小程序生成系统，Agent 利用 AEnvironment 作为标准环境基础设施：

```python
# Agent 使用 AEnvironment 工具创建 Web 应用
async with Environment("mini-program@1.0.0") as env:
    # Agent 可以调用 read_file, write_file, execute_python_code 等工具
    result = await env.call_tool("write_file", {
        "path": "index.html",
        "content": "<html>...</html>"
    })
```

要点：
- AEnvironment 作为基础设施提供标准化的工具和运行时能力
- Agent 通过多轮对话与用户交互
- MCP 工具包括文件操作、代码执行、验证工具
- 支持实时预览生成的应用

---

### 场景二：TAU2 RL 训练

使用 AReaL 框架 + TAU2 任务训练强化学习 Agent：

```python
# AReaL 训练入口
from aenv.examples.tau2_rl.agent import run_agent_return_reward

# 运行一个 episode 并返回 reward
reward = await run_agent_return_reward({
    "domain": "telecom",
    "task_id": "task_123"
})
```

要点：
- 与 AReaL 无缝集成进行 Agentic RL 训练
- 环境暴露 Reward Function 提供奖励信号
- Episode Runner 按回合执行 Agent，自动调用工具
- 支持大规模分布式 RL 训练

---

### 场景三：Agent as Environment（Agent 即环境）

AEnvironment 独特地支持**把 Agent 本身当作环境**，使多 Agent 编排、层级 Agent 系统、Agent 对抗测试成为可能：

```python
# Agent A 将 Agent B 当作环境来调用
async with Environment("agent-b@1.0.0") as agent_b:
    # 列出 Agent B 的可用工具
    tools = await agent_b.list_tools()

    # 调用 Agent B 的聊天工具
    response = await agent_b.call_tool("chat", {"message": "Hello!"})
    print(response.content)
```

这个设计让 Agent 可以像环境一样被编排和组合，支持复杂的多 Agent 场景——Agent 之间通过统一的接口互相调用。

---

## 内置环境

| 环境 | 描述 |
|---|---|
| **TAU2** | TAU2 Benchmark 的 RL 实验环境 |
| **Mini Terminal** | 轻量终端环境，支持 Bash 命令执行 |
| **TerminalBench** | Terminal Bench 评测环境 |
| **Knowledge Base** | 本地知识库搜索——将 `docs/knowledge-base/` 暴露为 MCP 工具 |

---

## 本地知识库

受 [OpenAI Harness Engineering](https://openai.com/index/harness-engineering/) 启发，AEnvironment 将代码仓库本身作为 **Agent 的系统记录（System of Record）**。Agent 无法访问 Slack、邮件或人类的头脑——它们需要的一切都必须存在于代码仓库中。

### 目录结构

```
AGENTS.md                           # 入口：约 100 行的目录索引，供 Agent 使用
docs/knowledge-base/
├── design-docs/                    # 设计决策文档（为什么这样构建）
│   ├── index.md                    # 设计文档目录及验证状态
│   ├── core-beliefs.md             # 核心原则（修改架构前必读）
│   ├── environment-abstraction.md  # "万物皆环境" 的设计理念
│   └── mcp-protocol-choice.md      # 为什么选择 MCP 作为通用接口
├── exec-plans/
│   ├── active/                     # 进行中的执行计划——开始新工作前先检查
│   ├── completed/                  # 历史决策和结果
│   └── tech-debt-tracker.md        # 已知问题和技术债务
└── references/                     # 外部依赖文档的精简版（llms.txt 格式）
    ├── mcp-spec-llms.txt
    ├── fastmcp-llms.txt
    └── openai-agents-sdk-llms.txt
```

### 核心原则

- **AGENTS.md 是地图，不是手册** —— 保持简短（~100 行），指向更深入的资源
- **渐进式披露** —— Agent 从 AGENTS.md 出发，跟随指针到设计文档，再到代码
- **执行计划是一等产物** —— 所有重要工作都记录在 exec-plans/ 中并检入仓库
- **llms.txt 格式的参考资料** —— 外部依赖文档被精简为 Agent 可读的格式

### 知识库即环境

`knowledge-base` 内置环境将知识库暴露为 MCP 工具，允许 Agent 以编程方式搜索和检索文档：

```python
async with Environment("knowledge-base@1.0.0") as env:
    # 搜索相关文档
    result = await env.call_tool("search_knowledge_base", {"query": "reward function"})

    # 列出设计文档
    docs = await env.call_tool("list_knowledge_base_docs", {"subdirectory": "design-docs"})

    # 读取指定文档
    content = await env.call_tool("read_knowledge_base_doc", {
        "relative_path": "design-docs/core-beliefs.md"
    })
```

可用工具：
- `list_knowledge_base_docs` — 列出知识库中的文件和目录
- `read_knowledge_base_doc` — 按路径读取文档
- `search_knowledge_base` — 全文关键词搜索
- `get_knowledge_base_summary` — 知识库结构概览

---

## 快速开始

### 1. 安装 SDK 并初始化环境

```bash
# 安装 SDK
pip install shopee-aenvironment --index-url https://pypi.shopee.io

# 初始化新环境项目
aenv init my-env
```

### 2. 定义工具、函数和奖励

```python
from aenv import register_tool, register_function, register_reward

# 注册一个工具（给 Agent 调用）
@register_tool
def search_code(query: str, path: str = ".") -> dict:
    """在文件中搜索代码模式"""
    return {"matches": [...]}

# 注册一个函数（环境内部使用）
@register_function
def calculate_sum(a: int, b: int) -> int:
    """计算两数之和"""
    return a + b

# 注册一个奖励函数（给 RL 训练使用）
@register_reward
def evaluate_task_completion(status: dict) -> float:
    """评估任务完成度并返回奖励"""
    if status.get("completed"):
        return 1.0
    return 0.0
```

### 3. 本地测试环境

```bash
# 在项目目录下启动 MCP Server
aenv run
```

这会启动一个 MCP Server，暴露你定义的工具供测试和开发使用。

### 4. 构建和推送环境

构建镜像会推送到 Harbor，需要先配置 Harbor 账号。配置文件路径：`~/.aenv/cli_config.json`

```json
{
  "global_mode": "local",
  "build_config": {
    "type": "local",
    "registry": {
      "host": "harbor.test.shopeemobile.com",
      "username": "your_username",
      "password": "your_password",
      "namespace": "ai-infra"
    }
  },
  "hub_config": {
    "hub_backend": "https://compass.llm.test.shopee.io/aenv-envhub/",
    "api_key": "",
    "timeout": 30
  },
  "system_url": "https://compass.llm.test.shopee.io/aenv-api-service/"
}
```

```bash
# 构建并推送
aenv build && aenv push
```

### 5. 使用环境

```python
import asyncio
from aenv import Environment

async def main():
    async with Environment("swe-env") as env:
        # 列出所有可用工具
        tools = await env.list_tools()

        # 调用工具
        result = await env.call_tool("search_code", {"query": "def main"})
        print(result.content)

        # 调用函数（环境内部使用）
        func_result = await env.call_function("calculate_sum", {"a": 10, "b": 20})
        print(f"Function result: {func_result}")

        # 调用奖励函数（RL 训练使用）
        reward = await env.call_reward({"status": {"completed": True}})
        print(f"Reward: {reward}")

asyncio.run(main())
```

---

## 性能

与市面上其他沙箱引擎在相同简单 Demo 下的性能对比：

- **Kubernetes** 是 AEnvironment 当前支持的引擎
- **ASandbox** 是计划未来开源的高性能引擎

---

## 关键概念速查表

| 概念 | 是什么 | 谁调用 | 使用场景 |
|---|---|---|---|
| **Environment** | 统一的环境抽象接口 | Agent / RL 框架 | 所有场景的入口 |
| **Tool** | 通过 MCP 协议暴露的能力 | Agent（在推理回合中） | 执行命令、读文件、搜索 |
| **Function** | 注册为独立 HTTP 端点 | 外部系统 / 环境内部 | 监控检查、内部计算 |
| **Reward** | 特殊的 Function | RL 训练框架 | 每个 episode 结束后评估 |
| **MCP Protocol** | Agent-Tool 通信标准协议 | SDK ↔ MCP Server | 工具发现和调用 |
| **MCP Server** | 运行在沙箱中的工具服务 | SDK（通过 MCP Proxy） | 实际执行工具函数 |
| **EnvHub** | 环境元数据中心 | api-service | 注册/查询环境信息 |

---

## 技术架构速览

```
Agent / RL 框架
    │
    ▼
Environment SDK（Python 客户端）
    │
    ├── 控制面 (api-service)  → 创建/删除沙箱实例
    └── 数据面 (MCP Proxy)    → 工具调用
            │
            ▼
        沙箱 Pod（运行 MCP Server + 用户的工具代码）
```
