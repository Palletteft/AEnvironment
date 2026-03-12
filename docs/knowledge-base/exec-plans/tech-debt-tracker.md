# Technical Debt Tracker

Track known technical debt here. Each item should include the area, description, impact, and rough effort to fix.

## Format

```
### [DEBT-NNN] Short title
- **Area**: which component / subsystem
- **Discovered**: YYYY-MM
- **Impact**: Low / Medium / High
- **Effort**: Small (< 1 day) / Medium (1-3 days) / Large (> 3 days)
- **Description**: What the problem is and why it matters.
- **Resolution**: How to fix it (optional if not yet known).
```

---

## Open Items

### [DEBT-001] Environment client reuses MCP client across tool calls unsafely
- **Area**: `aenv/src/aenv/core/environment.py`
- **Discovered**: 2026-01
- **Impact**: Medium
- **Effort**: Small
- **Description**: `_get_mcp_client()` caches `self._mcp_client` but `call_tool` opens it with `async with client:` which closes the connection after each call. The cached client may be in a closed state on reuse.
- **Resolution**: Either remove the cache (create a new client per call) or properly track connection state.

### [DEBT-002] `dummy_instance_ip` mixes test and production code paths
- **Area**: `aenv/src/aenv/core/environment.py`
- **Discovered**: 2026-01
- **Impact**: Low
- **Effort**: Medium
- **Description**: `DUMMY_INSTANCE_IP` env var creates a special code path for local testing that diverges from production in subtle ways.
- **Resolution**: Introduce a `LocalTransport` or `LocalEnvironment` subclass.

### [DEBT-003] Go services (envhub, api-service) lack integration tests
- **Area**: `envhub/`, `api-service/`
- **Discovered**: 2026-02
- **Impact**: High
- **Effort**: Large
- **Description**: Go services have unit tests but no automated integration tests against a real database/Redis.
- **Resolution**: Add Docker Compose-based integration test suite.

### [DEBT-004] Knowledge base has no automated freshness validation
- **Area**: `docs/knowledge-base/`
- **Discovered**: 2026-03
- **Impact**: Medium
- **Effort**: Medium
- **Description**: Design docs should be validated by CI. Currently no linters or CI jobs check if `docs/knowledge-base/` is stale.
- **Resolution**: Add a CI job that checks cross-links and flags docs older than 90 days without a review.

### [DEBT-005] knowledge-base env has no semantic search backend
- **Area**: `aenv/builtin-envs/knowledge-base/`
- **Discovered**: 2026-03
- **Impact**: Medium
- **Effort**: Medium
- **Description**: The initial knowledge-base environment uses TF-IDF in-memory search. For large corpora this is insufficient.
- **Resolution**: Add optional `chromadb` backend gated by `KB_INDEX_BACKEND=chroma`.

## Resolved Items

_(None yet)_
