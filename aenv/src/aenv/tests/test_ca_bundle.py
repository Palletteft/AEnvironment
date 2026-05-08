import os
from dataclasses import dataclass

from aenv.core import ca_bundle


@dataclass
class VerifyPaths:
    cafile: str | None = None
    openssl_cafile: str | None = None


def test_ensure_default_ca_bundle_uses_system_bundle_when_default_missing(monkeypatch):
    monkeypatch.delenv("SSL_CERT_FILE", raising=False)
    monkeypatch.delenv("REQUESTS_CA_BUNDLE", raising=False)
    monkeypatch.setattr(
        ca_bundle.ssl,
        "get_default_verify_paths",
        lambda: VerifyPaths(cafile="/missing/cert.pem"),
    )
    monkeypatch.setattr(
        ca_bundle.os.path,
        "exists",
        lambda path: path == "/etc/ssl/cert.pem",
    )

    selected = ca_bundle.ensure_default_ca_bundle()

    assert selected == "/etc/ssl/cert.pem"
    assert os.environ["SSL_CERT_FILE"] == "/etc/ssl/cert.pem"
    assert os.environ["REQUESTS_CA_BUNDLE"] == "/etc/ssl/cert.pem"


def test_ensure_default_ca_bundle_respects_user_configured_bundle(monkeypatch):
    monkeypatch.setenv("SSL_CERT_FILE", "/custom/cert.pem")
    monkeypatch.delenv("REQUESTS_CA_BUNDLE", raising=False)
    monkeypatch.setattr(
        ca_bundle.ssl,
        "get_default_verify_paths",
        lambda: VerifyPaths(cafile="/missing/cert.pem"),
    )
    monkeypatch.setattr(ca_bundle.os.path, "exists", lambda path: True)

    selected = ca_bundle.ensure_default_ca_bundle()

    assert selected is None
    assert os.environ["SSL_CERT_FILE"] == "/custom/cert.pem"
    assert "REQUESTS_CA_BUNDLE" not in os.environ


def test_ensure_default_ca_bundle_keeps_existing_python_default(monkeypatch):
    monkeypatch.delenv("SSL_CERT_FILE", raising=False)
    monkeypatch.delenv("REQUESTS_CA_BUNDLE", raising=False)
    monkeypatch.setattr(
        ca_bundle.ssl,
        "get_default_verify_paths",
        lambda: VerifyPaths(cafile="/python/cert.pem"),
    )
    monkeypatch.setattr(ca_bundle.os.path, "exists", lambda path: True)

    selected = ca_bundle.ensure_default_ca_bundle()

    assert selected is None
    assert "SSL_CERT_FILE" not in os.environ
    assert "REQUESTS_CA_BUNDLE" not in os.environ
