import asyncio
import json
from pathlib import Path
from typing import Optional

from aenv.build.core import BuildRequest


class AEnvDaemonServer:
    """Small local daemon with idle-exit semantics."""

    def __init__(self, *, socket_path: Path, idle_timeout: float = 60.0):
        self.socket_path = Path(socket_path)
        self.idle_timeout = idle_timeout
        self._server: Optional[asyncio.AbstractServer] = None
        self._started = asyncio.Event()
        self._stop = asyncio.Event()
        self._active_requests = 0
        self._idle_task: Optional[asyncio.Task] = None

    async def serve(self):
        self.socket_path.parent.mkdir(parents=True, exist_ok=True)
        if self.socket_path.exists():
            self.socket_path.unlink()
        self._server = await asyncio.start_unix_server(
            self._handle_client, path=str(self.socket_path)
        )
        self._started.set()
        self._schedule_idle_check()
        async with self._server:
            await self._stop.wait()
        await self.stop()

    async def wait_started(self):
        await self._started.wait()

    async def stop(self):
        if self._idle_task:
            self._idle_task.cancel()
            self._idle_task = None
        if self._server:
            self._server.close()
            await self._server.wait_closed()
            self._server = None
        if self.socket_path.exists():
            self.socket_path.unlink()
        self._stop.set()

    async def _handle_client(
        self, reader: asyncio.StreamReader, writer: asyncio.StreamWriter
    ):
        try:
            raw = await reader.readline()
            if not raw:
                return
            self._active_requests += 1
            if self._idle_task:
                self._idle_task.cancel()
                self._idle_task = None
            request = json.loads(raw.decode("utf-8"))
            if request.get("method") == "build":
                await self._handle_build(request, writer)
            else:
                await self._write_event(writer, "result", {"ok": True})
        except Exception as exc:
            await self._write_event(writer, "error", str(exc))
        finally:
            self._active_requests = max(0, self._active_requests - 1)
            writer.close()
            await writer.wait_closed()
            self._schedule_idle_check()

    async def _handle_build(self, request: dict, writer: asyncio.StreamWriter):
        from aenv.build.remote import run_remote_build_async

        build_request = BuildRequest.from_dict(request.get("params") or {})

        async def emit(message: str):
            await self._write_event(writer, "log", message)

        result = await run_remote_build_async(build_request, emit=emit)
        await self._write_event(writer, "result", result.to_dict())

    async def _write_event(self, writer: asyncio.StreamWriter, event: str, data):
        writer.write(
            (json.dumps({"event": event, "data": data}) + "\n").encode("utf-8")
        )
        await writer.drain()

    def _schedule_idle_check(self):
        if self._active_requests != 0 or self._stop.is_set():
            return
        if self._idle_task and not self._idle_task.done():
            return
        self._idle_task = asyncio.create_task(self._exit_when_idle())

    async def _exit_when_idle(self):
        await asyncio.sleep(self.idle_timeout)
        if self._active_requests == 0:
            self._stop.set()
