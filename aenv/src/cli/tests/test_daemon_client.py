import inspect
import subprocess

import pytest

from aenv.daemon import client


def test_ensure_daemon_running_uses_longer_default_wait_timeout():
    signature = inspect.signature(client.ensure_daemon_running)

    assert signature.parameters["wait_timeout"].default == client.DEFAULT_WAIT_TIMEOUT
    assert client.DEFAULT_WAIT_TIMEOUT == 30.0


def test_ensure_daemon_running_reports_elapsed_timeout_and_log(monkeypatch, tmp_path):
    socket_path = tmp_path / "aenvd.sock"
    popen_calls = []

    def fake_popen(*args, **kwargs):
        popen_calls.append((args, kwargs))
        return subprocess.CompletedProcess(args=args, returncode=0)

    monkeypatch.setattr(client, "_can_connect", lambda path: False)
    monkeypatch.setattr(client.subprocess, "Popen", fake_popen)

    with pytest.raises(RuntimeError) as exc:
        client.ensure_daemon_running(socket_path=socket_path, wait_timeout=0.01)

    message = str(exc.value)
    assert "aenv daemon did not become ready" in message
    assert str(socket_path) in message
    assert "wait_timeout=0.0s" in message
    assert f"log={socket_path}.log" in message
    assert socket_path.with_name("aenvd.sock.log").exists()
    assert popen_calls
