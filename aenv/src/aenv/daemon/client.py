import fcntl
import json
import os
import socket
import subprocess
import sys
import time
from pathlib import Path
from typing import Any, Dict, Optional

from aenv.build.core import BuildRequest

DEFAULT_IDLE_TIMEOUT = 60.0
DEFAULT_WAIT_TIMEOUT = 30.0


def default_socket_path() -> Path:
    return Path(
        os.environ.get("AENV_DAEMON_SOCKET", "~/.aenv/run/aenvd.sock")
    ).expanduser()


def ensure_daemon_running(
    *,
    socket_path: Optional[Path] = None,
    idle_timeout: float = DEFAULT_IDLE_TIMEOUT,
    wait_timeout: float = DEFAULT_WAIT_TIMEOUT,
) -> Path:
    socket_path = socket_path or default_socket_path()
    start_time = time.monotonic()
    if _can_connect(socket_path):
        return socket_path

    socket_path.parent.mkdir(parents=True, exist_ok=True)
    lock_path = socket_path.with_name(f"{socket_path.name}.lock")
    log_path = socket_path.with_name(f"{socket_path.name}.log")
    deadline = time.monotonic() + wait_timeout
    with lock_path.open("a+") as lock_file:
        fcntl.flock(lock_file.fileno(), fcntl.LOCK_EX)
        try:
            if _can_connect(socket_path):
                return socket_path

            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise RuntimeError(
                    _daemon_not_ready_message(
                        socket_path, log_path, start_time, wait_timeout
                    )
                )

            env = os.environ.copy()
            env["AENV_DAEMON_SOCKET"] = str(socket_path)
            env["AENV_DAEMON_IDLE_TIMEOUT"] = str(idle_timeout)
            env["AENV_DAEMON_CHILD"] = "1"
            with log_path.open("ab") as log_file:
                subprocess.Popen(
                    [sys.executable, "-m", "aenv.daemon.entry"],
                    stdin=subprocess.DEVNULL,
                    stdout=log_file,
                    stderr=subprocess.STDOUT,
                    env=env,
                    start_new_session=True,
                )

            while time.monotonic() < deadline:
                if _can_connect(socket_path):
                    return socket_path
                time.sleep(0.05)
        finally:
            fcntl.flock(lock_file.fileno(), fcntl.LOCK_UN)
    raise RuntimeError(
        _daemon_not_ready_message(socket_path, log_path, start_time, wait_timeout)
    )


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


def _daemon_not_ready_message(
    socket_path: Path, log_path: Path, start_time: float, wait_timeout: float
) -> str:
    elapsed = time.monotonic() - start_time
    return (
        f"aenv daemon did not become ready at {socket_path} "
        f"after {elapsed:.1f}s (wait_timeout={wait_timeout:.1f}s, "
        f"log={log_path})"
    )
