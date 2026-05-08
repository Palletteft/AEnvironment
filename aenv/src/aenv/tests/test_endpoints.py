import aenv.core.endpoints as endpoints_module
from aenv.core.endpoints import (
    AEnvEndpoints,
    build_runtime_urls_for_env,
    build_runtime_urls_from_base_url,
    build_runtime_urls_from_overrides,
)
from aenv.core.environment import Environment


def test_build_runtime_urls_for_live_env():
    runtime_urls = build_runtime_urls_for_env("live")

    assert runtime_urls.control_url == "https://compass.llm.shopee.io/aenv-api-service"
    assert runtime_urls.data_url == "https://compass.llm.shopee.io/aenv-mcp-proxy/mcp"
    assert runtime_urls.health_url == "https://compass.llm.shopee.io/aenv-mcp-proxy/health"
    assert runtime_urls.reward_url == "https://compass.llm.shopee.io/aenv-mcp-proxy/task/reward"
    assert runtime_urls.functions_base_url == "https://compass.llm.shopee.io/aenv-mcp-proxy/functions"


def test_build_runtime_urls_from_remote_api_service_url():
    runtime_urls = build_runtime_urls_from_base_url(
        "https://compass.llm.test.shopee.io/aenv-api-service/"
    )

    assert runtime_urls.control_url == "https://compass.llm.test.shopee.io/aenv-api-service"
    assert runtime_urls.data_url == "https://compass.llm.test.shopee.io/aenv-mcp-proxy/mcp"
    assert runtime_urls.health_url == "https://compass.llm.test.shopee.io/aenv-mcp-proxy/health"


def test_build_runtime_urls_from_live_api_service_url():
    runtime_urls = build_runtime_urls_from_base_url(
        "https://compass.llm.shopee.io/astrolabe/aenv-api-service/"
    )

    assert runtime_urls.control_url == "https://compass.llm.shopee.io/astrolabe/aenv-api-service"
    assert runtime_urls.data_url == "https://compass.llm.shopee.io/astrolabe/aenv-mcp-proxy/mcp"
    assert runtime_urls.health_url == "https://compass.llm.shopee.io/astrolabe/aenv-mcp-proxy/health"


def test_build_runtime_urls_from_compass_root_url():
    runtime_urls = build_runtime_urls_from_base_url("https://compass.llm.shopee.io")

    assert runtime_urls.control_url == "https://compass.llm.shopee.io/aenv-api-service"
    assert runtime_urls.data_url == "https://compass.llm.shopee.io/aenv-mcp-proxy/mcp"


def test_build_runtime_urls_from_compass_prefixed_root_url():
    runtime_urls = build_runtime_urls_from_base_url("https://compass.llm.shopee.io/astrolabe")

    assert runtime_urls.control_url == "https://compass.llm.shopee.io/astrolabe/aenv-api-service"
    assert runtime_urls.data_url == "https://compass.llm.shopee.io/astrolabe/aenv-mcp-proxy/mcp"


def test_build_runtime_urls_from_local_host():
    runtime_urls = build_runtime_urls_from_base_url("127.0.0.1")

    assert runtime_urls.control_url == "http://127.0.0.1:8080"
    assert runtime_urls.data_url == "http://127.0.0.1:8081/mcp"
    assert runtime_urls.functions_base_url == "http://127.0.0.1:8081/functions"


def test_build_runtime_urls_from_overrides_keeps_control_and_data_separate():
    runtime_urls = build_runtime_urls_from_overrides(
        control_url="https://compass.llm.shopee.io/astrolabe/aenv-api-service",
        data_url="https://mcp.example.com/custom/aenv-mcp-proxy/mcp",
        default_env="test",
    )

    assert runtime_urls.control_url == "https://compass.llm.shopee.io/astrolabe/aenv-api-service"
    assert runtime_urls.data_url == "https://mcp.example.com/custom/aenv-mcp-proxy/mcp"
    assert runtime_urls.functions_base_url == "https://mcp.example.com/custom/aenv-mcp-proxy/functions"


def test_environment_defaults_to_live_urls(monkeypatch):
    monkeypatch.delenv("AENV_SYSTEM_URL", raising=False)
    monkeypatch.delenv("AENV_DATA_URL", raising=False)
    monkeypatch.delenv("DUMMY_INSTANCE_IP", raising=False)

    env = Environment("demo@1.0.0")

    assert env.aenv_control_url == "https://compass.llm.shopee.io/aenv-api-service"
    assert env.aenv_data_url == "https://compass.llm.shopee.io/aenv-mcp-proxy/mcp"


def test_environment_named_env_overrides_system_url_env_var(monkeypatch):
    monkeypatch.setenv("AENV_SYSTEM_URL", "http://127.0.0.1:9999")
    monkeypatch.setenv("AENV_DATA_URL", "http://127.0.0.1:9998/mcp")
    monkeypatch.delenv("DUMMY_INSTANCE_IP", raising=False)

    env = Environment("demo@1.0.0", env="test")

    assert env.aenv_control_url == "https://compass.llm.test.shopee.io/aenv-api-service"
    assert env.aenv_data_url == "https://compass.llm.test.shopee.io/aenv-mcp-proxy/mcp"


def test_environment_explicit_aenv_url_overrides_named_env(monkeypatch):
    monkeypatch.delenv("AENV_SYSTEM_URL", raising=False)
    monkeypatch.delenv("AENV_DATA_URL", raising=False)
    monkeypatch.delenv("DUMMY_INSTANCE_IP", raising=False)

    env = Environment(
        "demo@1.0.0",
        env="test",
        aenv_url="https://proxy.example.com/aenv-api-service",
    )

    assert env.aenv_control_url == "https://proxy.example.com/aenv-api-service"
    assert env.aenv_data_url == "https://proxy.example.com/aenv-mcp-proxy/mcp"


def test_environment_explicit_data_url_overrides_named_env(monkeypatch):
    monkeypatch.delenv("AENV_SYSTEM_URL", raising=False)
    monkeypatch.delenv("AENV_DATA_URL", raising=False)
    monkeypatch.delenv("DUMMY_INSTANCE_IP", raising=False)

    env = Environment(
        "demo@1.0.0",
        env="test",
        aenv_data_url="https://mcp.example.com/custom/aenv-mcp-proxy/mcp",
    )

    assert env.aenv_control_url == "https://compass.llm.test.shopee.io/aenv-api-service"
    assert env.aenv_data_url == "https://mcp.example.com/custom/aenv-mcp-proxy/mcp"


def test_environment_uses_separate_system_and_data_env_vars(monkeypatch):
    monkeypatch.setenv("AENV_SYSTEM_URL", "https://proxy.example.com/aenv-api-service")
    monkeypatch.setenv("AENV_DATA_URL", "https://mcp.example.com/custom/aenv-mcp-proxy/mcp")
    monkeypatch.delenv("DUMMY_INSTANCE_IP", raising=False)

    env = Environment("demo@1.0.0")

    assert env.aenv_control_url == "https://proxy.example.com/aenv-api-service"
    assert env.aenv_data_url == "https://mcp.example.com/custom/aenv-mcp-proxy/mcp"


def test_environment_derives_live_data_url_from_control_url_when_preset_is_misconfigured(
    monkeypatch,
):
    monkeypatch.delenv("AENV_SYSTEM_URL", raising=False)
    monkeypatch.delenv("AENV_DATA_URL", raising=False)
    monkeypatch.delenv("DUMMY_INSTANCE_IP", raising=False)
    monkeypatch.setitem(
        endpoints_module._ENDPOINTS_BY_ENV,
        "live",
        AEnvEndpoints(
            api_service="https://compass.llm.shopee.io/astrolabe/aenv-api-service",
            mcp_proxy="https://compass.llm.test.shopee.io/aenv-mcp-proxy",
            envhub="https://compass.llm.shopee.io/astrolabe/aenv-envhub",
            compass="https://compass.llm.shopee.io",
        ),
    )

    env = Environment("demo@1.0.0")

    assert env.aenv_control_url == "https://compass.llm.shopee.io/astrolabe/aenv-api-service"
    assert env.aenv_data_url == "https://compass.llm.shopee.io/astrolabe/aenv-mcp-proxy/mcp"
