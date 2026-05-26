import json
import importlib
from types import SimpleNamespace

from click.testing import CliRunner

from cli.utils.build_codeurl_marker import record_remote_build_codeurl

push_module = importlib.import_module("cli.cmds.push")


class FakeHubClient:
    created = []
    updated = []

    @classmethod
    def load_client(cls):
        return cls()

    def whoami(self):
        return ""

    def check_env(self, name, version):
        return False

    def create_environment(self, meta_data):
        self.created.append(meta_data.copy())
        return {}

    def update_environment(self, meta_data):
        self.updated.append(meta_data.copy())
        return {}


class FakeStorage:
    uploads = []

    def upload(self, context):
        self.uploads.append(context)
        return SimpleNamespace(
            state=True,
            dest_url="https://oss.example.com/aenv/env-1.0.0-new",
        )


def write_config(project, code_url="https://oss.example.com/aenv/env-1.0.0-old"):
    (project / "config.json").write_text(
        json.dumps(
            {
                "name": "env",
                "version": "1.0.0",
                "buildConfig": {"type": "remote"},
                "codeUrl": code_url,
            }
        ),
        encoding="utf-8",
    )


def test_push_uploads_when_existing_codeurl_has_no_build_marker(monkeypatch, tmp_path):
    write_config(tmp_path)
    FakeHubClient.created = []
    FakeStorage.uploads = []
    monkeypatch.setattr(push_module, "AEnvHubClient", FakeHubClient)
    monkeypatch.setattr(push_module, "load_storage", lambda: FakeStorage())

    result = CliRunner().invoke(
        push_module.push,
        ["--work-dir", str(tmp_path)],
    )

    assert result.exit_code == 0
    assert len(FakeStorage.uploads) == 1
    assert (
        FakeHubClient.created[0]["codeUrl"]
        == "https://oss.example.com/aenv/env-1.0.0-new"
    )


def test_push_reuses_codeurl_when_remote_build_marker_matches(monkeypatch, tmp_path):
    code_url = "https://oss.example.com/aenv/env-1.0.0"
    write_config(tmp_path, code_url)
    record_remote_build_codeurl(str(tmp_path), "env", "1.0.0", code_url)
    FakeHubClient.created = []
    FakeStorage.uploads = []
    monkeypatch.setattr(push_module, "AEnvHubClient", FakeHubClient)
    monkeypatch.setattr(push_module, "load_storage", lambda: FakeStorage())

    result = CliRunner().invoke(
        push_module.push,
        ["--work-dir", str(tmp_path)],
    )

    assert result.exit_code == 0
    assert FakeStorage.uploads == []
    assert FakeHubClient.created[0]["codeUrl"] == code_url
