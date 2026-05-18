import asyncio
import json
from dataclasses import dataclass
from typing import AsyncIterator, Mapping, Optional

import httpx

ROUTE_HEADER = "AEnv-BuildBot-Target"


@dataclass
class BuildTask:
    task_id: str
    route_target: str = ""
    payload: Optional[dict] = None


@dataclass
class BuildLogEvent:
    event: str
    data: str


class BuildBotClient:
    """Async client for the api-service build-bot proxy."""

    def __init__(
        self,
        base_url: str,
        *,
        headers: Optional[Mapping[str, str]] = None,
        timeout: float = 600.0,
        transport: Optional[httpx.AsyncBaseTransport] = None,
    ):
        self.base_url = base_url.rstrip("/")
        self.headers = dict(headers or {})
        self.timeout = timeout
        self.transport = transport
        self._client: Optional[httpx.AsyncClient] = None

    async def __aenter__(self):
        await self.connect()
        return self

    async def __aexit__(self, exc_type, exc_val, exc_tb):
        await self.close()

    async def connect(self):
        if self._client is not None:
            return
        self._client = httpx.AsyncClient(
            timeout=httpx.Timeout(
                connect=30.0, read=self.timeout, write=30.0, pool=30.0
            ),
            headers=self.headers,
            transport=self.transport,
            limits=httpx.Limits(max_connections=500, max_keepalive_connections=100),
        )

    async def close(self):
        if self._client is not None:
            await self._client.aclose()
            self._client = None

    async def _ensure_client(self) -> httpx.AsyncClient:
        if self._client is None:
            await self.connect()
        assert self._client is not None
        return self._client

    async def trigger_build(
        self, env_name: str, version: str, uss_url: str
    ) -> BuildTask:
        client = await self._ensure_client()
        response = await client.post(
            f"{self.base_url}/trigger",
            json={"env_name": env_name, "version": version, "uss_url": uss_url},
            headers={"Content-Type": "application/json"},
        )
        response.raise_for_status()
        payload = response.json()
        task_id = payload.get("task_id") or payload.get("data", {}).get("task_id")
        if not task_id:
            raise RuntimeError(f"build_bot returned no task_id: {payload}")
        return BuildTask(
            task_id=task_id,
            route_target=response.headers.get(ROUTE_HEADER, ""),
            payload=payload,
        )

    async def stream_task(
        self, task_id: str, *, route_target: str = ""
    ) -> AsyncIterator[BuildLogEvent]:
        client = await self._ensure_client()
        headers = {"Accept": "text/event-stream"}
        if route_target:
            headers[ROUTE_HEADER] = route_target
        async with client.stream(
            "GET", f"{self.base_url}/tasks/{task_id}/stream", headers=headers
        ) as response:
            response.raise_for_status()
            event = "log"
            async for line in response.aiter_lines():
                line = line.rstrip("\r")
                if line.startswith("event:"):
                    event = line[6:].strip()
                    continue
                if line.startswith("data:"):
                    yield BuildLogEvent(event=event, data=line[5:].strip())
                    event = "log"
                elif line == "":
                    event = "log"

    async def poll_logs(
        self,
        task_id: str,
        *,
        route_target: str = "",
        poll_interval: float = 1.0,
    ) -> AsyncIterator[BuildLogEvent]:
        """Poll task logs via /tasks/{id}/logs?offset=N (short HTTP requests).

        Unlike stream_task (long-lived SSE), each poll is a quick request/response,
        so the api-service reverse proxy does NOT hold a connection open.
        """
        client = await self._ensure_client()
        offset = 0
        headers = {}
        if route_target:
            headers[ROUTE_HEADER] = route_target
        while True:
            response = await client.get(
                f"{self.base_url}/tasks/{task_id}/logs",
                params={"offset": str(offset)},
                headers=headers or None,
            )
            response.raise_for_status()
            data = response.json()
            logs: list[str] = data.get("logs", [])
            status: str = data.get("status", "")
            for line in logs:
                yield BuildLogEvent(event="log", data=line)
            offset += len(logs)
            if status in ("success", "failed"):
                yield BuildLogEvent(event="done", data=status)
                return
            yield BuildLogEvent(event="status", data=status)
            await asyncio.sleep(poll_interval)

    async def wait_task(self, task: BuildTask) -> str:
        last_status = None
        async for event in self.stream_task(
            task.task_id, route_target=task.route_target
        ):
            if event.event in {"status", "done"}:
                last_status = event.data
            if event.event == "done":
                break
        if last_status == "failed":
            raise RuntimeError("Remote build failed. See logs above.")
        if last_status != "success":
            raise RuntimeError(
                f"Remote build ended with unexpected status: {last_status}"
            )
        return last_status
