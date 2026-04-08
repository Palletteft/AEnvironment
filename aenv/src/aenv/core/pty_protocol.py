"""
PTY abstraction layer for aenv SDK.

Defines the PtyBackend and PtyHandle protocols that decouple shell session
management from any specific sandbox SDK implementation.
"""

from dataclasses import dataclass
from typing import Callable, Optional, Protocol, runtime_checkable


@dataclass
class PtySize:
    rows: int
    cols: int


@runtime_checkable
class PtyHandle(Protocol):
    @property
    def pid(self) -> int: ...

    @property
    def exit_code(self) -> Optional[int]: ...

    async def disconnect(self) -> None: ...


@runtime_checkable
class PtyBackend(Protocol):
    async def create_pty(
        self,
        size: PtySize,
        on_data: Callable[[bytes], None],
        *,
        user: str = "",
        cwd: str = "",
        envs: Optional[dict[str, str]] = None,
    ) -> PtyHandle: ...

    async def connect_pty(
        self,
        pid: int,
        on_data: Callable[[bytes], None],
    ) -> PtyHandle: ...

    async def send_pty_input(self, pid: int, data: bytes) -> None: ...

    async def resize_pty(self, pid: int, size: PtySize) -> None: ...

    async def kill_pty(self, pid: int) -> bool: ...
