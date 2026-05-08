import uuid
from unittest.mock import Mock, patch

import pytest
from click.testing import CliRunner

from cli.cli import cli
from cli.client.aenv_hub_client import AEnvHubClient
from cli.cmds.login import _build_login_url
from cli.utils.api_helpers import (
    get_data_url_raw,
    get_hub_base_url,
    get_system_url,
    get_system_url_raw,
    make_api_url,
)
from cli.utils.cli_config import CLIConfig
from cli.utils.runtime_env import set_runtime_env


LIVE_API = "https://compass.llm.shopee.io/aenv-api-service"
LIVE_DATA = "https://compass.llm.shopee.io/aenv-mcp-proxy"
LIVE_ENVHUB = "https://compass.llm.shopee.io/aenv-envhub"
TEST_API = "https://compass.llm.test.shopee.io/aenv-api-service"
TEST_DATA = "https://compass.llm.test.shopee.io/aenv-mcp-proxy"
TEST_ENVHUB = "https://compass.llm.test.shopee.io/aenv-envhub"


@pytest.fixture(autouse=True)
def reset_runtime_state():
    set_runtime_env(None)
    AEnvHubClient.reset_singleton()
    yield
    set_runtime_env(None)
    AEnvHubClient.reset_singleton()


def _mock_config_manager(
    system_url=None,
    data_url=None,
    hub_backend=LIVE_ENVHUB,
):
    manager = Mock()
    manager.get.side_effect = lambda key, default=None: {
        "system_url": system_url,
        "data_url": data_url,
    }.get(key, default)
    manager.get_hub_config.return_value = {
        "hub_backend": hub_backend,
        "api_key": "",
        "timeout": 30,
    }
    return manager


def test_cli_config_preserves_existing_hub_backend():
    fake_api_key = "api-" + uuid.uuid4().hex
    config = CLIConfig(
        hub_config={
            "hub_backend": "https://custom.example.com/aenv-envhub",
            "api_key": fake_api_key,
            "timeout": 45,
        }
    )

    assert config.hub_config["hub_backend"] == "https://custom.example.com/aenv-envhub"
    assert config.hub_config["api_key"] == fake_api_key
    assert config.hub_config["timeout"] == 45


def test_get_system_url_raw_defaults_to_live():
    mock_manager = _mock_config_manager()
    with patch.dict("os.environ", {}, clear=True), patch(
        "cli.utils.api_helpers.get_config_manager",
        return_value=mock_manager,
    ):
        assert get_system_url_raw() == LIVE_API


def test_get_system_url_ignores_legacy_test_root_config():
    mock_manager = _mock_config_manager(
        system_url="https://compass.llm.test.shopee.io",
        hub_backend="https://compass.llm.shopee.io/astrolabe/aenv-envhub/",
    )
    with patch.dict("os.environ", {}, clear=True), patch(
        "cli.utils.api_helpers.get_config_manager",
        return_value=mock_manager,
    ):
        assert get_system_url_raw() == LIVE_API
        assert get_system_url() == LIVE_API


def test_get_system_url_normalizes_compass_root_config():
    mock_manager = _mock_config_manager(system_url="https://compass.llm.shopee.io")
    with patch.dict("os.environ", {}, clear=True), patch(
        "cli.utils.api_helpers.get_config_manager",
        return_value=mock_manager,
    ):
        assert get_system_url_raw() == "https://compass.llm.shopee.io"
        assert get_system_url() == LIVE_API


def test_get_system_url_preserves_explicit_test_api_service_config():
    mock_manager = _mock_config_manager(system_url=TEST_API, hub_backend=TEST_ENVHUB)
    with patch.dict("os.environ", {}, clear=True), patch(
        "cli.utils.api_helpers.get_config_manager",
        return_value=mock_manager,
    ):
        assert get_system_url() == TEST_API


def test_runtime_env_override_takes_priority_for_system_url():
    mock_manager = _mock_config_manager()
    set_runtime_env("test")

    with patch.dict("os.environ", {"AENV_SYSTEM_URL": "http://127.0.0.1:9999"}, clear=True), patch(
        "cli.utils.api_helpers.get_config_manager",
        return_value=mock_manager,
    ):
        assert get_system_url_raw() == TEST_API


def test_get_data_url_raw_defaults_to_live():
    mock_manager = _mock_config_manager()
    with patch.dict("os.environ", {}, clear=True), patch(
        "cli.utils.api_helpers.get_config_manager",
        return_value=mock_manager,
    ):
        assert get_data_url_raw() == LIVE_DATA


def test_runtime_env_override_takes_priority_for_data_url():
    mock_manager = _mock_config_manager()
    set_runtime_env("test")

    with patch.dict("os.environ", {"AENV_DATA_URL": "https://custom.example.com/mcp"}, clear=True), patch(
        "cli.utils.api_helpers.get_config_manager",
        return_value=mock_manager,
    ):
        assert get_data_url_raw() == TEST_DATA


def test_get_data_url_raw_derives_from_explicit_system_url():
    mock_manager = _mock_config_manager()

    with patch.dict("os.environ", {}, clear=True), patch(
        "cli.utils.api_helpers.get_config_manager",
        return_value=mock_manager,
    ):
        assert (
            get_data_url_raw("https://compass.llm.shopee.io/astrolabe/aenv-api-service")
            == "https://compass.llm.shopee.io/astrolabe/aenv-mcp-proxy"
        )


def test_get_hub_base_url_uses_runtime_env_override():
    mock_manager = _mock_config_manager()
    set_runtime_env("test")

    with patch.dict("os.environ", {"HUB_BACKEND": "https://custom.example.com/aenv-envhub"}, clear=True), patch(
        "cli.utils.api_helpers.get_config_manager",
        return_value=mock_manager,
    ):
        assert get_hub_base_url() == TEST_ENVHUB


def test_get_hub_base_url_ignores_legacy_astrolabe_default():
    mock_manager = _mock_config_manager(
        hub_backend="https://compass.llm.shopee.io/astrolabe/aenv-envhub/"
    )
    with patch.dict("os.environ", {}, clear=True), patch(
        "cli.utils.api_helpers.get_config_manager",
        return_value=mock_manager,
    ):
        assert get_hub_base_url() == LIVE_ENVHUB


def test_login_url_uses_runtime_env():
    mock_manager = _mock_config_manager()
    set_runtime_env("test")
    oauth_state = "state-" + uuid.uuid4().hex

    with patch.dict("os.environ", {}, clear=True), patch(
        "cli.utils.api_helpers.get_config_manager",
        return_value=mock_manager,
    ):
        login_url = _build_login_url(17890, oauth_state)

    assert "https://compass.llm.test.shopee.io/auth/login" in login_url
    assert "https%3A%2F%2Fcompass.llm.test.shopee.io%2Faenv-envhub%2Fauth%2Fcli-callback" in login_url


def test_hub_client_singleton_refreshes_when_runtime_env_changes():
    mock_manager = _mock_config_manager()

    with patch.dict("os.environ", {}, clear=True), patch(
        "cli.utils.api_helpers.get_config_manager",
        return_value=mock_manager,
    ), patch(
        "cli.client.aenv_hub_client.get_config_manager",
        return_value=mock_manager,
    ), patch(
        "cli.client.aenv_hub_client.load_cli_token",
        return_value=None,
    ), patch(
        "cli.client.aenv_hub_client.load_cookie",
        return_value=None,
    ):
        set_runtime_env("test")
        client_test = AEnvHubClient.load_client()

        set_runtime_env("live")
        client_live = AEnvHubClient.load_client()

    assert client_test.base_url == TEST_ENVHUB + "/"
    assert client_live.base_url == LIVE_ENVHUB + "/"
    assert client_live is not client_test


def test_make_api_url_returns_data_plane_base_for_8081():
    assert (
        make_api_url("https://compass.llm.shopee.io/astrolabe/aenv-api-service", port=8081)
        == "https://compass.llm.shopee.io/astrolabe/aenv-mcp-proxy"
    )


def test_cli_root_env_option_propagates_to_hub_client():
    runner = CliRunner()
    mock_manager = _mock_config_manager()

    with patch.dict("os.environ", {}, clear=True), patch(
        "cli.utils.api_helpers.get_config_manager",
        return_value=mock_manager,
    ), patch(
        "cli.client.aenv_hub_client.get_config_manager",
        return_value=mock_manager,
    ), patch(
        "cli.client.aenv_hub_client.load_cli_token",
        return_value=None,
    ), patch(
        "cli.client.aenv_hub_client.load_cookie",
        return_value=None,
    ), patch.object(
        AEnvHubClient,
        "list_environments",
        return_value=[{"name": "demo"}],
    ):
        result = runner.invoke(cli, ["--env", "test", "list", "--format", "json"])

    assert result.exit_code == 0
    assert AEnvHubClient.get_instance().base_url == TEST_ENVHUB + "/"
