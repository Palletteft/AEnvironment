# Copyright 2025.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0

from types import SimpleNamespace
from unittest.mock import AsyncMock

import pytest

from aenv.core.environment import Environment
from aenv.core.exceptions import ShellSessionError
from aenv.core.shell_session import ShellSession, ShellSessionState


class FakeHandle:
    def __init__(self, pid: int = 123):
        self.pid = pid
        self.exit_code = None
        self._on_pty = None
        self.disconnect = AsyncMock()


class FakePty:
    def __init__(self, handle: FakeHandle):
        self.handle = handle
        self.sent_inputs = []
        self.resize = AsyncMock()
        self.kill = AsyncMock(return_value=True)
        self.create = AsyncMock(return_value=handle)
        self.connect = AsyncMock(return_value=handle)

    async def send_stdin(self, pid, data):
        self.sent_inputs.append((pid, data))


class FakeSandbox:
    def __init__(self, handle: FakeHandle):
        self.pty = FakePty(handle)


class TestShellSessionState:
    def test_token_round_trip(self):
        state = ShellSessionState(
            env_name="demo@1.0.0",
            instance_id="sbx-1",
            sandbox_id="sbx-1",
            pty_pid=123,
            user="user",
            cwd="/tmp",
            cols=80,
            rows=24,
        )

        token = state.to_token()
        restored = ShellSessionState.from_token(token)
        assert restored == state

    def test_invalid_token(self):
        with pytest.raises(ShellSessionError):
            ShellSessionState.from_token("not-a-token")


class TestShellSession:
    @pytest.mark.asyncio
    async def test_send_and_wait(self):
        env = object()
        handle = FakeHandle()
        sandbox = FakeSandbox(handle)
        state = ShellSessionState(
            env_name="demo@1.0.0",
            instance_id="sbx-1",
            sandbox_id="sbx-1",
            pty_pid=handle.pid,
            user="user",
            cwd="",
            cols=80,
            rows=24,
        )
        session = ShellSession(env, state, sandbox, handle)
        session._bind_handle(handle)

        await session.send("pwd")
        marker = session._pending_marker
        assert marker is not None

        await session._on_pty_data(
            f"/tmp/demo\n__AENV_SHELL_MARKER__:{marker}:0\n".encode("utf-8")
        )

        result = await session.wait(timeout=1.0)
        assert result.exit_code == 0
        assert "/tmp/demo" in result.stdout
        assert session._pending_marker is None
        assert sandbox.pty.sent_inputs[0][0] == handle.pid
        assert b"printf '\\n__AENV_SHELL_MARKER__:" in sandbox.pty.sent_inputs[0][1]

    @pytest.mark.asyncio
    async def test_wait_without_pending_command(self):
        handle = FakeHandle()
        session = ShellSession(
            object(),
            ShellSessionState(
                env_name="demo@1.0.0",
                instance_id="sbx-1",
                sandbox_id="sbx-1",
                pty_pid=handle.pid,
                user="user",
                cwd="",
                cols=80,
                rows=24,
            ),
            FakeSandbox(handle),
            handle,
        )

        with pytest.raises(ShellSessionError):
            await session.wait(timeout=0.1)

    @pytest.mark.asyncio
    async def test_resize_and_close(self, monkeypatch):
        handle = FakeHandle()
        sandbox = FakeSandbox(handle)
        session = ShellSession(
            object(),
            ShellSessionState(
                env_name="demo@1.0.0",
                instance_id="sbx-1",
                sandbox_id="sbx-1",
                pty_pid=handle.pid,
                user="user",
                cwd="",
                cols=80,
                rows=24,
            ),
            sandbox,
            handle,
        )
        session._bind_handle(handle)

        class FakePtySize:
            def __init__(self, rows, cols):
                self.rows = rows
                self.cols = cols

        monkeypatch.setattr(
            "aenv.core.shell_session._load_native_pty_sdk",
            lambda: (object(), FakePtySize),
        )

        await session.resize(120, 40)
        sandbox.pty.resize.assert_awaited_once()
        args = sandbox.pty.resize.await_args.args
        assert args[0] == handle.pid
        assert args[1].cols == 120
        assert args[1].rows == 40

        assert await session.close() is True
        sandbox.pty.kill.assert_awaited_once_with(handle.pid)
        handle.disconnect.assert_awaited_once()


class TestEnvironmentShellAttach:
    @pytest.mark.asyncio
    async def test_attach_shell_session_sets_non_owning_instance(self, monkeypatch):
        env = Environment("demo@1.0.0", instance_id=None)
        env._ensure_initialized = AsyncMock()
        env._instance = SimpleNamespace(id="sbx-1")
        env._initialized = False

        state = ShellSessionState(
            env_name="demo@1.0.0",
            instance_id="sbx-1",
            sandbox_id="sbx-1",
            pty_pid=123,
            user="user",
            cwd="",
            cols=80,
            rows=24,
        )
        token = state.to_token()
        expected = object()

        attach_mock = AsyncMock(return_value=expected)
        monkeypatch.setattr(ShellSession, "attach", attach_mock)

        session = await env.attach_shell_session(token)

        assert env.instance_id == "sbx-1"
        assert env._owns_instance is False
        assert session is expected
        attach_mock.assert_awaited_once()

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
