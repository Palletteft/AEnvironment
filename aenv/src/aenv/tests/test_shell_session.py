# Copyright 2025.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0

import asyncio
from types import SimpleNamespace
from typing import Optional
from unittest.mock import AsyncMock

import pytest

from aenv.core.environment import Environment
from aenv.core.exceptions import ShellSessionError
from aenv.core.pty_protocol import PtySize
from aenv.core.shell_session import ShellSession, ShellSessionState


class FakePtyHandle:
    def __init__(self, pid: int = 123):
        self.pid = pid
        self.exit_code: Optional[int] = None
        self.stream_error: Optional[str] = None
        self._on_pty = None
        self._on_state = None
        self.disconnect = AsyncMock()


class FakePtyBackend:
    """Implements PtyBackend protocol for testing."""

    def __init__(self, handle: FakePtyHandle):
        self.handle = handle
        self.connect_handles: list[FakePtyHandle] = []
        self.create_handles: list[FakePtyHandle] = []
        self.connect_errors: list[Exception] = []
        self.send_errors: list[Exception] = []
        self.sent_inputs: list[tuple[int, bytes]] = []
        self.resize_calls: list[tuple[int, PtySize]] = []
        self.kill_calls: list[int] = []
        self.create_calls: list[dict] = []
        self.connect_calls: list[dict] = []

    async def create_pty(self, size, on_data, *, user="", cwd="", envs=None):
        self.create_calls.append(
            {"size": size, "on_data": on_data, "user": user, "cwd": cwd}
        )
        if self.create_handles:
            return self.create_handles.pop(0)
        return self.handle

    async def connect_pty(self, pid, on_data):
        self.connect_calls.append({"pid": pid, "on_data": on_data})
        if self.connect_errors:
            raise self.connect_errors.pop(0)
        if self.connect_handles:
            return self.connect_handles.pop(0)
        return self.handle

    async def send_pty_input(self, pid, data):
        if self.send_errors:
            raise self.send_errors.pop(0)
        self.sent_inputs.append((pid, data))

    async def resize_pty(self, pid, size):
        self.resize_calls.append((pid, size))

    async def kill_pty(self, pid):
        self.kill_calls.append(pid)
        return True


class TestRaiseForStatus:
    """Tests for apiservice_pty_backend._raise_for_status."""

    def test_noop_on_success(self):
        import httpx
        from aenv.core.apiservice_pty_backend import _raise_for_status

        req = httpx.Request("POST", "http://test/pty/1/input")
        resp = httpx.Response(200, request=req, json={"ok": True})
        _raise_for_status(resp)

    def test_includes_json_error_detail(self):
        import httpx
        from aenv.core.apiservice_pty_backend import _raise_for_status

        req = httpx.Request("POST", "http://test/pty/83/input")
        resp = httpx.Response(
            500,
            request=req,
            json={"error": "failed to send pty input: not_found: process with pid 83 not found"},
        )
        with pytest.raises(httpx.HTTPStatusError, match="process with pid 83 not found"):
            _raise_for_status(resp)

    def test_falls_back_to_raise_for_status(self):
        import httpx
        from aenv.core.apiservice_pty_backend import _raise_for_status

        req = httpx.Request("POST", "http://test/pty/83/input")
        resp = httpx.Response(500, request=req, text="something went wrong")
        with pytest.raises(httpx.HTTPStatusError):
            _raise_for_status(resp)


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
    async def test_create_bootstraps_shell(self, monkeypatch):
        env = SimpleNamespace(
            env_name="demo@1.0.0",
            _instance=SimpleNamespace(id="sbx-1"),
        )
        handle = FakePtyHandle()
        backend = FakePtyBackend(handle)
        called = False

        async def fake_bootstrap(self):
            nonlocal called
            called = True

        monkeypatch.setattr(ShellSession, "_bootstrap_shell", fake_bootstrap)

        session = await ShellSession.create(
            env,
            backend,
            user="user",
            cwd="/tmp",
            cols=80,
            rows=24,
        )

        assert called is True
        assert session.pid == handle.pid
        assert backend.create_calls[0]["cwd"] == "/tmp"
        assert backend.kill_calls == []
        handle.disconnect.assert_not_awaited()

    @pytest.mark.asyncio
    async def test_create_cleans_up_when_bootstrap_fails(self, monkeypatch):
        env = SimpleNamespace(
            env_name="demo@1.0.0",
            _instance=SimpleNamespace(id="sbx-1"),
        )
        handle = FakePtyHandle()
        backend = FakePtyBackend(handle)

        async def fail_bootstrap(self):
            raise ShellSessionError("bootstrap failed")

        monkeypatch.setattr(ShellSession, "_bootstrap_shell", fail_bootstrap)

        with pytest.raises(ShellSessionError, match="bootstrap failed"):
            await ShellSession.create(
                env,
                backend,
                user="user",
                cwd="",
                cols=80,
                rows=24,
            )

        assert backend.kill_calls == [handle.pid]
        handle.disconnect.assert_awaited_once()

    @pytest.mark.asyncio
    async def test_send_and_wait(self):
        env = object()
        handle = FakePtyHandle()
        backend = FakePtyBackend(handle)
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
        session = ShellSession(env, state, backend, handle)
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
        assert backend.sent_inputs[0][0] == handle.pid
        assert b"printf '\\n__AENV_SHELL_MARKER__:" in backend.sent_inputs[0][1]

    @pytest.mark.asyncio
    async def test_wait_without_pending_command(self):
        handle = FakePtyHandle()
        backend = FakePtyBackend(handle)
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
            backend,
            handle,
        )

        with pytest.raises(ShellSessionError):
            await session.wait(timeout=0.1)

    @pytest.mark.asyncio
    async def test_resize_and_close(self):
        handle = FakePtyHandle()
        backend = FakePtyBackend(handle)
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
            backend,
            handle,
        )
        session._bind_handle(handle)

        await session.resize(120, 40)
        assert len(backend.resize_calls) == 1
        pid, size = backend.resize_calls[0]
        assert pid == handle.pid
        assert size.cols == 120
        assert size.rows == 40

        assert await session.close() is True
        assert backend.kill_calls == [handle.pid]
        handle.disconnect.assert_awaited_once()

    @pytest.mark.asyncio
    async def test_send_reconnects_when_stream_break_is_retryable(self):
        handle = FakePtyHandle()
        handle.stream_error = "internal: protocol error: unexpected EOF"
        backend = FakePtyBackend(handle)
        replacement = FakePtyHandle(pid=handle.pid)
        backend.connect_handles.append(replacement)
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
            backend,
            handle,
        )
        session._bind_handle(handle)

        await session.send("pwd")

        assert len(backend.connect_calls) == 1
        assert backend.connect_calls[0]["pid"] == handle.pid
        assert session._handle is replacement
        replacement.disconnect.assert_not_awaited()
        handle.disconnect.assert_awaited_once()
        assert backend.sent_inputs[0][0] == handle.pid

    @pytest.mark.asyncio
    async def test_send_reconnects_when_stream_break_is_plain_eof(self):
        handle = FakePtyHandle()
        handle.stream_error = "EOF"
        backend = FakePtyBackend(handle)
        replacement = FakePtyHandle(pid=handle.pid)
        backend.connect_handles.append(replacement)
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
            backend,
            handle,
        )
        session._bind_handle(handle)

        await session.send("pwd")

        assert len(backend.connect_calls) == 1
        assert backend.connect_calls[0]["pid"] == handle.pid
        assert session._handle is replacement
        handle.disconnect.assert_awaited_once()
        assert backend.sent_inputs[0][0] == handle.pid

    @pytest.mark.asyncio
    async def test_send_reconnects_when_stream_break_is_read_error(self):
        handle = FakePtyHandle()
        handle.stream_error = "ReadError"
        backend = FakePtyBackend(handle)
        replacement = FakePtyHandle(pid=handle.pid)
        backend.connect_handles.append(replacement)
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
            backend,
            handle,
        )
        session._bind_handle(handle)

        await session.send("pwd")

        assert len(backend.connect_calls) == 1
        assert session._handle is replacement
        handle.disconnect.assert_awaited_once()
        assert backend.sent_inputs[0][0] == handle.pid

    @pytest.mark.asyncio
    async def test_send_fails_when_stream_break_is_not_retryable(self):
        handle = FakePtyHandle()
        handle.stream_error = "permission denied"
        backend = FakePtyBackend(handle)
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
            backend,
            handle,
        )
        session._bind_handle(handle)

        with pytest.raises(ShellSessionError, match="output stream failed"):
            await session.send("pwd")

    @pytest.mark.asyncio
    async def test_wait_reconnects_when_stream_breaks_mid_command(self):
        handle = FakePtyHandle()
        backend = FakePtyBackend(handle)
        replacement = FakePtyHandle(pid=handle.pid)
        backend.connect_handles.append(replacement)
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
            backend,
            handle,
        )
        session._bind_handle(handle)

        await session.send("pwd")
        handle.stream_error = "internal: protocol error: unexpected EOF"
        wait_task = asyncio.create_task(session.wait(timeout=1.0))
        await session._on_handle_state_change()
        await asyncio.sleep(0)

        marker = session._pending_marker
        assert marker is not None
        await session._on_pty_data(
            f"/tmp/demo\n__AENV_SHELL_MARKER__:{marker}:0\n".encode("utf-8")
        )

        result = await wait_task
        assert result.exit_code == 0
        assert "/tmp/demo" in result.stdout
        assert session._handle is replacement
        handle.disconnect.assert_awaited_once()

    @pytest.mark.asyncio
    async def test_wait_fails_when_stream_breaks_mid_command_non_retryable(self):
        handle = FakePtyHandle()
        backend = FakePtyBackend(handle)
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
            backend,
            handle,
        )
        session._bind_handle(handle)

        await session.send("pwd")
        handle.stream_error = "permission denied"
        await session._on_handle_state_change()

        with pytest.raises(ShellSessionError, match="before command completed"):
            await session.wait(timeout=1.0)

    @pytest.mark.asyncio
    async def test_send_restarts_shell_when_reconnect_reports_pid_not_found(
        self, monkeypatch
    ):
        handle = FakePtyHandle()
        handle.stream_error = "EOF"
        backend = FakePtyBackend(handle)
        backend.connect_errors.append(RuntimeError("process with pid 123 not found"))
        replacement = FakePtyHandle(pid=456)
        backend.create_handles.append(replacement)

        async def fake_bootstrap(self):
            return None

        monkeypatch.setattr(ShellSession, "_bootstrap_shell", fake_bootstrap)

        session = ShellSession(
            object(),
            ShellSessionState(
                env_name="demo@1.0.0",
                instance_id="sbx-1",
                sandbox_id="sbx-1",
                pty_pid=handle.pid,
                user="user",
                cwd="/tmp",
                cols=80,
                rows=24,
            ),
            backend,
            handle,
        )
        session._bind_handle(handle)

        await session.send("pwd")

        assert len(backend.connect_calls) == 1
        assert len(backend.create_calls) == 1
        assert backend.create_calls[0]["cwd"] == "/tmp"
        assert session.pid == 456
        assert session._handle is replacement
        handle.disconnect.assert_awaited_once()
        assert backend.sent_inputs[0][0] == 456

    @pytest.mark.asyncio
    async def test_send_restarts_shell_when_send_input_returns_http_500_with_pid_error(
        self, monkeypatch
    ):
        """Reproduces the real-world scenario: api-service returns HTTP 500 with
        JSON body {"error": "failed to send pty input: not_found: process with pid 83 not found"}.
        _raise_for_status embeds the detail into the exception message so the
        restartable check can match "process with pid" + "not found"."""
        import httpx

        handle = FakePtyHandle()
        backend = FakePtyBackend(handle)
        mock_request = httpx.Request("POST", f"http://test/pty/{handle.pid}/input")
        mock_response = httpx.Response(500, request=mock_request)
        backend.send_errors.append(
            httpx.HTTPStatusError(
                "HTTP 500: failed to send pty input: not_found: process with pid 123 not found",
                request=mock_request,
                response=mock_response,
            )
        )
        replacement = FakePtyHandle(pid=789)
        backend.create_handles.append(replacement)

        async def fake_bootstrap(self):
            return None

        monkeypatch.setattr(ShellSession, "_bootstrap_shell", fake_bootstrap)

        session = ShellSession(
            object(),
            ShellSessionState(
                env_name="demo@1.0.0",
                instance_id="sbx-1",
                sandbox_id="sbx-1",
                pty_pid=handle.pid,
                user="user",
                cwd="/workspace",
                cols=100,
                rows=30,
            ),
            backend,
            handle,
        )
        session._bind_handle(handle)

        await session.send("pwd")

        assert len(backend.create_calls) == 1
        assert session.pid == 789
        assert session._handle is replacement
        handle.disconnect.assert_awaited_once()
        assert backend.sent_inputs[0][0] == 789

    @pytest.mark.asyncio
    async def test_send_restarts_shell_when_send_input_reports_pid_not_found(
        self, monkeypatch
    ):
        handle = FakePtyHandle()
        backend = FakePtyBackend(handle)
        backend.send_errors.append(RuntimeError("process with pid 123 not found"))
        replacement = FakePtyHandle(pid=789)
        backend.create_handles.append(replacement)

        async def fake_bootstrap(self):
            return None

        monkeypatch.setattr(ShellSession, "_bootstrap_shell", fake_bootstrap)

        session = ShellSession(
            object(),
            ShellSessionState(
                env_name="demo@1.0.0",
                instance_id="sbx-1",
                sandbox_id="sbx-1",
                pty_pid=handle.pid,
                user="user",
                cwd="/workspace",
                cols=100,
                rows=30,
            ),
            backend,
            handle,
        )
        session._bind_handle(handle)

        await session.send("pwd")

        assert len(backend.create_calls) == 1
        assert backend.create_calls[0]["cwd"] == "/workspace"
        assert session.pid == 789
        assert session._handle is replacement
        handle.disconnect.assert_awaited_once()
        assert backend.sent_inputs[0][0] == 789

    @pytest.mark.asyncio
    async def test_detach_does_not_kill_pty(self):
        handle = FakePtyHandle()
        backend = FakePtyBackend(handle)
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
            backend,
            handle,
        )
        session._bind_handle(handle)

        assert await session.detach() is True
        assert backend.kill_calls == []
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

        fake_backend = FakePtyBackend(FakePtyHandle())
        env._create_pty_backend = AsyncMock(return_value=fake_backend)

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
