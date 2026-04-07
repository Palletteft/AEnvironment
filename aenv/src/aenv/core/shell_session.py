"""
Shell session support for sandbox-backed environments.
"""

import asyncio
import base64
import json
import os
import re
import shlex
import uuid
from dataclasses import asdict, dataclass
from typing import TYPE_CHECKING, Any, Dict, Optional

from aenv.core.exceptions import ShellSessionError

if TYPE_CHECKING:
    from aenv.core.environment import Environment


MARKER_PREFIX = "__AENV_SHELL_MARKER__"
TOKEN_VERSION = 1
DEFAULT_SHELL_POLL_INTERVAL = 0.5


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
    session_id: str
    session_dir: str
    input_path: str
    output_path: str
    shell_pid_path: str
    keepalive_pid_path: str
    user: str
    cwd: str
    cols: int
    rows: int
    offset: int = 0
    pending_marker: Optional[str] = None
    pending_start_offset: Optional[int] = None
    pending_payload_path: Optional[str] = None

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
    def __init__(self, env: "Environment", state: ShellSessionState):
        self._env = env
        self._state = state
        self._closed = False

    @property
    def token(self) -> str:
        return self.serialize()

    @property
    def pid(self) -> int:
        return self._read_pid_from_state(default=0)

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
        if self._state.pending_marker:
            raise ShellSessionError("Shell session already has a pending command")
        if not isinstance(text, str) or not text:
            raise ShellSessionError("text must be a non-empty string")

        await self._ensure_alive()
        offset = await self._get_output_size()
        marker = uuid.uuid4().hex
        payload_path = os.path.join(
            self._state.session_dir, f"payload-{marker}.sh"
        )

        command_text = text if text.endswith("\n") else f"{text}\n"
        command_text += (
            f"printf '\\n{MARKER_PREFIX}:{marker}:%s\\n' \"$?\"\n"
        )
        await self._env.write_file_text(payload_path, command_text)
        await self._env._run_sandbox_command(
            f"cat {shlex.quote(payload_path)} > {shlex.quote(self._state.input_path)}"
        )

        self._state.pending_marker = marker
        self._state.pending_start_offset = offset
        self._state.pending_payload_path = payload_path

    async def wait(
        self,
        timeout: Optional[float] = None,
        poll_interval: float = DEFAULT_SHELL_POLL_INTERVAL,
    ) -> ShellResult:
        if self._closed:
            raise ShellSessionError("Shell session is already closed")
        if not self._state.pending_marker or self._state.pending_start_offset is None:
            raise ShellSessionError("Shell session has no pending command")

        await self._ensure_alive()
        start = asyncio.get_event_loop().time()
        marker_bytes = self._state.pending_marker.encode("ascii")
        read_offset = self._state.pending_start_offset

        while True:
            chunk = await self._read_output_chunk(read_offset)
            if chunk:
                match = re.search(
                    rb"__AENV_SHELL_MARKER__:(?P<marker>[0-9a-f]+):(?P<code>-?\d+)\r?\n?",
                    chunk,
                )
                if match and match.group("marker") == marker_bytes:
                    stdout_bytes = chunk[: match.start()]
                    exit_code = int(match.group("code").decode("ascii"))
                    read_offset += match.end()
                    self._state.offset = read_offset
                    await self._cleanup_payload()
                    self._state.pending_marker = None
                    self._state.pending_start_offset = None
                    self._state.pending_payload_path = None
                    return ShellResult(
                        pid=self.pid,
                        stdout=stdout_bytes.decode("utf-8", errors="replace"),
                        stderr="",
                        exit_code=exit_code,
                    )

            if timeout is not None and asyncio.get_event_loop().time() - start > timeout:
                raise ShellSessionError("Timed out waiting for shell command to finish")

            await asyncio.sleep(poll_interval)

    async def close(self) -> bool:
        if self._closed:
            return True

        kill_script = f"""
set +e
if [ -s {shlex.quote(self._state.shell_pid_path)} ]; then
  kill $(cat {shlex.quote(self._state.shell_pid_path)}) >/dev/null 2>&1 || true
fi
if [ -s {shlex.quote(self._state.keepalive_pid_path)} ]; then
  kill $(cat {shlex.quote(self._state.keepalive_pid_path)}) >/dev/null 2>&1 || true
fi
rm -rf {shlex.quote(self._state.session_dir)}
"""
        await self._env._run_sandbox_command(kill_script)
        self._closed = True
        return True

    async def resize(self, cols: int, rows: int) -> None:
        if cols <= 0 or rows <= 0:
            raise ShellSessionError("cols and rows must be positive integers")
        self._state.cols = cols
        self._state.rows = rows

    async def _ensure_alive(self) -> None:
        pid = self._read_pid_from_state()
        await self._env._run_sandbox_command(
            f"kill -0 {pid}",
            timeout=10.0,
        )

    def _read_pid_from_state(self, default: Optional[int] = None) -> int:
        cached = getattr(self, "_cached_pid", None)
        if cached is not None:
            return int(cached)
        if default is not None:
            return default
        raise ShellSessionError("Shell session PID is not available")

    async def refresh_pid(self) -> int:
        output = await self._env._run_sandbox_command(
            f"cat {shlex.quote(self._state.shell_pid_path)}"
        )
        try:
            pid = int(output.strip())
        except ValueError as exc:
            raise ShellSessionError("Failed to read shell PID") from exc
        self._cached_pid = pid
        return pid

    async def _get_output_size(self) -> int:
        output = await self._env._run_sandbox_command(
            f"if [ -f {shlex.quote(self._state.output_path)} ]; then wc -c < {shlex.quote(self._state.output_path)}; else echo 0; fi"
        )
        try:
            return int(output.strip() or "0")
        except ValueError as exc:
            raise ShellSessionError("Failed to determine shell output size") from exc

    async def _read_output_chunk(self, offset: int) -> bytes:
        script = f"""
python3 - <<'PY'
import base64
from pathlib import Path

path = Path({self._python_string(self._state.output_path)})
offset = {offset}
data = b''
if path.exists():
    with path.open('rb') as fh:
        fh.seek(offset)
        data = fh.read()
print(base64.b64encode(data).decode('ascii'))
PY
"""
        encoded = await self._env._run_sandbox_command(script)
        encoded = encoded.strip()
        if not encoded:
            return b""
        return base64.b64decode(encoded.encode("ascii"))

    async def _cleanup_payload(self) -> None:
        if self._state.pending_payload_path:
            await self._env._run_sandbox_command(
                f"rm -f {shlex.quote(self._state.pending_payload_path)}"
            )

    @staticmethod
    def _python_string(value: str) -> str:
        return repr(value)
