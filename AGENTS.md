# AEnvironment Agent Guide

This is the entry point for agents working in this repository. Read this first, then follow the pointers below — do not try to read the entire codebase at once.

## What is AEnvironment?

AEnvironment is a unified environment platform for the Agentic RL era, built on the philosophy of "Everything as Environment". It abstracts tools, benchmarks, and agents behind a standardized MCP (Model Context Protocol) interface, enabling seamless integration with RL training and agent deployment pipelines.

## Repository Map

```
AEnvironment/
├── AGENTS.md                        # This file — start here
├── ARCHITECTURE.md                  # System architecture overview
├── aenv/                            # Core Python SDK
│   ├── src/aenv/                    # SDK source (Environment, tools, server)
│   ├── src/cli/                     # CLI source (build, push, run, init)
│   ├── builtin-envs/                # Built-in environment implementations
│   │   ├── tau2/                    # TAU2-bench RL environment
│   │   ├── mini-terminal/           # Lightweight bash terminal environment
│   │   ├── terminalbench/           # TerminalBench evaluation environment
│   │   └── swebench/                # SWE-Bench environment
│   └── examples/                    # Usage examples (mini-program, tau2_rl)
├── envhub/                          # Go service: environment registry & metadata
├── api-service/                     # Go service: API gateway & instance scheduling
└── docs/                            # Documentation and knowledge base
    ├── knowledge-base/              # Agent-first knowledge store (system of record)
    │   ├── design-docs/             # Design principles and core beliefs
    │   ├── exec-plans/              # Execution plans (active / completed / tech-debt)
    │   ├── generated/               # Auto-generated artifacts (API schema, etc.)
    │   ├── product-specs/           # Product feature specifications
    │   ├── references/              # External reference docs (llms.txt format)
    │   ├── DESIGN.md                # Top-level design map
    │   ├── PLANS.md                 # Plans overview and index
    │   ├── QUALITY_SCORE.md         # Quality grades per domain
    │   ├── RELIABILITY.md           # Reliability requirements and failure modes
    │   └── SECURITY.md              # Security model and known gaps
    ├── architecture/                # Architecture diagrams and deep-dives
    ├── getting_started/             # Installation, quickstart, concepts
    └── guide/                       # SDK, CLI, environments guide
```

## Key Concepts (read before coding)

1. **Everything as Environment** — tools, benchmarks, and agents are all exposed through the same `Environment` interface via MCP.
2. **`@register_tool`** — decorates a Python function to expose it as an MCP tool.
3. **`@register_function`** — exposes a function as an HTTP endpoint (internal use, not exposed as MCP tool).
4. **`@register_reward`** — exposes a reward function at `/task/reward` for RL training.
5. **`Environment` class** — client-side SDK class in `aenv/src/aenv/core/environment.py`. Use `async with Environment("name@version") as env:` to create and manage instances.
6. **AEnv CLI** — `aenv init`, `aenv run`, `aenv build`, `aenv push` for local development and deployment.

## Where to Look for What

| Task | Where to look |
|------|--------------|
| Add or modify a tool | `aenv/src/aenv/core/mcp_tool.py`, `aenv/src/aenv/core/function_registry.py` |
| Add a built-in environment | `aenv/builtin-envs/<name>/src/` (copy the `tau2` structure) |
| Understand Environment client | `aenv/src/aenv/core/environment.py` |
| Change CLI behavior | `aenv/src/cli/cmds/` |
| Understand server startup | `aenv/src/aenv/main.py`, `aenv/src/aenv/server/mcp_server.py` |
| Design decisions and principles | `docs/knowledge-base/design-docs/` |
| Active execution plans | `docs/knowledge-base/exec-plans/active/` |
| Architecture (deep dive) | `docs/architecture/architecture.md` |
| SDK usage patterns | `docs/guide/sdk.md` |
| External library references | `docs/knowledge-base/references/` |

## Coding Conventions

- All tools must have docstrings with `Args:` and `Returns:` sections — this becomes the MCP tool description.
- Use `aenv.core.logging.getLogger` for all logging, not the stdlib `logging.getLogger` directly.
- Environment variables for instance configuration go in `environment_variables` dict on `Environment.__init__`.
- New built-in environments follow the pattern: `Dockerfile` + `requirements.txt` + `src/custom_env.py` (see `aenv/builtin-envs/tau2/`).
- The template in `aenv/src/cli/templates/default/` is the scaffold for `aenv init`.

## Knowledge Base (System of Record for Agents)

Agents cannot access Slack, email, or meeting notes. Everything an agent needs to understand the project must live in the repository. The `docs/knowledge-base/` directory is the **system of record**. Start with the top-level files, then follow pointers to deeper context:

| File / Directory | Purpose |
|-----------------|---------|
| `DESIGN.md` | Top-level map of design decisions and abstractions |
| `PLANS.md` | Index of active and completed plans |
| `QUALITY_SCORE.md` | Quality grades per domain; check before modifying a component |
| `RELIABILITY.md` | Reliability requirements and known failure modes |
| `SECURITY.md` | Security model and known gaps |
| `design-docs/` | Why things are built the way they are; read before architectural changes |
| `exec-plans/active/` | In-flight plans; check before starting a new task |
| `exec-plans/completed/` | Historical decisions and outcomes |
| `exec-plans/tech-debt-tracker.md` | Known issues and deferred work |
| `generated/` | Auto-generated artifacts (API schema); do not edit manually |
| `product-specs/` | Feature specifications from the user/agent perspective |
| `references/` | llms.txt-format snapshots of external dependencies |

When you discover something important that is not yet documented, add it to the appropriate `docs/knowledge-base/` file and open a follow-up PR if needed.
