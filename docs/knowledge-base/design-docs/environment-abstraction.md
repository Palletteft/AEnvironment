# Environment Abstraction

## Why "Everything as Environment"

AEnvironment uses a single abstraction — the `Environment` — for all capabilities exposed to agents and RL training pipelines. This includes:

- Bash terminals (`mini-terminal`)
- Coding benchmarks (`swebench`, `terminalbench`)
- Task-based RL environments (`tau2`)
- Knowledge retrieval (`knowledge-base`)

The motivation is uniformity. Agents need not learn a different interface per capability type. RL training frameworks need not special-case different environment categories. One interface serves all.

## The Interface

```python
async with Environment("name@version") as env:
    result = await env.call_tool("tool_name", arg1=value1)
```

Under the hood:
1. `Environment.__aenter__` asks `api-service` to create an instance.
2. `api-service` fetches metadata from `envhub` and spawns a sandbox.
3. Tool calls are proxied via MCP through `api-service` to the sandbox.
4. `Environment.__aexit__` releases the instance.

## Sandbox Backends

The same `Environment` interface works across backends:

| Backend | Use case |
|---------|----------|
| `local` (Docker) | Local development and testing |
| `k8s` | Production Kubernetes scheduling |
| `agentsandbox` | Managed cloud sandbox |
| `standard` | Simple process-level sandboxing |

The SDK consumer is unaware of which backend is active.

## Tool Registration

Inside a sandbox, tools are defined with `@register_tool`:

```python
from aenv import register_tool

@register_tool
def my_tool(arg: str) -> dict:
    """
    Does something useful.

    Args:
        arg: The input argument.

    Returns:
        A dict with the result.
    """
    return {"result": arg}
```

The decorator registers the function in the MCP server. The docstring becomes the tool description visible to agents.

## Reward Functions

For RL environments, `@register_reward` exposes a reward endpoint:

```python
from aenv import register_reward

@register_reward
def compute_reward(task_id: str, trajectory: list) -> float:
    ...
```

This is called by training frameworks after each episode.

## Lifecycle

```
Developer → aenv init → aenv build → aenv push → envhub
Agent/SDK → Environment("name@version") → api-service → sandbox → MCP tools
```
