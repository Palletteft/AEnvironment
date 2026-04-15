# AEnv环境模版

## 概述

这是一个AEnvironment 的项目模版,实现了**动态 MCP (Model Context Protocol) 集成**功能。

### 核心特性

✅ **动态工具发现** - 自动发现 MCP server 中的所有工具，并注册为 AEnvironment tools  
✅ **配置驱动** - 通过配置文件管理 MCP server，无需修改代码  

## 项目结构

```
project/
├── config.json                      # AEnvironment 配置，环境名和版本号等信息
├── mcp_config.json                  # MCP servers 配置
├── Dockerfile                       # Docker 构建文件
├── requirements.txt                 # Python 依赖
├── README.md                        # 本文件
└── src/
    ├── __init__.py
    ├── mcp_gateway.py              # MCP Server接入核心实现
    └── custom_env.py               # 自定义的Tool、Function、Reward实现
```

## 工作原理

```
┌──────────────────────────────────────────────────────┐
│            下游 MCP Servers (mcp_config.json)         │
│                                                      │
│   MCP Server 1 (stdio)   MCP Server 2 (http)  ...   │
└──────────────────────────────────────────────────────┘
                          ↓
┌──────────────────────────────────────────────────────┐
│                 mcp_gateway.py 聚合层                  │
│                                                      │
│  1. 读取 mcp_config.json，连接所有下游 MCP Servers     │
│  2. 调用 list_tools() 发现全部工具                     │
│  3. 为每个工具创建包装函数，通过 @register_tool 注册    │
└──────────────────────────────────────────────────────┘
                          ↓
┌──────────────────────────────────────────────────────┐
│              对外暴露为单一 MCP Server                  │
│         （所有下游工具统一聚合，调用方无感知）            │
└──────────────────────────────────────────────────────┘
```

## Sandbox 自定义镜像约定（可选）

若将环境部署到 **Agent Sandbox** 并使用官方基础镜像（如 `sts_ai_agent_sandbox/base`）构建自定义镜像，请遵循平台文档（含健康检查端口 **49999 / 50005**）：

- **不要**在 Dockerfile 中覆盖 `CMD` 或 `ENTRYPOINT`，否则基础镜像内的健康检查 HTTP 服务无法启动，平台会一直判定不健康。
- 最终以 **`USER user`** 结尾；业务文件放在 **`/home/user/`** 下（如 `/home/user/app`）。
- 中间安装步骤使用 `USER root`，安装完成后再 `USER user`。

本地默认模板使用 `ai-infra/base` 并包含 `CMD` 以启动 `aenv.main`，适用于**非**上述 Sandbox 约束的构建；若你专门为 Sandbox 构建，请按上述规则单独维护 Dockerfile。

## 快速开始

> https://compass.llm.test.shopee.io/astrolabe/documentation/aenv

以下两种方式可以同时使用

### Option A. 自行实现Tool

```python
from typing import Any, Dict
from aenv import register_tool, register_reward

@register_tool
def echo_tool(content: str) -> Dict[str, Any]:
    """
    Receives input content and returns a structured response.

    Parameters:
        content: Text content to echo

    Returns:
        Dictionary containing original and processed content
    """
    return {
        "original_content": content,
        "processed_content": f"Processing result: {content}",
        "timestamp": "2024-12-12T17:30:00Z"
    }

@register_reward
def simple_reward(task: str) -> Dict[str, Any]:
    """
    Provides standardized feedback for task execution.

    Parameters:
        task: Task description

    Returns:
        Reward information including score and feedback
    """
    return {
        "task_name": task,
        "status": "success",
        "score": 1.0,
        "feedback": f"Task '{task}' executed successfully",
        "metadata": {"execution_time": 0.1}
    }
```

### Option B. 接入已有的MCP Server中的Tools

支持接入streamable-http和stdio协议的MCP Server

编辑 `mcp_config.json`，配置要接入的MCP Server

以下两种情况无需修改 Dockerfile：
- 远程 MCP Server（如 `https://docs.mcp.cloudflare.com/mcp`，通过 streamable-http 接入）
- 通过 `uvx` / `npx` 运行的 MCP Server（依赖在运行时自动下载）

其他情况需在 Dockerfile 中提前安装好依赖，将耗时操作前置到镜像构建阶段，加速环境启动。

```json
{
  "mcpServers": {
    "cloudflare-docs": {
      "url": "https://docs.mcp.cloudflare.com/mcp",
      "transport": "streamable-http"
    },
    "duckduckgo": {
      "command": "uvx",
      "args": [
        "--python",
        "3.12",
        "duckduckgo-mcp-server"
      ]
    },
    "markdown-downloader": {
      "command": "node",
      "args": [
        "/path/to/markdown-downloader/server.js"
      ]
    },
    "markitdown": {
      "command": "uvx",
      "args": [
        "--python",
        "3.12",
        "markitdown-mcp"
      ]
    },
    "xpath": {
      "command": "npx",
      "args": [
        "@thirdstrandstudio/mcp-xpath"
      ]
    }
  }
}
```

## 运行

### 本地测试

执行后会自动打开 MCP Inspector，连接参数如下：
- **Transport Type**: `Streamable HTTP`
- **URL**: `http://localhost:8081/mcp`

```bash
aenv run
```

### 发布到envhub

```bash
aenv build --push && aenv push
```


## 调用环境

```python
import asyncio
from aenv import Environment

async def main():
    # TODO set to real env name
    env_name = "aenv@1.0.0"
    # Create environment instance (live by default, or pass env="test")
    env = Environment(env_name=env_name, ttl="60m", env="live")

    # Get available tools list
    tools = await env.list_tools()
    print("Successfully obtained tool list:", tools)

    # Call remote tool to execute command
    result = await env.call_tool(f"{env_name}/sandbox_execute_command", {"command": "ls", "cwd": "/home/user"})
    print("Execution result:\n", result)

    # Call a function
    # print(await env.call_function("http_test", {"content": "hello world"}))

    # Call a reward function
    # print(await env.call_reward({"task": "test"}))

if __name__ == "__main__":
    asyncio.run(main())
```
