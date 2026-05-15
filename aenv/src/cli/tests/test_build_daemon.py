import importlib
import json

from click.testing import CliRunner

from cli.cli import cli


def test_build_command_uses_daemon_when_enabled(monkeypatch, tmp_path):
    project = tmp_path / "project"
    project.mkdir()
    (project / "Dockerfile").write_text("FROM scratch\n", encoding="utf-8")
    (project / "config.json").write_text(
        '{"name":"env","version":"v1","buildConfig":{"type":"remote"}}',
        encoding="utf-8",
    )

    calls = {}

    def fake_forward(request, console):
        calls["request"] = request
        return {
            "success": True,
            "image": "harbor.shopeemobile.com/ai-infra/env:v1",
            "duration": 0.1,
        }

    monkeypatch.setenv("AENV_DAEMON", "1")
    monkeypatch.chdir(project)
    build_module = importlib.import_module("cli.cmds.build")
    monkeypatch.setattr(build_module, "forward_build_to_daemon", fake_forward)

    result = CliRunner().invoke(cli, ["build"])

    assert result.exit_code == 0
    assert calls["request"].image_name == "env"
    assert calls["request"].image_tag == "v1"
    assert calls["request"].build_type == "remote"
    assert calls["request"].config_dir == str(project.resolve())

    config = json.loads((project / "config.json").read_text(encoding="utf-8"))
    assert config["artifacts"] == [
        {"type": "image", "content": "harbor.shopeemobile.com/ai-infra/env:v1"}
    ]
