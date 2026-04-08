"""
PTY backend that routes all operations through the api-service proxy.

This is the primary (production) backend. The aenv SDK does not need a
sandbox API key; it reuses the existing proxy headers
(AEnvCore-EnvInstance-ID) that are already set up for MCP communication.
"""

import asyncio
import base64
import inspect
import json
import logging
from typing import Callable, Optional

import httpx

from aenv.core.pty_protocol import PtyBackend, PtyHandle, PtySize

logger = logging.getLogger("aenv.pty")


class ApiServicePtyHandle:
    """Handle for a PTY session managed through api-service."""

    def __init__(self, pid: int):
        self._pid = pid
        self._exit_code: Optional[int] = None
        self._sse_task: Optional[asyncio.Task] = None
        self._on_pty: Optional[Callable[[bytes], None]] = None
        self._connected = asyncio.Event()

    @property
    def pid(self) -> int:
        return self._pid

    @property
    def exit_code(self) -> Optional[int]:
        return self._exit_code

    async def disconnect(self) -> None:
        if self._sse_task and not self._sse_task.done():
            self._sse_task.cancel()
            try:
                await self._sse_task
            except asyncio.CancelledError:
                pass


class ApiServicePtyBackend:
    """PTY backend that proxies all operations through api-service HTTP endpoints."""

    def __init__(self, base_url: str, headers: dict[str, str], timeout: float = 30.0):
        self._base_url = base_url.rstrip("/")
        self._headers = dict(headers)
        self._timeout = timeout

    async def create_pty(
        self,
        size: PtySize,
        on_data: Callable[[bytes], None],
        *,
        user: str = "",
        cwd: str = "",
        envs: Optional[dict[str, str]] = None,
    ) -> ApiServicePtyHandle:
        async with httpx.AsyncClient(timeout=self._timeout) as client:
            resp = await client.post(
                f"{self._base_url}/pty",
                json={
                    "cols": size.cols,
                    "rows": size.rows,
                    "user": user,
                    "cwd": cwd,
                },
                headers=self._headers,
            )
            resp.raise_for_status()
            pid = resp.json()["pid"]

        handle = ApiServicePtyHandle(pid)
        handle._sse_task = asyncio.create_task(
            self._consume_sse(pid, on_data, handle)
        )
        await self._wait_sse_connected(handle)
        return handle

    async def connect_pty(
        self,
        pid: int,
        on_data: Callable[[bytes], None],
    ) -> ApiServicePtyHandle:
        handle = ApiServicePtyHandle(pid)
        handle._sse_task = asyncio.create_task(
            self._consume_sse(pid, on_data, handle)
        )
        await self._wait_sse_connected(handle)
        return handle

    async def _wait_sse_connected(self, handle: ApiServicePtyHandle) -> None:
        """Block until the SSE output stream is established (or fails)."""
        try:
            await asyncio.wait_for(handle._connected.wait(), timeout=self._timeout)
        except asyncio.TimeoutError:
            logger.error("SSE output stream for pid=%d failed to connect within %ss", handle.pid, self._timeout)
            if handle._sse_task and not handle._sse_task.done():
                handle._sse_task.cancel()
            raise

    async def _consume_sse(
        self,
        pid: int,
        on_data: Callable[[bytes], None],
        handle: ApiServicePtyHandle,
    ) -> None:
        try:
            async with httpx.AsyncClient(
                timeout=httpx.Timeout(connect=30.0, read=None, write=30.0, pool=30.0)
            ) as client:
                async with client.stream(
                    "GET",
                    f"{self._base_url}/pty/{pid}/output",
                    headers=self._headers,
                ) as resp:
                    resp.raise_for_status()
                    handle._connected.set()
                    logger.debug("SSE output stream connected for pid=%d", pid)
                    async for line in resp.aiter_lines():
                        if not line.startswith("data: "):
                            continue
                        try:
                            payload = json.loads(line[6:])
                        except json.JSONDecodeError:
                            continue

                        if "pty" in payload:
                            data = base64.b64decode(payload["pty"])
                            callback = handle._on_pty or on_data
                            result = callback(data)
                            if inspect.isawaitable(result):
                                await result
                        if "end" in payload:
                            handle._exit_code = payload["end"].get("exit_code")
                            break
                        if "error" in payload:
                            logger.warning("SSE error event for pid=%d: %s", pid, payload["error"])
                            break
        except asyncio.CancelledError:
            raise
        except Exception:
            logger.exception("SSE consumer for pid=%d failed", pid)
        finally:
            handle._connected.set()

    async def send_pty_input(self, pid: int, data: bytes) -> None:
        async with httpx.AsyncClient(timeout=self._timeout) as client:
            resp = await client.post(
                f"{self._base_url}/pty/{pid}/input",
                json={"data": base64.b64encode(data).decode("ascii")},
                headers=self._headers,
            )
            resp.raise_for_status()

    async def resize_pty(self, pid: int, size: PtySize) -> None:
        async with httpx.AsyncClient(timeout=self._timeout) as client:
            resp = await client.post(
                f"{self._base_url}/pty/{pid}/resize",
                json={"cols": size.cols, "rows": size.rows},
                headers=self._headers,
            )
            resp.raise_for_status()

    async def kill_pty(self, pid: int) -> bool:
        async with httpx.AsyncClient(timeout=self._timeout) as client:
            resp = await client.delete(
                f"{self._base_url}/pty/{pid}",
                headers=self._headers,
            )
            resp.raise_for_status()
            return resp.json().get("killed", False)
