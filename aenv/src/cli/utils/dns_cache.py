# Copyright 2025.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

"""Small per-process DNS cache for CLI HTTP calls."""

import os
import socket
import threading
import time
from typing import Dict, Tuple

_ORIGINAL_GETADDRINFO = socket.getaddrinfo
_CACHE: Dict[tuple, Tuple[float, object]] = {}
_LOCK = threading.Lock()
_INSTALLED = False


def _env_float(name: str, default: float) -> float:
    try:
        return max(0.0, float(os.getenv(name, default)))
    except (TypeError, ValueError):
        return default


def _env_bool(name: str, default: bool) -> bool:
    value = os.getenv(name)
    if value is None:
        return default
    return value.lower() not in {"0", "false", "no", "off"}


def install_dns_cache() -> None:
    """Install a process-local getaddrinfo cache.

    Set AENV_DNS_CACHE_TTL_SECONDS=0 to disable it.
    When AENV_DNS_CACHE_STALE_ON_ERROR is enabled, stale successful results are
    reused if a later DNS lookup fails.
    """

    global _INSTALLED

    ttl_seconds = _env_float("AENV_DNS_CACHE_TTL_SECONDS", 300.0)
    if ttl_seconds <= 0:
        return

    stale_on_error = _env_bool("AENV_DNS_CACHE_STALE_ON_ERROR", True)

    with _LOCK:
        if _INSTALLED:
            return
        _INSTALLED = True

    def cached_getaddrinfo(host, port, family=0, type=0, proto=0, flags=0):
        key = (host, port, family, type, proto, flags)
        now = time.monotonic()

        with _LOCK:
            cached = _CACHE.get(key)
            if cached is not None:
                expires_at, value = cached
                if expires_at > now:
                    return value

        try:
            value = _ORIGINAL_GETADDRINFO(host, port, family, type, proto, flags)
        except socket.gaierror:
            if stale_on_error and cached is not None:
                return cached[1]
            raise

        with _LOCK:
            _CACHE[key] = (now + ttl_seconds, value)
        return value

    socket.getaddrinfo = cached_getaddrinfo


def clear_dns_cache() -> None:
    """Clear cached DNS entries without uninstalling the cache wrapper."""

    with _LOCK:
        _CACHE.clear()


def _reset_dns_cache_for_tests() -> None:
    """Restore socket.getaddrinfo and clear module state for isolated tests."""

    global _INSTALLED
    with _LOCK:
        socket.getaddrinfo = _ORIGINAL_GETADDRINFO
        _CACHE.clear()
        _INSTALLED = False
