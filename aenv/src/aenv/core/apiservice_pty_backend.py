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
from contextlib import suppress
from typing import Callable, Optional

import httpx

from aenv.core.pty_protocol import PtyBackend, PtyHandle, PtySize

logger = logging.getLogger("aenv.pty")


def _exception_message(exc: Exception) -> str:
    cls_name = exc.__class__.__name__
    message = str(exc).strip()
    if message:
        return f"{cls_name}: {message}"
    return cls_name


def _raise_for_status(resp: httpx.Response) -> None:
    """Like resp.raise_for_status() but includes the JSON error body if present."""
    if not resp.is_error:
        return
    detail = ""
    try:
        body = resp.json()
        detail = body.get("error", "")
    except Exception:
        pass
    if detail:
        raise httpx.HTTPStatusError(
            f"HTTP {resp.status_code}: {detail}",
            request=resp.request,
            response=resp,
        )
    resp.raise_for_status()


class ApiServicePtyHandle:
    """Handle for a PTY session managed through api-service."""

    def __init__(self, pid: int):
        self._pid = pid
        self._exit_code: Optional[int] = None
        self._stream_error: Optional[str] = None
        self._sse_task: Optional[asyncio.Task] = None
        self._on_pty: Optional[Callable[[bytes], None]] = None
        self._on_state: Optional[Callable[[], None]] = None
        self._connected = asyncio.Event()
        self._disconnecting = False
        self._client: Optional[httpx.AsyncClient] = None
        self._response: Optional[httpx.Response] = None

    @property
    def pid(self) -> int:
        return self._pid

    @property
    def exit_code(self) -> Optional[int]:
        return self._exit_code

    @property
    def stream_error(self) -> Optional[str]:
        return self._stream_error

    async def disconnect(self) -> None:
        self._disconnecting = True
        # Close the SSE response first so the reader task can exit cleanly.
        if self._response is not None:
            with suppress(Exception):
                await self._response.aclose()
        elif self._client is not None:
            with suppress(Exception):
                await self._client.aclose()

        if self._sse_task and not self._sse_task.done():
            try:
                await asyncio.wait_for(self._sse_task, timeout=5.0)
            except asyncio.TimeoutError:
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
            _raise_for_status(resp)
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
        if handle.stream_error:
            raise RuntimeError(
                f"SSE output stream for pid={handle.pid} failed: {handle.stream_error}"
            )

    async def _consume_sse(
        self,
        pid: int,
        on_data: Callable[[bytes], None],
        handle: ApiServicePtyHandle,
    ) -> None:
        client: Optional[httpx.AsyncClient] = None
        stream_cm = None
        response: Optional[httpx.Response] = None

        async def notify_state_change() -> None:
            callback = handle._on_state
            if callback is None:
                return
            result = callback()
            if inspect.isawaitable(result):
                await result

        try:
            client = httpx.AsyncClient(
                timeout=httpx.Timeout(connect=30.0, read=None, write=30.0, pool=30.0)
            )
            handle._client = client
            stream_cm = client.stream(
                "GET",
                f"{self._base_url}/pty/{pid}/output",
                headers=self._headers,
            )
            response = await stream_cm.__aenter__()
            handle._response = response
            _raise_for_status(response)
            handle._connected.set()
            logger.debug("SSE output stream connected for pid=%d", pid)
            async for line in response.aiter_lines():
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
                    await notify_state_change()
                    break
                if "error" in payload:
                    handle._stream_error = payload["error"]
                    logger.warning("SSE error event for pid=%d: %s", pid, payload["error"])
                    await notify_state_change()
                    break
        except asyncio.CancelledError:
            raise
        except Exception as exc:
            if not handle._disconnecting and handle._stream_error is None:
                handle._stream_error = _exception_message(exc)
                await notify_state_change()
            if handle._disconnecting:
                logger.debug(
                    "SSE consumer for pid=%d closed during disconnect", pid, exc_info=True
                )
            else:
                logger.exception("SSE consumer for pid=%d failed", pid)
        finally:
            if (
                not handle._disconnecting
                and handle._exit_code is None
                and handle._stream_error is None
            ):
                handle._stream_error = "pty output stream closed unexpectedly"
                await notify_state_change()
            handle._response = None
            handle._client = None
            if stream_cm is not None:
                with suppress(Exception):
                    await stream_cm.__aexit__(None, None, None)
            elif client is not None:
                with suppress(Exception):
                    await client.aclose()
            handle._connected.set()

    async def send_pty_input(self, pid: int, data: bytes) -> None:
        async with httpx.AsyncClient(timeout=self._timeout) as client:
            resp = await client.post(
                f"{self._base_url}/pty/{pid}/input",
                json={"data": base64.b64encode(data).decode("ascii")},
                headers=self._headers,
            )
            _raise_for_status(resp)

    async def resize_pty(self, pid: int, size: PtySize) -> None:
        async with httpx.AsyncClient(timeout=self._timeout) as client:
            resp = await client.post(
                f"{self._base_url}/pty/{pid}/resize",
                json={"cols": size.cols, "rows": size.rows},
                headers=self._headers,
            )
            _raise_for_status(resp)

    async def kill_pty(self, pid: int) -> bool:
        async with httpx.AsyncClient(timeout=self._timeout) as client:
            resp = await client.delete(
                f"{self._base_url}/pty/{pid}",
                headers=self._headers,
            )
            _raise_for_status(resp)
            return resp.json().get("killed", False)
