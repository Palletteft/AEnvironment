import os
import time

from cli.utils.build_codeurl_marker import (
    record_remote_build_codeurl,
    should_reuse_remote_build_codeurl,
)


def test_should_not_reuse_without_marker(tmp_path):
    (tmp_path / "config.json").write_text("{}", encoding="utf-8")

    should_reuse, reason = should_reuse_remote_build_codeurl(
        str(tmp_path),
        "env",
        "1.0.0",
        "https://oss.example.com/aenv/env-1.0.0",
    )

    assert should_reuse is False
    assert "no recent remote build marker" in reason


def test_should_reuse_matching_fresh_marker(tmp_path):
    (tmp_path / "config.json").write_text("{}", encoding="utf-8")
    code_url = "https://oss.example.com/aenv/env-1.0.0"

    record_remote_build_codeurl(str(tmp_path), "env", "1.0.0", code_url)

    should_reuse, reason = should_reuse_remote_build_codeurl(
        str(tmp_path),
        "env",
        "1.0.0",
        code_url,
    )

    assert should_reuse is True
    assert "latest remote build" in reason


def test_should_not_reuse_when_source_changes_after_marker(tmp_path):
    config = tmp_path / "config.json"
    config.write_text("{}", encoding="utf-8")
    code_url = "https://oss.example.com/aenv/env-1.0.0"
    record_remote_build_codeurl(str(tmp_path), "env", "1.0.0", code_url)

    time.sleep(0.01)
    config.write_text('{"changed": true}', encoding="utf-8")
    os.utime(config, None)

    should_reuse, reason = should_reuse_remote_build_codeurl(
        str(tmp_path),
        "env",
        "1.0.0",
        code_url,
    )

    assert should_reuse is False
    assert "config.json changed after remote build" in reason


def test_should_not_reuse_when_marker_version_differs(tmp_path):
    code_url = "https://oss.example.com/aenv/env-1.0.0"
    record_remote_build_codeurl(str(tmp_path), "env", "1.0.0", code_url)

    should_reuse, reason = should_reuse_remote_build_codeurl(
        str(tmp_path),
        "env",
        "1.0.1",
        code_url,
    )

    assert should_reuse is False
    assert "version does not match" in reason
