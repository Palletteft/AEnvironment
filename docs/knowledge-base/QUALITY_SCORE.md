# Quality Score

Tracks quality grades per domain and architectural layer. Updated on a recurring cadence.

Last updated: 2026-03-12

## Grading Scale

- **A** — Well-tested, documented, no known debt
- **B** — Functional, minor gaps in tests or docs
- **C** — Works but has known issues or missing tests
- **D** — Fragile, poorly documented, or actively causing problems

## Domain Grades

| Domain | Grade | Notes |
|--------|-------|-------|
| `aenv/src/aenv/core/` | B | Core SDK solid; MCP client caching issue (DEBT-001) |
| `aenv/src/cli/` | B | CLI commands functional; limited test coverage |
| `aenv/builtin-envs/mini-terminal/` | B | Works well; no integration tests |
| `aenv/builtin-envs/tau2/` | B | RL env functional |
| `aenv/builtin-envs/knowledge-base/` | C | New; basic implementation, no semantic search |
| `aenv/builtin-envs/swebench/` | C | Evaluation env; needs freshness validation |
| `aenv/builtin-envs/terminalbench/` | C | Evaluation env; needs freshness validation |
| `envhub/` | C | No integration tests (DEBT-003) |
| `api-service/` | C | No integration tests (DEBT-003) |
| `docs/knowledge-base/` | B | Structured; no CI freshness validation (DEBT-004) |

## Architectural Layer Grades

| Layer | Grade | Notes |
|-------|-------|-------|
| MCP tool contract | A | Schema enforced via docstrings |
| Sandbox abstraction | B | Multiple backends supported |
| Reward functions | B | First-class but minimal validation |
| Observability | C | Logging present; no metrics/traces |
| Security | D | Auth is minimal; no secrets scanning |
