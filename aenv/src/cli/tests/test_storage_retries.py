from pathlib import Path

import pytest
import requests

from cli.extends.storage import storage_manager
from cli.extends.storage.storage_manager import AEnvHubStorage, StorageContext


def test_remote_storage_retries_retryable_error(monkeypatch):
    attempts = 0
    sleeps = []

    def operation():
        nonlocal attempts
        attempts += 1
        if attempts == 1:
            raise requests.ConnectionError("temporary connection issue")
        return "ok"

    monkeypatch.setattr(storage_manager, "_REMOTE_STORAGE_MAX_ATTEMPTS", 3)
    monkeypatch.setattr(
        storage_manager, "_remote_storage_retry_delay", lambda attempt: 0.5
    )
    monkeypatch.setattr(storage_manager.time, "sleep", sleeps.append)

    assert storage_manager._with_remote_storage_retries(operation, "Upload x") == "ok"
    assert attempts == 2
    assert sleeps == [0.5]


def test_remote_storage_does_not_retry_non_retryable_error(monkeypatch):
    attempts = 0

    def operation():
        nonlocal attempts
        attempts += 1
        raise ValueError("bad input")

    monkeypatch.setattr(storage_manager, "_REMOTE_STORAGE_MAX_ATTEMPTS", 3)

    with pytest.raises(ValueError, match="bad input"):
        storage_manager._with_remote_storage_retries(operation, "Upload x")

    assert attempts == 1


def test_remote_storage_retries_http_429(monkeypatch):
    attempts = 0
    response = requests.Response()
    response.status_code = 429
    error = requests.HTTPError("rate limited", response=response)

    def operation():
        nonlocal attempts
        attempts += 1
        if attempts == 1:
            raise error
        return "ok"

    monkeypatch.setattr(storage_manager, "_REMOTE_STORAGE_MAX_ATTEMPTS", 2)
    monkeypatch.setattr(
        storage_manager, "_remote_storage_retry_delay", lambda attempt: 0
    )
    monkeypatch.setattr(storage_manager.time, "sleep", lambda delay: None)

    assert storage_manager._with_remote_storage_retries(operation, "Sign URL") == "ok"
    assert attempts == 2


def test_aenv_hub_upload_retries_put_and_uses_timeout(monkeypatch, tmp_path):
    source = tmp_path / "source"
    source.mkdir()
    (source / "Dockerfile").write_text("FROM scratch\n", encoding="utf-8")

    class FakeConfigManager:
        def get_storage_config(self):
            return {"type": "aenv_hub", "custom": {}}

    class FakeHubClient:
        @classmethod
        def load_client(cls):
            return cls()

        def apply_sign_url(self, name, version, file, style=None):
            return f"https://oss.example.com/aenv/{name}-{version}/{file}?signed=1"

    class FakeResponse:
        def __init__(self, status_code):
            self.status_code = status_code

        def raise_for_status(self):
            if self.status_code >= 400:
                response = requests.Response()
                response.status_code = self.status_code
                raise requests.HTTPError("failed", response=response)

    puts = []

    class FakeSession:
        def put(self, url, data, headers, timeout):
            puts.append(
                {
                    "url": url,
                    "headers": headers,
                    "timeout": timeout,
                    "file_name": Path(data.name).name,
                }
            )
            if len(puts) == 1:
                return FakeResponse(429)
            return FakeResponse(200)

    monkeypatch.setattr(
        storage_manager, "get_config_manager", lambda: FakeConfigManager()
    )
    monkeypatch.setattr(storage_manager, "AEnvHubClient", FakeHubClient)
    monkeypatch.setattr(storage_manager, "_REMOTE_STORAGE_MAX_ATTEMPTS", 2)
    monkeypatch.setattr(storage_manager, "_REMOTE_STORAGE_CONNECT_TIMEOUT_SECONDS", 3.0)
    monkeypatch.setattr(storage_manager, "_REMOTE_STORAGE_READ_TIMEOUT_SECONDS", 9.0)
    monkeypatch.setattr(
        storage_manager, "_remote_storage_retry_delay", lambda attempt: 0
    )
    monkeypatch.setattr(storage_manager.time, "sleep", lambda delay: None)

    result = AEnvHubStorage(session=FakeSession()).upload(
        StorageContext(
            src_url=str(source),
            infos={"name": "env", "version": "v1"},
        )
    )

    assert result.state is True
    assert result.dest_url == "https://oss.example.com/aenv/env-v1"
    assert len(puts) == 2
    assert puts[0]["timeout"] == (3.0, 9.0)
    assert puts[1]["timeout"] == (3.0, 9.0)


def test_aenv_hub_storage_uses_process_session(monkeypatch):
    session = object()
    calls = []

    monkeypatch.setattr(
        storage_manager,
        "_get_remote_storage_session",
        lambda: calls.append("session") or session,
    )

    first = AEnvHubStorage()
    second = AEnvHubStorage()

    assert first.session is session
    assert second.session is session
    assert calls == ["session", "session"]
