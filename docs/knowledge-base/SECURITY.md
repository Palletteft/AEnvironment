# Security

Documents security model and known gaps.

## Threat Model

AEnvironment runs untrusted agent-generated code inside sandboxes. The primary threat is sandbox escape or cross-tenant data access.

## Security Boundaries

| Boundary | Mechanism | Strength |
|----------|-----------|---------|
| Sandbox isolation | Docker / K8s namespaces | Medium |
| API authentication | Bearer-style authentication (api-service middleware) | Low — basic |
| Tool input validation | MCP JSON Schema | Medium |
| Network egress | Not restricted by default | Weak |

## Known Gaps

- No secrets scanning in CI
- `api-service` auth is basic; no per-user instance isolation
- Sandbox network egress is unrestricted in `local` backend
- No audit log for tool calls

## Guidelines for Environment Authors

1. Never persist secrets in tool return values.
2. Validate all file paths to prevent path traversal (e.g., `os.path.realpath` + prefix check).
3. Set resource limits in `deployConfig` (`cpu`, `memory`).
4. Do not expose shell execution tools unless the environment is explicitly a terminal environment.
