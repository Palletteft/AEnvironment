# Architecture

For the full architecture documentation, see [docs/architecture/architecture.md](./docs/architecture/architecture.md).

## Quick Summary

AEnvironment is divided into two main domains:

- **Development Side**: `AEnv CLI` → `envhub` (Go) — environment definition, build, and metadata storage
- **Traffic Side**: `api-service` (Go) → `AEnv SDK` → sandbox instances — runtime scheduling and tool execution

Key packages:
- `aenv/src/aenv/core/` — SDK core: `Environment` client, tool registry, function registry, MCP server
- `aenv/src/cli/` — CLI commands: `init`, `build`, `push`, `run`, `pull`, `list`
- `aenv/builtin-envs/` — built-in environment implementations (tau2, mini-terminal, terminalbench, swebench, knowledge-base)
- `envhub/` — Go service for environment registry and metadata
- `api-service/` — Go service for API gateway and instance scheduling
