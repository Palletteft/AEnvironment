# AEnv环境模版

## 概述

这是一个AEnvironment 的项目模版,实现了**动态 MCP (Model Context Protocol) 集成**功能。

### 核心特性

✅ **动态工具发现** - 自动发现 MCP server 中的所有工具，并注册为 AEnvironment tools  
✅ **配置驱动** - 通过配置文件管理 MCP server，无需修改代码  

## 快速开始

> https://compass.llm.test.shopee.io/envhub/getting-started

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

编辑 `mcp_config.json`:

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

## 项目结构

```
project/
├── config.json                      # AEnvironment 配置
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
┌─────────────────────────────────────────┐
│  1. 读取 mcp_config.json                │
│  2. 启动所有MCP servers                  │
│  3. 调用 list_tools() 发现工具            │
│  4. 为每个工具创建包装函数                 │
│  5. 使用 @register_tool 注册             │
└─────────────────────────────────────────┘
                    ↓
┌─────────────────────────────────────────┐
│  MCP Server 1    MCP Server 2    ...    │
│  (duckduckgo)    (filesystem)           │
└─────────────────────────────────────────┘
```
