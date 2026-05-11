import fcntl
import json
import os
import socket
import subprocess
import sys
import time
from pathlib import Path
from typing import Any, Callable, Dict, Optional

from aenv.build.core import BuildRequest

DEFAULT_IDLE_TIMEOUT = 60.0


def default_socket_path() -> Path:
    return Path(
        os.environ.get("AENV_DAEMON_SOCKET", "~/.aenv/run/aenvd.sock")
    ).expanduser()


def ensure_daemon_running(
    *,
    socket_path: Optional[Path] = None,
    idle_timeout: float = DEFAULT_IDLE_TIMEOUT,
    wait_timeout: float = 5.0,
) -> Path:
    socket_path = socket_path or default_socket_path()
    if _can_connect(socket_path):
        return socket_path

    socket_path.parent.mkdir(parents=True, exist_ok=True)
    lock_path = socket_path.with_name(f"{socket_path.name}.lock")
    with lock_path.open("a+") as lock_file:
        fcntl.flock(lock_file.fileno(), fcntl.LOCK_EX)
        try:
            if _can_connect(socket_path):
                return socket_path

            env = os.environ.copy()
            env["AENV_DAEMON_SOCKET"] = str(socket_path)
            env["AENV_DAEMON_IDLE_TIMEOUT"] = str(idle_timeout)
            env["AENV_DAEMON_CHILD"] = "1"
            subprocess.Popen(
                [sys.executable, "-m", "aenv.daemon.entry"],
                stdin=subprocess.DEVNULL,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
                env=env,
                start_new_session=True,
            )

            deadline = time.time() + wait_timeout
            while time.time() < deadline:
                if _can_connect(socket_path):
                    return socket_path
                time.sleep(0.05)
        finally:
            fcntl.flock(lock_file.fileno(), fcntl.LOCK_UN)
    raise RuntimeError(f"aenv daemon did not become ready at {socket_path}")


def forward_build_to_daemon(
    request: BuildRequest,
    console: Any = None,
    *,
    socket_path: Optional[Path] = None,
    idle_timeout: float = DEFAULT_IDLE_TIMEOUT,
) -> Dict[str, Any]:
    socket_path = ensure_daemon_running(
        socket_path=socket_path, idle_timeout=idle_timeout
    )
    message = {"method": "build", "params": request.to_dict()}
    result: Optional[Dict[str, Any]] = None
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as sock:
        sock.connect(str(socket_path))
        sock.sendall((json.dumps(message) + "\n").encode("utf-8"))
        file = sock.makefile("r", encoding="utf-8")
        for line in file:
            if not line.strip():
                continue
            event = json.loads(line)
            event_type = event.get("event")
            if event_type == "log" and console is not None:
                console.print(event.get("data", ""))
            elif event_type == "result":
                result = event.get("data") or {}
                break
            elif event_type == "error":
                raise RuntimeError(event.get("data") or "daemon build failed")
    if result is None:
        raise RuntimeError("daemon closed connection without a build result")
    if not result.get("success", False):
        raise RuntimeError(result.get("error") or "daemon build failed")
    return result


def _can_connect(socket_path: Path) -> bool:
    if not socket_path.exists():
        return False
    try:
        with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as sock:
            sock.settimeout(0.2)
            sock.connect(str(socket_path))
        return True
    except OSError:
        return False
