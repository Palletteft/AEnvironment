"""
Shell session support for sandbox-backed environments.

Uses the PtyBackend protocol to abstract the underlying PTY implementation,
supporting both the api-service proxy path and the direct sandbox connection.
"""

import asyncio
import base64
import json
import re
import uuid
from contextlib import suppress
from dataclasses import asdict, dataclass
from typing import TYPE_CHECKING, Optional

from aenv.core.exceptions import ShellSessionError
from aenv.core.pty_protocol import PtyBackend, PtyHandle, PtySize

if TYPE_CHECKING:
    from aenv.core.environment import Environment


MARKER_PREFIX = "__AENV_SHELL_MARKER__"
MARKER_PATTERN = re.compile(
    rb"__AENV_SHELL_MARKER__:(?P<marker>[0-9a-f]+):(?P<code>-?\d+)\r?\n?"
)
TOKEN_VERSION = 2
RETRYABLE_STREAM_MARKERS = (
    "http status 502",
    "bad gateway",
    "gateway timeout",
    "service unavailable",
    "code = unavailable",
    "unavailable",
    "unexpected eof",
    "transport is closing",
    "connection reset by peer",
    "client connection lost",
    "stream terminated by rst_stream",
    "pty output stream closed unexpectedly",
    "readerror",
)
RESTARTABLE_SESSION_MARKERS = (
    "process with pid",
    "no such process",
    "http status 404",
)
SHELL_BOOTSTRAP_COMMAND = (
    "unset PROMPT_COMMAND; "
    "export PS0='' PS1='' PS2='' PS4=''; "
    "bind 'set enable-bracketed-paste off' >/dev/null 2>&1 || true; "
    "stty -echo"
)


def _is_retryable_stream_error(message: Optional[str]) -> bool:
    if not message:
        return False

    lowered = message.lower()
    trimmed = lowered.strip()
    if trimmed == "eof" or trimmed.endswith(": eof"):
        return True
    if "context deadline exceeded" in lowered and "timeout" in lowered:
        return True

    return any(marker in lowered for marker in RETRYABLE_STREAM_MARKERS)


def _is_restartable_session_error(message: Optional[str]) -> bool:
    if not message:
        return False

    lowered = message.lower()
    if "process with pid" in lowered and "not found" in lowered:
        return True
    return any(marker in lowered for marker in RESTARTABLE_SESSION_MARKERS)


@dataclass
class ShellResult:
    pid: int
    stdout: str
    stderr: str
    exit_code: int
    error: Optional[str] = None


@dataclass
class ShellSessionState:
    env_name: str
    instance_id: str
    sandbox_id: str
    pty_pid: int
    user: str
    cwd: str
    cols: int
    rows: int

    def to_token(self) -> str:
        payload = {"version": TOKEN_VERSION, "state": asdict(self)}
        return base64.urlsafe_b64encode(json.dumps(payload).encode("utf-8")).decode(
            "ascii"
        )

    @classmethod
    def from_token(cls, token: str) -> "ShellSessionState":
        try:
            raw = base64.urlsafe_b64decode(token.encode("ascii")).decode("utf-8")
            payload = json.loads(raw)
        except Exception as exc:
            raise ShellSessionError("Invalid shell session token") from exc

        if payload.get("version") != TOKEN_VERSION:
            raise ShellSessionError(
                f"Unsupported shell session token version: {payload.get('version')}"
            )

        state = payload.get("state")
        if not isinstance(state, dict):
            raise ShellSessionError("Invalid shell session token payload")

        try:
            return cls(**state)
        except TypeError as exc:
            raise ShellSessionError("Incomplete shell session token") from exc


class ShellSession:
    def __init__(
        self,
        env: "Environment",
        state: ShellSessionState,
        backend: PtyBackend,
        handle: PtyHandle,
    ):
        self._env = env
        self._state = state
        self._backend = backend
        self._handle = handle
        self._closed = False
        self._buffer = bytearray()
        self._data_event = asyncio.Event()
        self._pending_marker: Optional[str] = None
        self._pending_start_offset: Optional[int] = None
        self._reconnect_lock = asyncio.Lock()

    @classmethod
    async def create(
        cls,
        env: "Environment",
        backend: PtyBackend,
        *,
        user: str,
        cwd: str,
        cols: int,
        rows: int,
    ) -> "ShellSession":
        if not env._instance:
            raise ShellSessionError("Environment instance is not available")

        sandbox_id = env._instance.id
        buffered_data: list[bytes] = []
        try:
            handle = await backend.create_pty(
                PtySize(rows=rows, cols=cols),
                buffered_data.append,
                user=user,
                cwd=cwd,
            )
        except Exception as exc:
            raise ShellSessionError(
                f"Failed to create shell session in sandbox '{sandbox_id}': {exc}"
            ) from exc

        state = ShellSessionState(
            env_name=env.env_name,
            instance_id=env._instance.id,
            sandbox_id=sandbox_id,
            pty_pid=handle.pid,
            user=user,
            cwd=cwd,
            cols=cols,
            rows=rows,
        )
        session = cls(env, state, backend, handle)
        session._bind_handle(handle)
        for chunk in buffered_data:
            await session._on_pty_data(chunk)
        try:
            await session._bootstrap_shell()
        except Exception:
            with suppress(Exception):
                await backend.kill_pty(handle.pid)
            with suppress(Exception):
                await handle.disconnect()
            raise
        return session

    @classmethod
    async def attach(
        cls,
        env: "Environment",
        state: ShellSessionState,
        backend: PtyBackend,
    ) -> "ShellSession":
        buffered_data: list[bytes] = []
        try:
            handle = await backend.connect_pty(
                state.pty_pid, buffered_data.append
            )
        except Exception as exc:
            raise ShellSessionError(
                f"Failed to attach to shell session '{state.pty_pid}': {exc}"
            ) from exc

        session = cls(env, state, backend, handle)
        session._bind_handle(handle)
        for chunk in buffered_data:
            await session._on_pty_data(chunk)
        return session

    @property
    def token(self) -> str:
        return self.serialize()

    @property
    def pid(self) -> int:
        return self._state.pty_pid

    @property
    def sandbox_id(self) -> str:
        return self._state.sandbox_id

    @property
    def instance_id(self) -> str:
        return self._state.instance_id

    def serialize(self) -> str:
        return self._state.to_token()

    async def send(self, text: str) -> None:
        if self._closed:
            raise ShellSessionError("Shell session is already closed")
        if self._pending_marker:
            raise ShellSessionError("Shell session already has a pending command")
        if not isinstance(text, str) or not text:
            raise ShellSessionError("text must be a non-empty string")

        command_body = text if text.endswith("\n") else f"{text}\n"

        for attempt in range(2):
            await self._ensure_alive()
            marker = uuid.uuid4().hex
            command_text = (
                command_body + f"printf '\\n{MARKER_PREFIX}:{marker}:%s\\n' \"$?\"\n"
            )

            self._pending_marker = marker
            self._pending_start_offset = len(self._buffer)

            try:
                await self._backend.send_pty_input(
                    self.pid, command_text.encode("utf-8")
                )
                return
            except Exception as exc:
                self._pending_marker = None
                self._pending_start_offset = None
                if attempt == 0 and _is_restartable_session_error(str(exc)):
                    await self._restart_shell()
                    continue
                raise ShellSessionError(
                    f"Failed to send input to shell session '{self.pid}': {exc}"
                ) from exc

    async def wait(self, timeout: Optional[float] = None) -> ShellResult:
        if self._closed:
            raise ShellSessionError("Shell session is already closed")
        if not self._pending_marker or self._pending_start_offset is None:
            raise ShellSessionError("Shell session has no pending command")

        loop = asyncio.get_event_loop()
        deadline = None if timeout is None else loop.time() + timeout
        marker_bytes = self._pending_marker.encode("ascii")

        while True:
            match = self._find_marker(marker_bytes)
            if match:
                stdout_bytes, exit_code, consume_to = match
                del self._buffer[:consume_to]
                self._pending_marker = None
                self._pending_start_offset = None
                return ShellResult(
                    pid=self.pid,
                    stdout=stdout_bytes.decode("utf-8", errors="replace"),
                    stderr="",
                    exit_code=exit_code,
                )

            if self._handle.exit_code is not None:
                self._pending_marker = None
                self._pending_start_offset = None
                raise ShellSessionError(
                    f"Shell session exited before command completed (exit_code={self._handle.exit_code})"
                )

            stream_error = getattr(self._handle, "stream_error", None)
            if stream_error:
                if await self._reconnect_stream_if_needed():
                    continue
                self._pending_marker = None
                self._pending_start_offset = None
                raise ShellSessionError(
                    f"Shell session output stream failed before command completed: {stream_error}"
                )

            timeout_remaining = None
            if deadline is not None:
                timeout_remaining = deadline - loop.time()
                if timeout_remaining <= 0:
                    raise ShellSessionError("Timed out waiting for shell command to finish")

            self._data_event.clear()
            try:
                await asyncio.wait_for(self._data_event.wait(), timeout=timeout_remaining)
            except asyncio.TimeoutError as exc:
                raise ShellSessionError(
                    "Timed out waiting for shell command to finish"
                ) from exc

    async def run(self, text: str, timeout: Optional[float] = None) -> ShellResult:
        await self.send(text)
        return await self.wait(timeout=timeout)

    async def close(self) -> bool:
        if self._closed:
            return True

        try:
            await self._backend.kill_pty(self.pid)
        except Exception as exc:
            raise ShellSessionError(
                f"Failed to close shell session '{self.pid}': {exc}"
            ) from exc
        finally:
            try:
                await self._handle.disconnect()
            except Exception:
                pass
            self._closed = True

        return True

    async def detach(self) -> bool:
        """Disconnect the local PTY stream without killing the remote shell."""
        if self._closed:
            return True

        try:
            await self._handle.disconnect()
        except Exception as exc:
            raise ShellSessionError(
                f"Failed to detach shell session '{self.pid}': {exc}"
            ) from exc
        finally:
            self._closed = True

        return True

    async def resize(self, cols: int, rows: int) -> None:
        if cols <= 0 or rows <= 0:
            raise ShellSessionError("cols and rows must be positive integers")

        await self._ensure_alive()
        try:
            await self._backend.resize_pty(
                self.pid,
                PtySize(rows=rows, cols=cols),
            )
        except Exception as exc:
            raise ShellSessionError(
                f"Failed to resize shell session '{self.pid}': {exc}"
            ) from exc

        self._state.cols = cols
        self._state.rows = rows

    async def _bootstrap_shell(self) -> None:
        try:
            await self.send(SHELL_BOOTSTRAP_COMMAND)
            await self.wait(timeout=5.0)
        except Exception as exc:
            raise ShellSessionError(
                f"Failed to initialize shell session '{self.pid}': {exc}"
            ) from exc
        finally:
            self._buffer.clear()
            self._data_event.clear()

    def _bind_handle(self, handle: PtyHandle) -> None:
        self._handle = handle
        if hasattr(handle, "_on_pty"):
            handle._on_pty = self._on_pty_data
        if hasattr(handle, "_on_state"):
            handle._on_state = self._on_handle_state_change

    async def _on_pty_data(self, data: bytes) -> None:
        self._buffer.extend(data)
        self._data_event.set()

    async def _on_handle_state_change(self) -> None:
        self._data_event.set()

    async def _ensure_alive(self) -> None:
        if self._handle.exit_code is not None:
            raise ShellSessionError(
                f"Shell session is no longer running (exit_code={self._handle.exit_code})"
            )
        try:
            if await self._reconnect_stream_if_needed():
                return
        except ShellSessionError as exc:
            if _is_restartable_session_error(str(exc)):
                await self._restart_shell()
                return
            raise

        stream_error = getattr(self._handle, "stream_error", None)
        if stream_error:
            if _is_restartable_session_error(stream_error):
                await self._restart_shell()
                return
            raise ShellSessionError(
                f"Shell session output stream failed: {stream_error}"
            )

    async def _reconnect_stream_if_needed(self, *, force: bool = False) -> bool:
        if self._closed or self._handle.exit_code is not None:
            return False

        initial_error = getattr(self._handle, "stream_error", None)
        if not force and not _is_retryable_stream_error(initial_error):
            return False

        async with self._reconnect_lock:
            if self._closed or self._handle.exit_code is not None:
                return False

            current_error = getattr(self._handle, "stream_error", None)
            if not force and not _is_retryable_stream_error(current_error):
                return False

            old_handle = self._handle
            buffered_data: list[bytes] = []
            try:
                handle = await self._backend.connect_pty(
                    self.pid, buffered_data.append
                )
            except Exception as exc:
                raise ShellSessionError(
                    f"Failed to reconnect shell session '{self.pid}' after output stream interruption: {exc}"
                ) from exc

            self._bind_handle(handle)
            for chunk in buffered_data:
                await self._on_pty_data(chunk)

            try:
                await old_handle.disconnect()
            except Exception:
                pass

            self._data_event.set()
            return True

    async def _restart_shell(self) -> None:
        if self._closed:
            raise ShellSessionError("Shell session is already closed")

        async with self._reconnect_lock:
            if self._closed:
                raise ShellSessionError("Shell session is already closed")

            old_handle = self._handle
            buffered_data: list[bytes] = []
            try:
                handle = await self._backend.create_pty(
                    PtySize(rows=self._state.rows, cols=self._state.cols),
                    buffered_data.append,
                    user=self._state.user,
                    cwd=self._state.cwd,
                )
            except Exception as exc:
                raise ShellSessionError(
                    f"Failed to restart shell session '{self.pid}' after PTY expiration: {exc}"
                ) from exc

            self._state.pty_pid = handle.pid
            self._buffer.clear()
            self._data_event.clear()
            self._pending_marker = None
            self._pending_start_offset = None
            self._bind_handle(handle)
            for chunk in buffered_data:
                await self._on_pty_data(chunk)

            try:
                await old_handle.disconnect()
            except Exception:
                pass

            try:
                await self._bootstrap_shell()
            except Exception:
                with suppress(Exception):
                    await self._backend.kill_pty(handle.pid)
                with suppress(Exception):
                    await handle.disconnect()
                raise

            self._data_event.set()

    def _find_marker(self, marker_bytes: bytes) -> Optional[tuple[bytes, int, int]]:
        if self._pending_start_offset is None:
            return None

        chunk = bytes(self._buffer[self._pending_start_offset :])
        match = MARKER_PATTERN.search(chunk)
        if not match or match.group("marker") != marker_bytes:
            return None

        stdout_bytes = chunk[: match.start()]
        exit_code = int(match.group("code").decode("ascii"))
        consume_to = self._pending_start_offset + match.end()
        return stdout_bytes, exit_code, consume_to
