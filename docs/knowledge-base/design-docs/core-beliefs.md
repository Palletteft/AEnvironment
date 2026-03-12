# Core Beliefs

These are the foundational principles that guide every design decision in AEnvironment. When in doubt, defer to these.

## 1. Everything as Environment

Tools, benchmarks, datasets, and agents are all exposed through the same `Environment` interface via MCP. There is no special-casing for "tool environments" vs "benchmark environments" — the interface is identical.

**Consequence**: New capabilities are added as environments, not as SDK extensions.

## 2. Tool Contract is the API

The MCP tool schema — derived from Python docstrings and type annotations — is the public contract. Docstrings must contain `Args:` and `Returns:` sections. Agents depend on these; breaking them is a breaking change.

**Consequence**: Never merge a tool whose docstring is incomplete or misleading.

## 3. Agent Legibility is the Goal

The repository is optimized first for agent legibility, second for human readability. Anything an agent cannot discover in-context effectively does not exist. Knowledge in Slack, email, or people's heads is illegible to agents.

**Consequence**: All design decisions, conventions, and architectural patterns must live in the repository.

## 4. Repository as System of Record

`docs/knowledge-base/` is the single source of truth. It is versioned, co-located with code, and cross-linked. External wikis, docs platforms, and chat threads are write-only from the agent's perspective.

**Consequence**: When something is decided in a meeting, it must be committed to the repo before it is considered decided.

## 5. Reward Functions are First-Class

RL training is a primary use case. `@register_reward` is as important as `@register_tool`. Environments must support reward computation at `/task/reward`.

**Consequence**: Every built-in environment ships with a reward function, even if it is a stub.

## 6. Fail Fast, Log Everything

Errors should surface immediately with full context. Use structured logging via `aenv.core.logging.getLogger`. Never silently swallow exceptions.

**Consequence**: No bare `except: pass`. No `print()` for production logging.

## 7. Prefer Boring, Well-Documented Technology

Technologies that are stable, composable, and well-represented in training data are easier for agents to model and reason about. Exotic dependencies increase cognitive load without proportional benefit.

**Consequence**: Prefer established libraries over cutting-edge ones. When a library's behavior is opaque, prefer reimplementing the needed subset with full test coverage.

## 8. Progressive Disclosure

Agents start with a small, stable entry point (`AGENTS.md`) and follow pointers to deeper context. Do not front-load all information. The knowledge base is a tree, not a flat list.

**Consequence**: `AGENTS.md` is a table of contents, not an encyclopedia.
