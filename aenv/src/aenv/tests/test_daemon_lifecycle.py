import asyncio
import os
from pathlib import Path

import pytest

from aenv.daemon.server import AEnvDaemonServer


@pytest.mark.asyncio
async def test_daemon_exits_after_idle_timeout(monkeypatch):
    socket_path = Path.cwd() / f".aenvd-test-{os.getpid()}.sock"

    class FakeServer:
        def close(self):
            pass

        async def wait_closed(self):
            pass

        async def __aenter__(self):
            return self

        async def __aexit__(self, exc_type, exc, tb):
            return False

    async def fake_start_unix_server(handler, path):
        Path(path).touch()
        return FakeServer()

    monkeypatch.setattr(asyncio, "start_unix_server", fake_start_unix_server)
    server = AEnvDaemonServer(socket_path=socket_path, idle_timeout=0.05)

    task = asyncio.create_task(server.serve())
    try:
        await asyncio.wait_for(server.wait_started(), timeout=1)
        assert socket_path.exists()

        await asyncio.wait_for(task, timeout=1)
        assert task.done()
        assert not socket_path.exists()
    finally:
        await server.stop()
