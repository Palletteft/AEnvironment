# Sandbox Builtin Tools Spec

This document describes the input and output contract for AEnvironment sandbox builtin tools.

## Scope

These tools are provided by `api-service` for `backend = sandbox` environments. They are not guaranteed to exist for non-sandbox environments.

Current capability mapping:

- `commands`
  - `sandbox_execute_command`
- `filesystem`
  - `sandbox_read_file`
  - `sandbox_read_file_bytes`
  - `sandbox_write_file`
  - `sandbox_write_file_bytes`
  - `sandbox_write_files`
  - `sandbox_list_dir`
  - `sandbox_mkdir`
  - `sandbox_remove`
  - `sandbox_file_exists`
- `code_interpreter`
  - `sandbox_run_code`

Default templates:

- `base`: `commands`, `filesystem`
- `mcp-gateway`: `commands`, `filesystem`
- `code-interpreter`: `commands`, `filesystem`, `code_interpreter`

## Result Shape

All sandbox builtin tools return MCP `CallToolResult`.

Success:

```json
{
  "content": [
    {
      "type": "text",
      "text": "..."
    }
  ],
  "isError": false
}
```

Failure:

```json
{
  "content": [
    {
      "type": "text",
      "text": "error message"
    }
  ],
  "isError": true
}
```

Important:

- Most filesystem tools return a JSON string inside `content[0].text`, not structured JSON directly.
- SDK callers should parse `content[0].text` when the tool contract says the payload is JSON.

## Tool Specs

### `sandbox_execute_command`

Purpose: execute a shell command inside the sandbox.

Input:

```json
{
  "command": "string, required",
  "cwd": "string, optional"
}
```

Success output:

- Plain text command output.
- If `stderr` is non-empty, it is appended as:

```text
\n[stderr]\n...
```

Error output:

- If the command exits non-zero:

```text
exit_code: <code>
<stdout and optional stderr>
```

### `sandbox_read_file`

Purpose: read a file as text.

Input:

```json
{
  "path": "string, required"
}
```

Success output:

- Plain text file content.

Notes:

- This tool is intended for text content.
- Binary-safe reads should use `sandbox_read_file_bytes`.

### `sandbox_read_file_bytes`

Purpose: read a file as binary and return base64-encoded content.

Input:

```json
{
  "path": "string, required"
}
```

Success output:

`content[0].text` is a JSON string:

```json
{
  "path": "/tmp/blob.bin",
  "content_base64": "base64 string",
  "size_bytes": 123
}
```

### `sandbox_write_file`

Purpose: write text content to a file.

Input:

```json
{
  "path": "string, required",
  "content": "string, required"
}
```

Success output:

`content[0].text` is a JSON string representing sandbox SDK `WriteInfo`.

Current fields depend on sandbox SDK response. Treat it as write metadata, not stable business schema.

### `sandbox_write_file_bytes`

Purpose: write binary content to a file.

Input:

```json
{
  "path": "string, required",
  "content_base64": "string, required"
}
```

Rules:

- `content_base64` must be valid base64.
- Empty binary payload is allowed if the key is present.

Success output:

- Same shape as `sandbox_write_file`
- `content[0].text` is a JSON string of sandbox SDK `WriteInfo`

### `sandbox_write_files`

Purpose: write multiple files in a single request.

Input:

```json
{
  "entries": [
    {
      "path": "string, required",
      "content": "string, optional",
      "content_base64": "string, optional"
    }
  ]
}
```

Rules:

- `entries` is required and must not be empty.
- Each entry must contain `path`.
- Each entry must provide exactly one of:
  - `content`
  - `content_base64`
- Empty text or empty binary content is allowed if the corresponding key is present.

Success output:

`content[0].text` is a JSON string of a sandbox SDK `[]WriteInfo`.

Example:

```json
[
  {
    "path": "/tmp/a.txt"
  },
  {
    "path": "/tmp/b.bin"
  }
]
```

### `sandbox_list_dir`

Purpose: list files and directories.

Input:

```json
{
  "path": "string, required",
  "depth": "number, optional, default 1"
}
```

Success output:

`content[0].text` is a JSON string of sandbox SDK `[]EntryInfo`.

### `sandbox_mkdir`

Purpose: create a directory and parent directories.

Input:

```json
{
  "path": "string, required"
}
```

Success output:

One of:

```text
directory created: <path>
directory already exists: <path>
```

### `sandbox_remove`

Purpose: remove a file or directory.

Input:

```json
{
  "path": "string, required"
}
```

Success output:

```text
removed: <path>
```

### `sandbox_file_exists`

Purpose: check file or directory existence.

Input:

```json
{
  "path": "string, required"
}
```

Success output:

`content[0].text` is a JSON string:

```json
{
  "path": "/tmp/a.txt",
  "exists": true
}
```

## SDK Mapping

Current Python SDK convenience methods:

- `Environment.write_file_text(path, content)`
  - wraps `sandbox_write_file`
- `Environment.read_file_text(path)`
  - wraps `sandbox_read_file`
- `Environment.write_file_bytes(path, content: bytes)`
  - wraps `sandbox_write_file_bytes`
- `Environment.read_file_bytes(path)`
  - wraps `sandbox_read_file_bytes`
- `Environment.write_files(entries)`
  - wraps `sandbox_write_files`

`write_files(entries)` accepts a list of objects where each entry must contain:

- `path`
- exactly one of:
  - `content: str`
  - `content_bytes: bytes`
  - `content_base64: str`

## Error Contract

Builtin tools report user-visible errors in-tool with `isError = true`.

Typical messages:

- `path is required`
- `command is required`
- `content_base64 is required`
- `entries is required`
- `entries must not be empty`
- `entries[i].path is required`
- `entries[i] must provide exactly one of content or content_base64`
- `failed to decode content_base64: ...`
- `failed to decode entries[i].content_base64: ...`
- `failed to read file: ...`
- `failed to write file: ...`
- `failed to write files: ...`

## Compatibility Notes

- These tools are platform builtin tools, not env-defined tools.
- Non-sandbox environments should not assume these tools exist.
- SDK helper methods may still be callable, but they will fail with tool-not-found if the target environment does not expose the corresponding builtin tool.
