from cli.extends.artifacts.artifacts_builder import (
    ArtifactBuildContext,
    RemoteArtifactBuilder,
    image_ref_with_digest,
    parse_image_digest_from_text,
)


def _test_auth_header():
    return "Bearer " + "-".join(("test", "session"))


def test_remote_builder_defaults_to_api_service_build_bot(monkeypatch):
    import cli.utils.api_helpers as api_helpers

    monkeypatch.setattr(
        api_helpers,
        "get_system_url",
        lambda: "https://compass.example.com/aenv-api-service",
    )

    builder = RemoteArtifactBuilder({"type": "remote"})

    assert (
        builder.bot_url == "https://compass.example.com/aenv-api-service/api/build-bot"
    )


def test_image_digest_helpers_preserve_registry_port():
    digest = "sha256:" + "a" * 64

    assert parse_image_digest_from_text(f"1.0.0: digest: {digest} size: 123") == digest
    assert (
        image_ref_with_digest("localhost:5000/ai-infra/env:1.0.0", digest)
        == f"localhost:5000/ai-infra/env@{digest}"
    )
    assert (
        image_ref_with_digest(f"localhost:5000/ai-infra/env@{digest}", digest)
        == f"localhost:5000/ai-infra/env@{digest}"
    )


def test_remote_builder_keeps_proxy_route_header(monkeypatch):
    import urllib.request

    import cli.utils.api_helpers as api_helpers

    route_target = "http://10.161.52.101:8089"
    seen = {}

    monkeypatch.setattr(api_helpers, "get_system_url", lambda: "http://api.example.com")
    monkeypatch.setattr(
        api_helpers,
        "get_api_headers",
        lambda: {
            "Authorization": _test_auth_header(),
            "Content-Type": "application/json",
            "Accept": "application/json",
        },
    )

    class FakeResponse:
        headers = {RemoteArtifactBuilder.ROUTE_HEADER: route_target}

        def __enter__(self):
            return self

        def __exit__(self, exc_type, exc, tb):
            return False

        def read(self):
            return b'{"task_id":"task-1","message":"queued"}'

    def fake_urlopen(req, timeout):
        seen["trigger_url"] = req.full_url
        seen["trigger_auth"] = req.get_header("Authorization")
        seen["trigger_content_type"] = req.get_header("Content-type")
        return FakeResponse()

    monkeypatch.setattr(urllib.request, "urlopen", fake_urlopen)

    builder = RemoteArtifactBuilder({"type": "remote"})
    monkeypatch.setattr(
        builder, "_stream_logs", lambda task_id: seen.update(task_id=task_id)
    )

    builder.trigger(
        ArtifactBuildContext(
            work_dir="/tmp",
            platform="linux/amd64",
            image_name="env",
            image_tag="v1",
            build_config={"uss_url": "uss://bucket/env"},
        )
    )

    assert seen["trigger_url"] == "http://api.example.com/api/build-bot/trigger"
    assert seen["trigger_auth"] == _test_auth_header()
    assert seen["trigger_content_type"] == "application/json"
    assert seen["task_id"] == "task-1"
    assert builder.route_target == route_target


def test_remote_builder_sends_route_header_to_stream(monkeypatch):
    import urllib.request

    import cli.utils.api_helpers as api_helpers

    route_target = "http://10.161.52.102:8089"
    seen = {}

    monkeypatch.setattr(
        api_helpers,
        "get_api_headers",
        lambda: {
            "Authorization": _test_auth_header(),
            "Content-Type": "application/json",
            "Accept": "application/json",
        },
    )

    class FakeSSE:
        def __enter__(self):
            return self

        def __exit__(self, exc_type, exc, tb):
            return False

        def __iter__(self):
            return iter([b"event: done\n", b"data: success\n", b"\n"])

    def fake_urlopen(req, timeout):
        headers = {key.lower(): value for key, value in req.header_items()}
        seen["stream_url"] = req.full_url
        seen["stream_auth"] = req.get_header("Authorization")
        seen["stream_accept"] = req.get_header("Accept")
        seen["stream_target"] = headers[RemoteArtifactBuilder.ROUTE_HEADER.lower()]
        return FakeSSE()

    monkeypatch.setattr(urllib.request, "urlopen", fake_urlopen)

    builder = RemoteArtifactBuilder(
        {"build_bot": {"url": "http://api.example.com/api/build-bot"}}
    )
    builder.route_target = route_target
    builder._stream_logs("task-2")

    assert (
        seen["stream_url"] == "http://api.example.com/api/build-bot/tasks/task-2/stream"
    )
    assert seen["stream_auth"] == _test_auth_header()
    assert seen["stream_accept"] == "text/event-stream"
    assert seen["stream_target"] == route_target


def test_remote_builder_captures_digest_from_stream(monkeypatch):
    import urllib.request

    import cli.utils.api_helpers as api_helpers

    digest = "sha256:" + "b" * 64

    monkeypatch.setattr(api_helpers, "get_api_headers", lambda: {})

    class FakeSSE:
        def __enter__(self):
            return self

        def __exit__(self, exc_type, exc, tb):
            return False

        def __iter__(self):
            return iter(
                [
                    f"data: 1.0.0: digest: {digest} size: 123\n".encode(),
                    b"event: done\n",
                    b"data: success\n",
                    b"\n",
                ]
            )

    monkeypatch.setattr(urllib.request, "urlopen", lambda req, timeout: FakeSSE())

    builder = RemoteArtifactBuilder(
        {"build_bot": {"url": "http://api.example.com/api/build-bot"}}
    )
    builder._stream_logs("task-3")

    assert builder._last_digest == digest
