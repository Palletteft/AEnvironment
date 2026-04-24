# Copyright 2025.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

import pytest

from aenv.core.environment import Environment


@pytest.mark.asyncio
async def test_call_tool_uses_environment_timeout_for_mcp_meta_and_read_budget():
    env = Environment(
        "test-env",
        aenv_url="http://test.example",
        aenv_data_url="http://test.example/mcp",
        timeout=60.0,
    )
    env._initialized = True

    mock_mcp_client = AsyncMock()
    mock_mcp_client.__aenter__.return_value = mock_mcp_client
    mock_mcp_client.__aexit__.return_value = False
    mock_mcp_client.call_tool_mcp.return_value = SimpleNamespace(
        content=[],
        isError=False,
    )

    with patch.object(env, "_get_mcp_client", AsyncMock(return_value=mock_mcp_client)):
        await env.call_tool("search", {"query": "hello"})

    mock_mcp_client.call_tool_mcp.assert_awaited_once_with(
        name="search",
        arguments={"query": "hello"},
        timeout=65.0,
        meta={"aenv_timeout_seconds": 60.0},
    )


@pytest.mark.asyncio
async def test_call_tool_per_call_timeout_overrides_environment_default():
    env = Environment(
        "test-env",
        aenv_url="http://test.example",
        aenv_data_url="http://test.example/mcp",
        timeout=60.0,
    )
    env._initialized = True

    mock_mcp_client = AsyncMock()
    mock_mcp_client.__aenter__.return_value = mock_mcp_client
    mock_mcp_client.__aexit__.return_value = False
    mock_mcp_client.call_tool_mcp.return_value = SimpleNamespace(
        content=[],
        isError=False,
    )

    with patch.object(env, "_get_mcp_client", AsyncMock(return_value=mock_mcp_client)):
        await env.call_tool("search", {"query": "hello"}, timeout=12.5)

    mock_mcp_client.call_tool_mcp.assert_awaited_once_with(
        name="search",
        arguments={"query": "hello"},
        timeout=17.5,
        meta={"aenv_timeout_seconds": 12.5},
    )
