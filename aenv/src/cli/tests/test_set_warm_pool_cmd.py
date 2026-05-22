from unittest.mock import Mock, patch

from click.testing import CliRunner

from cli.cli import cli
from cli.cmds.set_warm_pool import set_warm_pool


def test_set_warm_pool_updates_env_version():
    runner = CliRunner()
    mock_client = Mock()
    mock_client.update_environment_warm_pool_size.return_value = {
        "name": "demo",
        "version": "1.0.0",
        "deployConfig": {"warm_pool_size": 3},
    }

    with patch(
        "cli.cmds.set_warm_pool.AEnvHubClient.load_client",
        return_value=mock_client,
    ), patch(
        "cli.cmds.set_warm_pool.get_system_url_raw",
        return_value="http://localhost",
    ):
        result = runner.invoke(set_warm_pool, ["demo@1.0.0", "3"])

    assert result.exit_code == 0
    assert "Environment warm pool size updated" in result.output
    mock_client.update_environment_warm_pool_size.assert_called_once_with(
        name="demo",
        version="1.0.0",
        warm_pool_size=3,
    )


def test_cli_set_warm_pool_updates_env_version():
    runner = CliRunner()
    mock_client = Mock()
    mock_client.update_environment_warm_pool_size.return_value = {
        "name": "demo",
        "version": "1.0.0",
        "deployConfig": {"warm_pool_size": 3},
    }

    with patch(
        "cli.cmds.set_warm_pool.AEnvHubClient.load_client",
        return_value=mock_client,
    ), patch(
        "cli.cmds.set_warm_pool.get_system_url_raw",
        return_value="http://localhost",
    ):
        result = runner.invoke(cli, ["set-warm-pool", "demo@1.0.0", "3"])

    assert result.exit_code == 0
    assert "Environment warm pool size updated" in result.output
    mock_client.update_environment_warm_pool_size.assert_called_once_with(
        name="demo",
        version="1.0.0",
        warm_pool_size=3,
    )


def test_set_warm_pool_rejects_env_without_version():
    runner = CliRunner()

    result = runner.invoke(set_warm_pool, ["demo", "3"])

    assert result.exit_code != 0
    assert "NAME@VERSION" in result.output


def test_set_warm_pool_rejects_negative_size():
    runner = CliRunner()

    result = runner.invoke(set_warm_pool, ["demo@1.0.0", "-1"])

    assert result.exit_code != 0
    assert "warm_pool_size must be >= 0" in result.output
