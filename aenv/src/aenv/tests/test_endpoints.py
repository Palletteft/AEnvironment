from aenv.core.endpoints import build_runtime_urls_for_env, build_runtime_urls_from_base_url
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


def test_build_runtime_urls_from_local_host():
    runtime_urls = build_runtime_urls_from_base_url("127.0.0.1")

    assert runtime_urls.control_url == "http://127.0.0.1:8080"
    assert runtime_urls.data_url == "http://127.0.0.1:8081/mcp"
    assert runtime_urls.functions_base_url == "http://127.0.0.1:8081/functions"


def test_environment_defaults_to_live_urls(monkeypatch):
    monkeypatch.delenv("AENV_SYSTEM_URL", raising=False)
    monkeypatch.delenv("DUMMY_INSTANCE_IP", raising=False)

    env = Environment("demo@1.0.0")

    assert env.aenv_control_url == "https://compass.llm.shopee.io/aenv-api-service"
    assert env.aenv_data_url == "https://compass.llm.shopee.io/aenv-mcp-proxy/mcp"


def test_environment_named_env_overrides_system_url_env_var(monkeypatch):
    monkeypatch.setenv("AENV_SYSTEM_URL", "http://127.0.0.1:9999")
    monkeypatch.delenv("DUMMY_INSTANCE_IP", raising=False)

    env = Environment("demo@1.0.0", env="test")

    assert env.aenv_control_url == "https://compass.llm.test.shopee.io/aenv-api-service"
    assert env.aenv_data_url == "https://compass.llm.test.shopee.io/aenv-mcp-proxy/mcp"


def test_environment_explicit_aenv_url_overrides_named_env(monkeypatch):
    monkeypatch.delenv("AENV_SYSTEM_URL", raising=False)
    monkeypatch.delenv("DUMMY_INSTANCE_IP", raising=False)

    env = Environment(
        "demo@1.0.0",
        env="test",
        aenv_url="https://proxy.example.com/aenv-api-service",
    )

    assert env.aenv_control_url == "https://proxy.example.com/aenv-api-service"
    assert env.aenv_data_url == "https://proxy.example.com/aenv-mcp-proxy/mcp"
