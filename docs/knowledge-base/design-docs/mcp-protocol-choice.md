# Why MCP as the Universal Interface

## The Problem

AEnvironment needs to expose diverse capabilities — bash terminals, benchmarks, knowledge stores, RL environments — to diverse consumers: agents, training frameworks, CI pipelines. A bespoke protocol per capability type would fragment the ecosystem.

## Why MCP

The Model Context Protocol (MCP) provides:

1. **Tool schema as contract** — MCP tool definitions include name, description, and JSON Schema for inputs. This is directly legible to LLM agents without additional translation.
2. **Standardized transport** — stdio and SSE transports are well-defined and widely supported.
3. **Growing ecosystem** — MCP is becoming the de-facto standard for agent-tool communication. Training on this interface compounds over time.
4. **Composability** — An `api-service` MCP proxy can aggregate tools from multiple sandboxes behind a single endpoint, enabling multi-environment compositions.

## Trade-offs Accepted

- **Stateless by default** — MCP is request-response. Stateful sessions (e.g., bash sessions) must be managed server-side. See `mini-terminal/src/bash_session.py` for the pattern.
- **Schema verbosity** — JSON Schema is more verbose than positional arguments. Docstrings must be kept accurate or agents receive incorrect tool descriptions.
- **Protocol immaturity** — MCP is still evolving. We track the spec in `docs/knowledge-base/references/` and pin FastMCP versions.

## Implementation

We use [FastMCP](https://github.com/jlowin/fastmcp) as the server implementation. See `aenv/src/aenv/server/mcp_server.py` for startup logic and `aenv/src/aenv/core/mcp_tool.py` for the `@register_tool` decorator.

The reference spec snapshot is maintained at `docs/knowledge-base/references/mcp-spec-llms.txt`.
