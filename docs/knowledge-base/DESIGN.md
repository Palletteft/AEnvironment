# Design Overview

This file provides a top-level map of design decisions in AEnvironment.
For detailed design rationale, see `design-docs/`.

## Core Abstractions

| Abstraction | Location | Purpose |
|-------------|----------|---------|
| `Environment` | `aenv/src/aenv/core/environment.py` | Client-side handle to a running sandbox |
| `@register_tool` | `aenv/src/aenv/core/mcp_tool.py` | Expose a Python function as an MCP tool |
| `@register_reward` | `aenv/src/aenv/core/function_registry.py` | Expose a reward function for RL |
| `MCP server` | `aenv/src/aenv/server/mcp_server.py` | FastMCP server startup |
| EnvHub | `envhub/` | Environment metadata registry (Go) |
| API Service | `api-service/` | Instance scheduling and MCP proxy (Go) |

## Key Design Decisions

1. MCP as the universal tool interface — see `design-docs/mcp-protocol-choice.md`
2. "Everything as Environment" — see `design-docs/environment-abstraction.md`
3. Core operating principles — see `design-docs/core-beliefs.md`
4. Knowledge-base env for agent RAG — see `design-docs/knowledge-base-env.md`

## Architectural Layers

```
Agent / RL Framework
        |
   AEnv SDK (Python)
        |
   api-service (Go)  ←→  envhub (Go)
        |
   Sandbox (Docker / K8s / AgentSandbox)
        |
   MCP Server (FastMCP)
        |
   @register_tool functions
```
