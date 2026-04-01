import base64
from unittest.mock import AsyncMock

import pytest

from aenv.core.environment import Environment, ToolResult
from aenv.core.exceptions import ToolError


@pytest.mark.asyncio
async def test_write_file_bytes_encodes_base64():
    env = Environment("test-env")
    env.call_tool = AsyncMock(return_value=ToolResult(content=[], is_error=False))

    payload = b"\x00\x01hello\xff"
    result = await env.write_file_bytes("/tmp/blob.bin", payload)

    assert result.is_error is False
    env.call_tool.assert_awaited_once_with(
        "sandbox_write_file_bytes",
        {
            "path": "/tmp/blob.bin",
            "content_base64": base64.b64encode(payload).decode("ascii"),
        },
        timeout=None,
    )


@pytest.mark.asyncio
async def test_write_file_bytes_requires_bytes():
    env = Environment("test-env")

    with pytest.raises(ToolError, match="content must be bytes"):
        await env.write_file_bytes("/tmp/blob.bin", "not-bytes")  # type: ignore[arg-type]
