from dataclasses import dataclass
from typing import Optional
from urllib.parse import urlparse, urlunparse


_SUPPORTED_ENVIRONMENTS = ("live", "test")
_KNOWN_SERVICE_SEGMENTS = {"aenv-api-service", "aenv-mcp-proxy"}


@dataclass(frozen=True)
class AEnvEndpoints:
    api_service: str
    mcp_proxy: str
    envhub: str
    compass: str


@dataclass(frozen=True)
class AEnvRuntimeURLs:
    control_url: str
    data_url: str
    health_url: str
    reward_url: str
    functions_base_url: str


_ENDPOINTS_BY_ENV = {
    "live": AEnvEndpoints(
        api_service="https://compass.llm.shopee.io/aenv-api-service",
        mcp_proxy="https://compass.llm.shopee.io/aenv-mcp-proxy",
        envhub="https://compass.llm.shopee.io/aenv-envhub",
        compass="https://compass.llm.shopee.io",
    ),
    "test": AEnvEndpoints(
        api_service="https://compass.llm.test.shopee.io/aenv-api-service",
        mcp_proxy="https://compass.llm.test.shopee.io/aenv-mcp-proxy",
        envhub="https://compass.llm.test.shopee.io/aenv-envhub",
        compass="https://compass.llm.test.shopee.io",
    ),
}


def normalize_aenv_env(env: Optional[str]) -> Optional[str]:
    if env is None:
        return None
    normalized = env.strip().lower()
    if normalized not in _SUPPORTED_ENVIRONMENTS:
        raise ValueError(
            f"Unsupported aenv environment: {env}. Expected one of: {', '.join(_SUPPORTED_ENVIRONMENTS)}"
        )
    return normalized


def get_aenv_endpoints(env: str) -> AEnvEndpoints:
    normalized = normalize_aenv_env(env)
    return _ENDPOINTS_BY_ENV[normalized]


def resolve_aenv_env(explicit_env: Optional[str], default_env: str = "live") -> str:
    normalized = normalize_aenv_env(explicit_env)
    if normalized:
        return normalized
    return normalize_aenv_env(default_env)


def build_runtime_urls_for_env(env: str) -> AEnvRuntimeURLs:
    endpoints = get_aenv_endpoints(env)
    return _runtime_urls_from_service_bases(
        api_service=endpoints.api_service,
        mcp_proxy=endpoints.mcp_proxy,
    )


def build_runtime_urls_from_base_url(aenv_url: str) -> AEnvRuntimeURLs:
    explicit = (aenv_url or "").strip()
    if not explicit:
        raise ValueError("aenv_url must not be empty")

    remote_root = _remote_service_root(explicit)
    if remote_root is not None:
        api_service = _compose_service_url(remote_root, "aenv-api-service")
        mcp_proxy = _compose_service_url(remote_root, "aenv-mcp-proxy")
        return _runtime_urls_from_service_bases(
            api_service=api_service,
            mcp_proxy=mcp_proxy,
        )

    return AEnvRuntimeURLs(
        control_url=_make_local_port_url(explicit, "8080"),
        data_url=_make_local_port_url(explicit, "8081", "/mcp"),
        health_url=_make_local_port_url(explicit, "8081", "/health"),
        reward_url=_make_local_port_url(explicit, "8081", "/task/reward"),
        functions_base_url=_make_local_port_url(explicit, "8081", "/functions"),
    )


def _runtime_urls_from_service_bases(api_service: str, mcp_proxy: str) -> AEnvRuntimeURLs:
    mcp_proxy = mcp_proxy.rstrip("/")
    return AEnvRuntimeURLs(
        control_url=api_service.rstrip("/"),
        data_url=f"{mcp_proxy}/mcp",
        health_url=f"{mcp_proxy}/health",
        reward_url=f"{mcp_proxy}/task/reward",
        functions_base_url=f"{mcp_proxy}/functions",
    )


def _make_local_port_url(aenv_url: str, port: str, path: str = "") -> str:
    if "://" not in aenv_url:
        aenv_url = f"http://{aenv_url}"

    parsed = urlparse(aenv_url)
    host = parsed.hostname or "127.0.0.1"
    updated = parsed._replace(
        scheme="http",
        netloc=f"{host}:{port}",
        path=path,
        params="",
        query="",
        fragment="",
    )
    return urlunparse(updated).rstrip("/")


def _remote_service_root(aenv_url: str) -> Optional[tuple[str, str, str]]:
    normalized = aenv_url
    if "://" not in normalized:
        normalized = f"https://{normalized}"

    parsed = urlparse(normalized)
    path = parsed.path.rstrip("/")
    segments = [segment for segment in path.split("/") if segment]
    if not segments or segments[-1] not in _KNOWN_SERVICE_SEGMENTS:
        return None

    prefix_segments = segments[:-1]
    prefix = f"/{'/'.join(prefix_segments)}" if prefix_segments else ""
    return parsed.scheme, parsed.netloc, prefix


def _compose_service_url(root: tuple[str, str, str], service_segment: str) -> str:
    scheme, netloc, prefix = root
    if prefix:
        path = f"{prefix}/{service_segment}"
    else:
        path = f"/{service_segment}"
    return urlunparse((scheme, netloc, path, "", "", ""))
