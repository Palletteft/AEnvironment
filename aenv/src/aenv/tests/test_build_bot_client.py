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
