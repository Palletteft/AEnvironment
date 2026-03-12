# Reliability

Documents reliability requirements and known failure modes.

## SLOs (Internal)

| Service | Target | Current |
|---------|--------|---------|
| api-service instance creation | < 10s p95 | Unknown — not measured |
| MCP tool call latency | < 2s p95 | Unknown — not measured |
| EnvHub API availability | 99.9% | Unknown — not measured |

## Known Failure Modes

### Instance creation timeout
- **Symptom**: `Environment.__aenter__` raises after health poll timeout
- **Root cause**: Sandbox pod fails to start (OOM, image pull error)
- **Mitigation**: Check `api-service` logs; verify image exists in registry

### MCP client connection closed
- **Symptom**: `call_tool` raises connection error on second call
- **Root cause**: DEBT-001 — cached MCP client in closed state
- **Mitigation**: Restart the `Environment` context (`async with` block)

### EnvHub metadata stale
- **Symptom**: `api-service` creates instance with wrong config
- **Root cause**: Redis/MySQL cache not invalidated after `aenv push`
- **Mitigation**: Restart `api-service` or flush cache manually

## Reliability Invariants

1. Every `Environment.__aenter__` must be matched by `__aexit__` — use `async with` always.
2. Tools must not raise unhandled exceptions — wrap in try/except and return error dict.
3. Reward functions must be idempotent — same inputs must produce same reward.
