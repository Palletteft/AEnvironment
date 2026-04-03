import base64
import json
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


@pytest.mark.asyncio
async def test_read_file_bytes_decodes_base64():
    env = Environment("test-env")
    payload = b"\x00\x01hello\xff"
    env.call_tool = AsyncMock(
        return_value=ToolResult(
            content=[
                {
                    "type": "text",
                    "text": json.dumps(
                        {
                            "path": "/tmp/blob.bin",
                            "content_base64": base64.b64encode(payload).decode(
                                "ascii"
                            ),
                            "size_bytes": len(payload),
                        }
                    ),
                }
            ],
            is_error=False,
        )
    )

    result = await env.read_file_bytes("/tmp/blob.bin")

    assert result == payload
    env.call_tool.assert_awaited_once_with(
        "sandbox_read_file_bytes",
        {"path": "/tmp/blob.bin"},
        timeout=None,
    )


@pytest.mark.asyncio
async def test_write_files_encodes_mixed_entries():
    env = Environment("test-env")
    env.call_tool = AsyncMock(return_value=ToolResult(content=[], is_error=False))

    payload = b"\x00\x01hello\xff"
    result = await env.write_files(
        [
            {"path": "/tmp/a.txt", "content": "hello"},
            {"path": "/tmp/b.bin", "content_bytes": payload},
            {
                "path": "/tmp/c.bin",
                "content_base64": base64.b64encode(b"abc").decode("ascii"),
            },
        ]
    )

    assert result.is_error is False
    env.call_tool.assert_awaited_once_with(
        "sandbox_write_files",
        {
            "entries": [
                {"path": "/tmp/a.txt", "content": "hello"},
                {
                    "path": "/tmp/b.bin",
                    "content_base64": base64.b64encode(payload).decode("ascii"),
                },
                {
                    "path": "/tmp/c.bin",
                    "content_base64": base64.b64encode(b"abc").decode("ascii"),
                },
            ]
        },
        timeout=None,
    )


@pytest.mark.asyncio
async def test_write_files_requires_single_content_mode():
    env = Environment("test-env")

    with pytest.raises(
        ToolError,
        match="entries\\[0\\] must provide exactly one of content, content_bytes, or content_base64",
    ):
        await env.write_files(
            [
                {
                    "path": "/tmp/blob.bin",
                    "content": "text",
                    "content_bytes": b"bytes",
                }
            ]
        )
