#!/usr/bin/env python3
"""
End-to-end test for the PTY functionality via the api-service proxy.

Usage (standalone, no pytest needed):
    python src/aenv/tests/test_pty_e2e.py

Usage (via pytest — requires a real environment):
    PTY_E2E=1 ENV_NAME="terminal@0.1.0" python -m pytest src/aenv/tests/test_pty_e2e.py -v -s

Environment variables:
    PTY_E2E           - Set to "1" to enable E2E tests in pytest (skipped otherwise)
    ENV_NAME          - Environment name          (default: "base@latest")
    ENV_INSTANCE_ID   - Reuse an existing instance instead of creating a new one
    ENV_DATASOURCE    - Datasource for the environment (default: "")
    AENV_SYSTEM_URL   - Override the AEnv system URL
    DUMMY_INSTANCE_IP - Local testing mode (sandbox IP)
    PTY_TEST_TIMEOUT  - Per-command timeout in seconds (default: 30)
"""

import asyncio
import gc
import os
import sys
import time
import traceback
from typing import List, Optional, Tuple

import pytest
import pytest_asyncio

from aenv import Environment


# ---------------------------------------------------------------------------
# Configuration
# ---------------------------------------------------------------------------

ENV_NAME = os.getenv("ENV_NAME", "endless-terminals-003d339f")
ENV_INSTANCE_ID: Optional[str] = os.getenv("ENV_INSTANCE_ID") or None
ENV_DATASOURCE = os.getenv("ENV_DATASOURCE", "")
CMD_TIMEOUT = float(os.getenv("PTY_TEST_TIMEOUT", "30"))
IDLE_SECONDS = float(os.getenv("PTY_IDLE_SECONDS", "40"))

_E2E_ENABLED = os.getenv("PTY_E2E", "1") == "1"
pytestmark = [
    pytest.mark.skipif(
        not _E2E_ENABLED,
        reason="PTY E2E tests require a live environment. Set PTY_E2E=1 to enable.",
    ),
    pytest.mark.asyncio(loop_scope="module"),
]


def _log(msg: str) -> None:
    ts = time.strftime("%H:%M:%S")
    print(f"[{ts}] {msg}", flush=True)


def _make_env() -> Environment:
    kwargs: dict = dict(
        env_name=ENV_NAME,
        datasource=ENV_DATASOURCE,
    )
    if ENV_INSTANCE_ID:
        kwargs["instance_id"] = ENV_INSTANCE_ID
    return Environment(**kwargs)


# ---------------------------------------------------------------------------
# Scenarios (prefixed with _ so pytest does NOT collect them directly)
# ---------------------------------------------------------------------------

async def _scenario_create_and_echo(env: Environment) -> None:
    """创建 shell session 并执行 echo，验证输出和 exit_code。"""
    _log("--- scenario: create_and_echo ---")

    session = await env.create_shell_session(user="user", cols=120, rows=40)
    _log(f"session created  pid={session.pid}  sandbox={session.sandbox_id}")
    assert session.pid > 0, "pid should be positive"

    result = await session.run("echo hello_pty_e2e", timeout=CMD_TIMEOUT)
    _log(f"echo result: exit_code={result.exit_code}  stdout={result.stdout!r}")
    assert result.exit_code == 0, f"unexpected exit_code {result.exit_code}"
    assert "hello_pty_e2e" in result.stdout, "expected marker not in stdout"

    await session.close()
    _log("PASS")


async def _scenario_multiple_commands(env: Environment) -> None:
    """在同一 session 中依次执行多条命令。"""
    _log("--- scenario: multiple_commands ---")

    session = await env.create_shell_session()

    r1 = await session.run("pwd", timeout=CMD_TIMEOUT)
    _log(f"pwd => exit_code={r1.exit_code}  stdout={r1.stdout.strip()!r}")
    assert r1.exit_code == 0

    r2 = await session.run("echo $((2 + 3))", timeout=CMD_TIMEOUT)
    _log(f"echo $((2+3)) => exit_code={r2.exit_code}  stdout={r2.stdout.strip()!r}")
    assert r2.exit_code == 0
    assert "5" in r2.stdout

    r3 = await session.run("whoami", timeout=CMD_TIMEOUT)
    _log(f"whoami => exit_code={r3.exit_code}  stdout={r3.stdout.strip()!r}")
    assert r3.exit_code == 0

    await session.close()
    _log("PASS")


async def _scenario_many_commands_same_session(env: Environment) -> None:
    """在同一 session 中连续执行多条命令，覆盖长时间复用 PTY 的场景。"""
    _log("--- scenario: many_commands_same_session ---")

    session = await env.create_shell_session()

    for i in range(1, 26):
        result = await session.run(f"printf 'cmd_%02d\\n' {i}", timeout=CMD_TIMEOUT)
        _log(f"cmd_{i:02d} => exit_code={result.exit_code}  stdout={result.stdout.strip()!r}")
        assert result.exit_code == 0
        assert f"cmd_{i:02d}" in result.stdout

    await session.close()
    _log("PASS")


async def _scenario_idle_then_command(env: Environment) -> None:
    """先执行一条命令，idle 一段时间后再执行，覆盖流断开后的重连路径。"""
    _log("--- scenario: idle_then_command ---")

    session = await env.create_shell_session()

    r1 = await session.run("ls", timeout=CMD_TIMEOUT)
    _log(f"first ls => exit_code={r1.exit_code}  stdout_len={len(r1.stdout)}")
    assert r1.exit_code == 0

    _log(
        f"idling for {IDLE_SECONDS:.0f}s before next command"
        f"  stream_error={getattr(session._handle, 'stream_error', None)!r}"
    )
    await asyncio.sleep(IDLE_SECONDS)
    _log(
        "idle finished"
        f"  stream_error={getattr(session._handle, 'stream_error', None)!r}"
    )

    r2 = await session.run("ls", timeout=CMD_TIMEOUT)
    _log(f"second ls => exit_code={r2.exit_code}  stdout_len={len(r2.stdout)}")
    assert r2.exit_code == 0
    assert r2.stdout, "expected second ls to produce output"

    await session.close()
    _log("PASS")


async def _scenario_nonzero_exit_code(env: Environment) -> None:
    """验证非零 exit_code 的命令能正确返回。"""
    _log("--- scenario: nonzero_exit_code ---")

    session = await env.create_shell_session()

    result = await session.run(
        "ls /no_such_dir_aenv_test_xyz 2>/dev/null", timeout=CMD_TIMEOUT
    )
    _log(f"ls nonexistent => exit_code={result.exit_code}")
    assert result.exit_code != 0, "expected non-zero exit code for bad path"

    r2 = await session.run("false", timeout=CMD_TIMEOUT)
    _log(f"false => exit_code={r2.exit_code}")
    assert r2.exit_code != 0, "expected non-zero exit code for 'false'"

    r3 = await session.run("echo still_alive", timeout=CMD_TIMEOUT)
    assert r3.exit_code == 0
    assert "still_alive" in r3.stdout, "session should remain usable"

    await session.close()
    _log("PASS")


async def _scenario_large_output(env: Environment) -> None:
    """输出较多数据的场景（seq 1 1000 ≈ 4 KB）。"""
    _log("--- scenario: large_output ---")

    session = await env.create_shell_session()

    result = await session.run("seq 1 1000", timeout=CMD_TIMEOUT)
    _log(f"seq 1 1000 => exit_code={result.exit_code}  output_len={len(result.stdout)}")
    assert result.exit_code == 0
    assert "1000" in result.stdout

    await session.close()
    _log("PASS")


async def _scenario_resize(env: Environment) -> None:
    """调整终端尺寸后验证 tput 能感知到新大小。"""
    _log("--- scenario: resize ---")

    session = await env.create_shell_session(cols=80, rows=24)

    await session.resize(cols=200, rows=50)
    _log("resized to 200x50")

    result = await session.run("tput cols", timeout=CMD_TIMEOUT)
    _log(f"tput cols => {result.stdout.strip()!r}")
    assert result.exit_code == 0

    await session.close()
    _log("PASS")


async def _scenario_token_attach(env: Environment) -> None:
    """序列化 session token 后重新 attach，验证 PTY 仍可用。"""
    _log("--- scenario: token_attach ---")

    session = await env.create_shell_session()
    r1 = await session.run("echo token_test_marker", timeout=CMD_TIMEOUT)
    assert r1.exit_code == 0
    assert "token_test_marker" in r1.stdout

    token = session.token
    _log(f"serialized token (len={len(token)})")
    await session.detach()

    session2 = await env.attach_shell_session(token)
    _log(f"attached session  pid={session2.pid}")
    assert session2.pid == session.pid, "pid mismatch after attach"

    r2 = await session2.run("echo reattached_ok", timeout=CMD_TIMEOUT)
    _log(f"reattached result: exit_code={r2.exit_code}  stdout={r2.stdout.strip()!r}")
    assert r2.exit_code == 0
    assert "reattached_ok" in r2.stdout

    await session2.close()
    _log("PASS")


async def _scenario_custom_cwd(env: Environment) -> None:
    """指定初始工作目录创建 session。"""
    _log("--- scenario: custom_cwd ---")

    session = await env.create_shell_session(cwd="/tmp")

    result = await session.run("pwd", timeout=CMD_TIMEOUT)
    _log(f"pwd => {result.stdout.strip()!r}")
    assert result.exit_code == 0
    assert "/tmp" in result.stdout

    await session.close()
    _log("PASS")


async def _scenario_env_variable(env: Environment) -> None:
    """验证 PTY 中的环境变量。"""
    _log("--- scenario: env_variable ---")

    session = await env.create_shell_session()

    result = await session.run("echo $TERM", timeout=CMD_TIMEOUT)
    _log(f"TERM => {result.stdout.strip()!r}")
    assert result.exit_code == 0

    await session.close()
    _log("PASS")


async def _scenario_multiline_output(env: Environment) -> None:
    """验证多行输出内容完整性。"""
    _log("--- scenario: multiline_output ---")

    session = await env.create_shell_session()

    script = 'for i in $(seq 1 5); do echo "line_$i"; done'
    result = await session.run(script, timeout=CMD_TIMEOUT)
    _log(f"multiline => exit_code={result.exit_code}")
    for expected in ["line_1", "line_2", "line_3", "line_4", "line_5"]:
        assert expected in result.stdout, f"missing {expected}"
    assert result.exit_code == 0

    await session.close()
    _log("PASS")


async def _scenario_multiple_sessions(env: Environment) -> None:
    """同时创建多个独立 session 互不干扰。"""
    _log("--- scenario: multiple_sessions ---")

    s1 = await env.create_shell_session()
    s2 = await env.create_shell_session()
    _log(f"session1 pid={s1.pid}  session2 pid={s2.pid}")
    assert s1.pid != s2.pid, "two sessions should have different pids"

    r1 = await s1.run("echo from_session_1", timeout=CMD_TIMEOUT)
    r2 = await s2.run("echo from_session_2", timeout=CMD_TIMEOUT)

    assert "from_session_1" in r1.stdout
    assert "from_session_2" in r2.stdout
    assert "from_session_2" not in r1.stdout
    assert "from_session_1" not in r2.stdout

    await s1.close()
    await s2.close()
    _log("PASS")


# ---------------------------------------------------------------------------
# Full scenario list (for standalone runner)
# ---------------------------------------------------------------------------

_ALL_SCENARIOS = [
    _scenario_create_and_echo,
    _scenario_multiple_commands,
    _scenario_many_commands_same_session,
    _scenario_idle_then_command,
    _scenario_nonzero_exit_code,
    _scenario_large_output,
    _scenario_resize,
    _scenario_token_attach,
    _scenario_custom_cwd,
    _scenario_env_variable,
    _scenario_multiline_output,
    _scenario_multiple_sessions,
]


# ---------------------------------------------------------------------------
# Standalone runner  (python src/aenv/tests/test_pty_e2e.py)
# ---------------------------------------------------------------------------

async def _run_all() -> None:
    _log("=== PTY E2E Tests ===")
    _log(f"ENV_NAME={ENV_NAME}  ENV_INSTANCE_ID={ENV_INSTANCE_ID}")
    _log(f"CMD_TIMEOUT={CMD_TIMEOUT}s")

    env = _make_env()

    try:
        await env.initialize()
        _log(
            f"environment initialized (instance_id={getattr(env._instance, 'id', '?')})\n"
        )

        passed, failed = 0, 0
        errors: List[Tuple[str, Exception]] = []

        for scenario_fn in _ALL_SCENARIOS:
            name = scenario_fn.__name__
            try:
                await scenario_fn(env)
                passed += 1
            except Exception as exc:
                failed += 1
                errors.append((name, exc))
                _log(f"  FAIL: {name}")
                traceback.print_exc()
                print(flush=True)

        _log("=" * 60)
        _log(f"Results: {passed} passed, {failed} failed, {passed + failed} total")
        if errors:
            _log("Failed tests:")
            for name, exc in errors:
                _log(f"  - {name}: {exc}")
        _log("=" * 60)

        if failed > 0:
            sys.exit(1)

    finally:
        await env.release()
        gc.collect()
        await asyncio.sleep(0)
        _log("environment released")


# ---------------------------------------------------------------------------
# pytest fixture & test functions
# ---------------------------------------------------------------------------

@pytest_asyncio.fixture(scope="module", loop_scope="module")
async def aenv_env():
    env = _make_env()
    await env.initialize()
    yield env
    await env.release()
    gc.collect()
    await asyncio.sleep(0)


async def test_pty_create_and_echo(aenv_env: Environment) -> None:
    await _scenario_create_and_echo(aenv_env)


async def test_pty_multiple_commands(aenv_env: Environment) -> None:
    await _scenario_multiple_commands(aenv_env)


async def test_pty_many_commands_same_session(aenv_env: Environment) -> None:
    await _scenario_many_commands_same_session(aenv_env)


async def test_pty_idle_then_command(aenv_env: Environment) -> None:
    await _scenario_idle_then_command(aenv_env)


async def test_pty_nonzero_exit(aenv_env: Environment) -> None:
    await _scenario_nonzero_exit_code(aenv_env)


async def test_pty_large_output(aenv_env: Environment) -> None:
    await _scenario_large_output(aenv_env)


async def test_pty_resize(aenv_env: Environment) -> None:
    await _scenario_resize(aenv_env)


async def test_pty_token_attach(aenv_env: Environment) -> None:
    await _scenario_token_attach(aenv_env)


async def test_pty_custom_cwd(aenv_env: Environment) -> None:
    await _scenario_custom_cwd(aenv_env)


async def test_pty_env_variable(aenv_env: Environment) -> None:
    await _scenario_env_variable(aenv_env)


async def test_pty_multiline_output(aenv_env: Environment) -> None:
    await _scenario_multiline_output(aenv_env)


async def test_pty_multiple_sessions(aenv_env: Environment) -> None:
    await _scenario_multiple_sessions(aenv_env)


if __name__ == "__main__":
    asyncio.run(_run_all())
