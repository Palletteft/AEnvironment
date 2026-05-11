import socket

import pytest

from cli.utils import dns_cache


@pytest.fixture(autouse=True)
def reset_dns_cache(monkeypatch):
    dns_cache._reset_dns_cache_for_tests()
    monkeypatch.setenv("AENV_DNS_CACHE_TTL_SECONDS", "60")
    monkeypatch.setenv("AENV_DNS_CACHE_STALE_ON_ERROR", "1")
    yield
    dns_cache._reset_dns_cache_for_tests()


def test_dns_cache_reuses_getaddrinfo_result(monkeypatch):
    calls = []
    result = [
        (
            socket.AF_INET,
            socket.SOCK_STREAM,
            6,
            "",
            ("127.0.0.1", 443),
        )
    ]

    def fake_getaddrinfo(host, port, family=0, type=0, proto=0, flags=0):
        calls.append((host, port, family, type, proto, flags))
        return result

    monkeypatch.setattr(dns_cache, "_ORIGINAL_GETADDRINFO", fake_getaddrinfo)
    dns_cache.install_dns_cache()

    first = socket.getaddrinfo("example.com", 443)
    second = socket.getaddrinfo("example.com", 443)

    assert first == result
    assert second == result
    assert len(calls) == 1


def test_dns_cache_expires_by_ttl(monkeypatch):
    now = [100.0]
    calls = []

    def fake_monotonic():
        return now[0]

    def fake_getaddrinfo(host, port, family=0, type=0, proto=0, flags=0):
        calls.append(now[0])
        return [
            (
                socket.AF_INET,
                socket.SOCK_STREAM,
                6,
                "",
                ("127.0.0.1", 443),
            )
        ]

    monkeypatch.setenv("AENV_DNS_CACHE_TTL_SECONDS", "1")
    monkeypatch.setattr(dns_cache.time, "monotonic", fake_monotonic)
    monkeypatch.setattr(dns_cache, "_ORIGINAL_GETADDRINFO", fake_getaddrinfo)
    dns_cache.install_dns_cache()

    socket.getaddrinfo("example.com", 443)
    now[0] = 100.5
    socket.getaddrinfo("example.com", 443)
    now[0] = 101.1
    socket.getaddrinfo("example.com", 443)

    assert calls == [100.0, 101.1]


def test_dns_cache_can_return_stale_result_on_dns_error(monkeypatch):
    calls = 0
    result = [
        (
            socket.AF_INET,
            socket.SOCK_STREAM,
            6,
            "",
            ("127.0.0.1", 443),
        )
    ]

    def fake_getaddrinfo(host, port, family=0, type=0, proto=0, flags=0):
        nonlocal calls
        calls += 1
        if calls == 1:
            return result
        raise socket.gaierror("temporary DNS failure")

    now = [100.0]
    monkeypatch.setenv("AENV_DNS_CACHE_TTL_SECONDS", "1")
    monkeypatch.setattr(dns_cache.time, "monotonic", lambda: now[0])
    monkeypatch.setattr(dns_cache, "_ORIGINAL_GETADDRINFO", fake_getaddrinfo)
    dns_cache.install_dns_cache()

    assert socket.getaddrinfo("example.com", 443) == result
    now[0] = 102.0
    assert socket.getaddrinfo("example.com", 443) == result
    assert calls == 2
