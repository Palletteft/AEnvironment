# Copyright 2025.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0

import base64
import json
from types import SimpleNamespace
from unittest.mock import AsyncMock

import pytest

from aenv.core.environment import Environment
from aenv.core.exceptions import ShellSessionError
from aenv.core.shell_session import ShellSession, ShellSessionState


class TestShellSessionState:
    def test_token_round_trip(self):
        state = ShellSessionState(
            env_name="demo@1.0.0",
            instance_id="sbx-1",
            sandbox_id="sbx-1",
            session_id="sess-1",
            session_dir="/tmp/demo",
            input_path="/tmp/demo/in",
            output_path="/tmp/demo/out",
            shell_pid_path="/tmp/demo/pid",
            keepalive_pid_path="/tmp/demo/hold",
            user="user",
            cwd="/tmp",
            cols=80,
            rows=24,
            offset=12,
        )

        token = state.to_token()
        restored = ShellSessionState.from_token(token)
        assert restored == state

    def test_invalid_token(self):
        with pytest.raises(ShellSessionError):
            ShellSessionState.from_token("not-a-token")


class DummyEnv:
    def __init__(self):
        self._outputs = []
        self.write_file_text = AsyncMock()
        self._run_sandbox_command = AsyncMock(side_effect=self._run)

    async def _run(self, command, cwd=None, timeout=None):
        if command.startswith("cat ") and command.endswith("/shell.pid"):
            return "123\n"
        if "wc -c <" in command:
            return "0\n"
        if "base64.b64encode" in command:
            encoded = base64.b64encode(self._outputs.pop(0) if self._outputs else b"")
            return encoded.decode("ascii") + "\n"
        return ""


class TestShellSession:
    @pytest.mark.asyncio
    async def test_send_and_wait(self):
        env = DummyEnv()
        state = ShellSessionState(
            env_name="demo@1.0.0",
            instance_id="sbx-1",
            sandbox_id="sbx-1",
            session_id="sess-1",
            session_dir="/tmp/demo",
            input_path="/tmp/demo/in",
            output_path="/tmp/demo/out",
            shell_pid_path="/tmp/demo/shell.pid",
            keepalive_pid_path="/tmp/demo/hold.pid",
            user="user",
            cwd="",
            cols=80,
            rows=24,
        )
        session = ShellSession(env, state)
        await session.refresh_pid()

        await session.send("pwd")
        marker = state.pending_marker
        env._outputs.append(
            f"/tmp/demo\n__AENV_SHELL_MARKER__:{marker}:0\n".encode("utf-8")
        )

        result = await session.wait(timeout=1.0)
        assert result.exit_code == 0
        assert "/tmp/demo" in result.stdout
        assert state.pending_marker is None

    @pytest.mark.asyncio
    async def test_wait_without_pending_command(self):
        env = DummyEnv()
        state = ShellSessionState(
            env_name="demo@1.0.0",
            instance_id="sbx-1",
            sandbox_id="sbx-1",
            session_id="sess-1",
            session_dir="/tmp/demo",
            input_path="/tmp/demo/in",
            output_path="/tmp/demo/out",
            shell_pid_path="/tmp/demo/shell.pid",
            keepalive_pid_path="/tmp/demo/hold.pid",
            user="user",
            cwd="",
            cols=80,
            rows=24,
        )
        session = ShellSession(env, state)

        with pytest.raises(ShellSessionError):
            await session.wait(timeout=0.1)


class TestEnvironmentShellAttach:
    @pytest.mark.asyncio
    async def test_attach_shell_session_sets_non_owning_instance(self):
        env = Environment("demo@1.0.0", instance_id=None)
        env._ensure_initialized = AsyncMock()
        env._ensure_sandbox_shell_support = AsyncMock()
        env._run_sandbox_command = AsyncMock(return_value="123\n")
        env._instance = SimpleNamespace(id="sbx-1")
        env._initialized = False

        state = ShellSessionState(
            env_name="demo@1.0.0",
            instance_id="sbx-1",
            sandbox_id="sbx-1",
            session_id="sess-1",
            session_dir="/tmp/demo",
            input_path="/tmp/demo/in",
            output_path="/tmp/demo/out",
            shell_pid_path="/tmp/demo/shell.pid",
            keepalive_pid_path="/tmp/demo/hold.pid",
            user="user",
            cwd="",
            cols=80,
            rows=24,
        )
        token = state.to_token()

        session = await env.attach_shell_session(token)

        assert env.instance_id == "sbx-1"
        assert env._owns_instance is False
        assert session.pid == 123

    @pytest.mark.asyncio
    async def test_release_does_not_delete_attached_instance(self):
        env = Environment("demo@1.0.0", instance_id="sbx-1")
        env._owns_instance = False
        env._instance = SimpleNamespace(id="sbx-1")
        client = AsyncMock()
        client.close = AsyncMock()
        client.delete_env_instance = AsyncMock()
        env._client = client

        await env.release()

        client.delete_env_instance.assert_not_called()
