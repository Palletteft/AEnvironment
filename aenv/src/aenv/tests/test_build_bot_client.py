import pytest
import httpx

from aenv.client.build_bot_client import BuildBotClient


@pytest.mark.asyncio
async def test_build_bot_client_triggers_and_keeps_route_header():
    seen = {}

    async def handler(request: httpx.Request) -> httpx.Response:
        seen["url"] = str(request.url)
        seen["auth"] = request.headers.get("authorization")
        seen["payload"] = request.content
        return httpx.Response(
            200,
            json={"task_id": "task-1", "message": "queued"},
            headers={"AEnv-BuildBot-Target": "http://10.0.0.1:8089"},
        )

    transport = httpx.MockTransport(handler)
    async with BuildBotClient(
        "http://api.example.com/api/build-bot",
        headers={"Authorization": "Bearer token"},
        transport=transport,
    ) as client:
        task = await client.trigger_build("env", "v1", "uss://bucket/env")

    assert seen["url"] == "http://api.example.com/api/build-bot/trigger"
    assert seen["auth"] == "Bearer token"
    assert task.task_id == "task-1"
    assert task.route_target == "http://10.0.0.1:8089"


@pytest.mark.asyncio
async def test_build_bot_client_streams_sse_and_sends_route_header():
    seen = {}
    body = b"event: log\ndata: hello\n\nevent: done\ndata: success\n\n"

    async def handler(request: httpx.Request) -> httpx.Response:
        seen["url"] = str(request.url)
        seen["accept"] = request.headers.get("accept")
        seen["target"] = request.headers.get("aenv-buildbot-target")
        return httpx.Response(200, content=body)

    transport = httpx.MockTransport(handler)
    async with BuildBotClient(
        "http://api.example.com/api/build-bot",
        transport=transport,
    ) as client:
        events = [
            event
            async for event in client.stream_task(
                "task-2", route_target="http://10.0.0.2:8089"
            )
        ]

    assert seen["url"] == "http://api.example.com/api/build-bot/tasks/task-2/stream"
    assert seen["accept"] == "text/event-stream"
    assert seen["target"] == "http://10.0.0.2:8089"
    assert [(event.event, event.data) for event in events] == [
        ("log", "hello"),
        ("done", "success"),
    ]


@pytest.mark.asyncio
async def test_build_bot_client_poll_logs():
    """poll_logs polls /tasks/{id}/logs?offset=N and yields BuildLogEvents."""
    call_count = 0
    seen_urls = []

    def handler(request: httpx.Request) -> httpx.Response:
        nonlocal call_count
        call_count += 1
        seen_urls.append(str(request.url))
        offset_param = request.url.params.get("offset", "0")
        log_line = f"line-{offset_param}"
        status = "success" if call_count >= 3 else "running"
        return httpx.Response(
            200,
            json={
                "id": "task-3",
                "status": status,
                "logs": [log_line],
                "log_count": int(offset_param) + 1,
            },
        )

    transport = httpx.MockTransport(handler)
    async with BuildBotClient(
        "http://api.example.com/api/build-bot",
        transport=transport,
    ) as client:
        events = [
            event
            async for event in client.poll_logs(
                "task-3",
                route_target="http://10.0.0.3:8089",
                poll_interval=0.01,
            )
        ]

    assert len(seen_urls) >= 2
    assert all("tasks/task-3/logs" in url and "offset=" in url for url in seen_urls)
    log_events = [(e.event, e.data) for e in events if e.event == "log"]
    assert ("log", "line-0") in log_events


@pytest.mark.asyncio
async def test_build_bot_client_poll_logs_stops_on_terminal_status():
    """poll_logs yields done event and stops when status is success/failed."""

    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json={
                "id": "task-4",
                "status": "success",
                "logs": ["final-line"],
                "log_count": 1,
            },
        )

    transport = httpx.MockTransport(handler)
    async with BuildBotClient(
        "http://api.example.com/api/build-bot",
        transport=transport,
    ) as client:
        events = [
            event
            async for event in client.poll_logs(
                "task-4", poll_interval=0.01
            )
        ]

    assert [(e.event, e.data) for e in events] == [
        ("log", "final-line"),
        ("done", "success"),
    ]
