# AEnv Sandbox Builtin Method Usage

This page only describes the **builtin sandbox-related methods** that AEnv users can call from the Python SDK.

Import:

```python
from aenv import Environment
```

Basic pattern:

```python
import asyncio
from aenv import Environment

async def main():
    async with Environment("your-sandbox-env@1.0.0") as env:
        ...

asyncio.run(main())
```

## `ToolResult` structure

Methods like:

- `env.call_tool(...)`
- `env.write_file_text(...)`
- `env.write_file_bytes(...)`
- `env.write_files(...)`

return `ToolResult`.

Structure:

```python
ToolResult(
    content=[
        {
            "type": "text",
            "text": "..."
        }
    ],
    is_error=False,
)
```

Fields:

- `content: list[dict]`
- `is_error: bool`

## Error handling

For builtin tool calls, there are two common error styles:

### 1. Tool-level error

The tool call succeeds at the protocol level, but the tool itself reports failure.

In this case:

- `result.is_error == True`
- the error message is usually in `result.content[0]["text"]`

Example:

```python
result = await env.call_tool(
    "sandbox_execute_command",
    {"command": "bad-command"},
)

if result.is_error:
    error_text = result.content[0]["text"] if result.content else ""
    print(error_text)
```

Typical cases:

- command exits non-zero
- file path is missing
- base64 decoding fails
- directory/file operation fails inside the sandbox

### 2. SDK-level exception

The SDK raises an exception before or during the request.

Common exceptions:

- `ToolError`
- `EnvironmentError`

Typical cases:

- invalid method arguments in SDK helper methods
- environment is not initialized
- target environment does not expose the builtin sandbox tool
- network / proxy / environment lifecycle failure

Examples:

- `content must be bytes`
- `content must be a string`
- `entries must not be empty`
- `Tool 'sandbox_write_file_bytes' execution failed: ...`

## 1. Execute a command

### Method

```python
result = await env.call_tool(
    "sandbox_execute_command",
    {
        "command": "pwd",
        "cwd": "/tmp",  # optional
    },
)
```

### Parameters

- `command: str`
- `cwd: str | optional`

### Return

- `ToolResult`

## 2. Read a text file

### Method

```python
text = await env.read_file_text("/tmp/example.txt")
```

### Parameters

- `path: str`

### Return

- `str`

## 3. Write a text file

### Method

```python
result = await env.write_file_text(
    "/tmp/example.txt",
    "hello\n",
)
```

### Parameters

- `path: str`
- `content: str`

### Return

- `ToolResult`

## 4. Read a binary file

### Method

```python
data = await env.read_file_bytes("/tmp/image.png")
```

### Parameters

- `path: str`

### Return

- `bytes`

## 5. Write a binary file

### Method

```python
with open("image.png", "rb") as f:
    image_bytes = f.read()

result = await env.write_file_bytes("/tmp/image.png", image_bytes)
```

### Parameters

- `path: str`
- `content: bytes`

### Return

- `ToolResult`

## 6. Write multiple files in one call

### Method

```python
result = await env.write_files(
    [
        {"path": "/tmp/a.txt", "content": "hello"},
        {"path": "/tmp/b.bin", "content_bytes": b"\x00\x01"},
        {"path": "/tmp/c.bin", "content_base64": "AAE="},
    ]
)
```

### Parameters

`entries: list[dict]`

Each entry must contain:

- `path`
- exactly one of:
  - `content`
  - `content_bytes`
  - `content_base64`

### Return

- `ToolResult`

## 7. Check whether a file or directory exists

### Method

```python
result = await env.call_tool(
    "sandbox_file_exists",
    {"path": "/tmp/example.txt"},
)
```

### Parameters

- `path: str`

### Return

- `ToolResult`

## 8. List a directory

### Method

```python
result = await env.call_tool(
    "sandbox_list_dir",
    {
        "path": "/tmp",
        "depth": 1,  # optional
    },
)
```

### Parameters

- `path: str`
- `depth: int | optional`

### Return

- `ToolResult`

## 9. Create a directory

### Method

```python
result = await env.call_tool(
    "sandbox_mkdir",
    {"path": "/tmp/data"},
)
```

### Parameters

- `path: str`

### Return

- `ToolResult`

## 10. Remove a file or directory

### Method

```python
result = await env.call_tool(
    "sandbox_remove",
    {"path": "/tmp/data"},
)
```

### Parameters

- `path: str`

### Return

- `ToolResult`

## Notes

- These methods only work when the target environment exposes the corresponding sandbox builtin tools.
- If you call them on a non-sandbox environment, AEnv may raise `ToolError`.
- Recommended high-level file APIs:
  - `read_file_text()`
  - `write_file_text()`
  - `read_file_bytes()`
  - `write_file_bytes()`
  - `write_files()`
