from dataclasses import dataclass
from typing import Optional
from urllib.parse import urlparse, urlunparse


_SUPPORTED_ENVIRONMENTS = ("live", "test")
_KNOWN_SERVICE_SEGMENTS = {"aenv-api-service", "aenv-mcp-proxy"}
_KNOWN_DATA_PLANE_SUFFIXES = (
    "/functions/list",
    "/functions",
    "/task/reward",
    "/health",
    "/mcp",
)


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
        api_service="https://compass.llm.shopee.io/astrolabe/aenv-api-service",
        mcp_proxy="https://compass.llm.test.shopee.io/aenv-mcp-proxy",
        envhub="https://compass.llm.shopee.io/astrolabe/aenv-envhub",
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


def build_runtime_urls_from_overrides(
    control_url: Optional[str] = None,
    data_url: Optional[str] = None,
    *,
    default_env: str = "live",
) -> AEnvRuntimeURLs:
    endpoints = get_aenv_endpoints(default_env)

    if control_url:
        derived_runtime_urls = build_runtime_urls_from_base_url(control_url)
        control_base = derived_runtime_urls.control_url
        data_base = _data_plane_base_url_from_runtime_urls(derived_runtime_urls)
    else:
        control_base = endpoints.api_service
        data_base = endpoints.mcp_proxy

    if data_url:
        data_base = normalize_data_plane_base_url(data_url)

    return _runtime_urls_from_service_bases(
        api_service=control_base,
        mcp_proxy=data_base,
    )


def build_runtime_urls_from_base_url(aenv_url: str) -> AEnvRuntimeURLs:
    explicit = (aenv_url or "").strip()
    if not explicit:
        raise ValueError("aenv_url must not be empty")

    matched_endpoints = _endpoints_for_known_api_service_url(explicit)
    if matched_endpoints is not None:
        return _runtime_urls_from_service_bases(
            api_service=matched_endpoints.api_service,
            mcp_proxy=matched_endpoints.mcp_proxy,
        )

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


def normalize_data_plane_base_url(aenv_data_url: str) -> str:
    explicit = (aenv_data_url or "").strip()
    if not explicit:
        raise ValueError("aenv_data_url must not be empty")

    normalized = explicit
    if "://" not in normalized:
        if any(
            token in normalized
            for token in (
                "/aenv-api-service",
                "/aenv-mcp-proxy",
                "/mcp",
                "/functions",
                "/task/reward",
                "/health",
            )
        ):
            normalized = f"https://{normalized}"
        else:
            normalized = f"http://{normalized}"

    parsed = urlparse(normalized)
    path = parsed.path.rstrip("/")
    for suffix in _KNOWN_DATA_PLANE_SUFFIXES:
        if path.endswith(suffix):
            path = path[: -len(suffix)]
            break

    updated = parsed._replace(
        path=path,
        params="",
        query="",
        fragment="",
    )
    return urlunparse(updated).rstrip("/")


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


def _data_plane_base_url_from_runtime_urls(runtime_urls: AEnvRuntimeURLs) -> str:
    return runtime_urls.data_url.rsplit("/mcp", 1)[0]


def _endpoints_for_known_api_service_url(aenv_url: str) -> Optional[AEnvEndpoints]:
    normalized = aenv_url.rstrip("/")
    for endpoints in _ENDPOINTS_BY_ENV.values():
        if normalized == endpoints.api_service.rstrip("/"):
            return endpoints
    return None
