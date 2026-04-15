from unittest.mock import AsyncMock, Mock, patch

from click.testing import CliRunner

from cli.cmds.instance import instance


def test_instance_create_passes_cpu_and_memory_overrides():
    runner = CliRunner()
    env_handle = object()
    instance_info = {
        "instance_id": "instance-1",
        "name": "demo@1.0.0",
        "status": "Running",
        "ip": "sandbox.example.com",
        "created_at": "2026-04-09 10:00:00",
    }

    mock_config_manager = Mock()
    mock_config_manager.get.return_value = None

    with patch(
        "cli.cmds.instance._deploy_instance",
        AsyncMock(return_value=env_handle),
    ) as mock_deploy, patch(
        "cli.cmds.instance._get_instance_info",
        AsyncMock(return_value=instance_info),
    ), patch(
        "cli.cmds.instance.get_system_url_raw",
        return_value="https://example.com/aenv-api-service",
    ), patch(
        "cli.cmds.instance.get_data_url_raw",
        return_value="https://example.com/aenv-mcp-proxy",
    ), patch(
        "cli.cmds.instance.get_config_manager",
        return_value=mock_config_manager,
    ):
        result = runner.invoke(
            instance,
            [
                "create",
                "demo@1.0.0",
                "--cpu",
                "2C",
                "--memory",
                "4Gi",
                "--keep-alive",
            ],
        )

    assert result.exit_code == 0
    assert "Instance deployed successfully" in result.output
    assert mock_deploy.await_args.kwargs["cpu"] == "2C"
    assert mock_deploy.await_args.kwargs["memory"] == "4Gi"
    assert mock_deploy.await_args.kwargs["aenv_data_url"] == "https://example.com/aenv-mcp-proxy"
