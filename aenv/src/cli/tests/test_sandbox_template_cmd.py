from unittest.mock import Mock, patch

from click.testing import CliRunner

from cli.cmds.sandbox_template import sandbox_template


def test_sandbox_template_create_waits_by_default():
    runner = CliRunner()
    mock_client = Mock()
    mock_client.create_sandbox_template.return_value = {
        "templateName": "custom-template",
        "warmUpReplica": 1,
        "ecpStatus": {
            "ready": False,
            "warmSizeAvailable": 0,
            "warmSizeDesired": 1,
            "warmSizeCreating": 1,
        },
    }

    ready_template = {
        "templateName": "custom-template",
        "refImage": "harbor.example.com/custom:1.0.0",
        "cpuCount": 2,
        "memoryMb": 4096,
        "warmUpReplica": 1,
        "ecpStatus": {
            "ready": True,
            "warmSizeAvailable": 1,
            "warmSizeDesired": 1,
            "warmSizeCreating": 0,
        },
    }

    with patch(
        "cli.cmds.sandbox_template.AEnvHubClient.load_client",
        return_value=mock_client,
    ), patch(
        "cli.cmds.sandbox_template._wait_for_sandbox_template_ready",
        return_value=ready_template,
    ) as mock_wait, patch(
        "cli.cmds.sandbox_template.get_system_url_raw",
        return_value="http://localhost",
    ):
        result = runner.invoke(
            sandbox_template,
            [
                "create",
                "custom-template",
                "--ref-image",
                "harbor.example.com/custom:1.0.0",
                "--cpu",
                "2C",
                "--memory",
                "4Gi",
            ],
        )

    assert result.exit_code == 0
    assert "Sandbox template ready" in result.output
    mock_client.create_sandbox_template.assert_called_once()
    mock_wait.assert_called_once_with(mock_client, "custom-template")


def test_sandbox_template_create_no_wait_skips_polling():
    runner = CliRunner()
    mock_client = Mock()
    mock_client.create_sandbox_template.return_value = {
        "templateName": "custom-template",
        "warmUpReplica": 1,
        "ecpStatus": {
            "ready": False,
            "warmSizeAvailable": 0,
            "warmSizeDesired": 1,
            "warmSizeCreating": 1,
        },
    }

    with patch(
        "cli.cmds.sandbox_template.AEnvHubClient.load_client",
        return_value=mock_client,
    ), patch(
        "cli.cmds.sandbox_template._wait_for_sandbox_template_ready",
    ) as mock_wait, patch(
        "cli.cmds.sandbox_template.get_system_url_raw",
        return_value="http://localhost",
    ):
        result = runner.invoke(
            sandbox_template,
            [
                "create",
                "custom-template",
                "--ref-image",
                "harbor.example.com/custom:1.0.0",
                "--cpu",
                "2C",
                "--memory",
                "4Gi",
                "--no-wait",
            ],
        )

    assert result.exit_code == 0
    assert "Sandbox template created" in result.output
    mock_client.create_sandbox_template.assert_called_once()
    mock_wait.assert_not_called()


def test_sandbox_template_get_outputs_json():
    runner = CliRunner()
    mock_client = Mock()
    mock_client.get_sandbox_template.return_value = {
        "templateName": "custom-template",
        "refImage": "harbor.example.com/custom:1.0.0",
        "cpuCount": 2,
        "memoryMb": 4096,
        "warmUpReplica": 1,
        "ecpStatus": {
            "ready": True,
            "warmSizeAvailable": 1,
            "warmSizeDesired": 1,
            "warmSizeCreating": 0,
        },
    }

    with patch(
        "cli.cmds.sandbox_template.AEnvHubClient.load_client",
        return_value=mock_client,
    ), patch(
        "cli.cmds.sandbox_template.get_system_url_raw",
        return_value="http://localhost",
    ):
        result = runner.invoke(
            sandbox_template,
            ["get", "custom-template", "--output", "json"],
        )

    assert result.exit_code == 0
    assert '"templateName": "custom-template"' in result.output
    mock_client.get_sandbox_template.assert_called_once_with("custom-template")
