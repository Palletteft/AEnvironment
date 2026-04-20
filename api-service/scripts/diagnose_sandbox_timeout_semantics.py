#!/usr/bin/env python3
"""
Diagnose how Environment(ttl=...) maps to sandbox timeout semantics.

This script:
1. Creates an instance via the Python AEnvironment SDK
2. Fetches the raw /env-instance/{id} record from api-service
3. Fetches the raw /sandboxes/{id} detail from sandbox API
4. Prints StartedAt / EndAt / derived duration for comparison
"""

from __future__ import annotations

import argparse
import asyncio
import json
import os
import re
import sys
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

import requests


ROOT = Path(__file__).resolve().parents[2]
AENV_SRC = ROOT / "aenv" / "src"
if str(AENV_SRC) not in sys.path:
    sys.path.insert(0, str(AENV_SRC))

from aenv import Environment  # type: ignore


DEFAULT_ENV_NAME = "sweb-0b01001001-1776-spectree-64-sandbox"
DEFAULT_TTL = "60m"


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Diagnose sandbox timeout semantics for Environment(ttl=...)"
    )
    parser.add_argument("--env-name", default=DEFAULT_ENV_NAME)
    parser.add_argument("--ttl", default=DEFAULT_TTL)
    parser.add_argument("--aenv-env", default="live", choices=["live", "test"])
    parser.add_argument(
        "--config-json",
        default=str(ROOT / "api-service" / "config.json"),
        help="Path to api-service config.json for sandbox API credentials fallback",
    )
    return parser.parse_args()


def parse_duration_to_seconds(text: str) -> int | None:
    pattern = re.compile(r"(\d+)([smhd])")
    pos = 0
    total = 0
    units = {"s": 1, "m": 60, "h": 3600, "d": 86400}
    for match in pattern.finditer(text):
        if match.start() != pos:
            return None
        value = int(match.group(1))
        unit = match.group(2)
        total += value * units[unit]
        pos = match.end()
    if pos != len(text):
        return None
    return total


def parse_api_time(text: str | None) -> datetime | None:
    if not text:
        return None
    value = text.strip()
    try:
        if value.endswith("Z"):
            return datetime.fromisoformat(value.replace("Z", "+00:00"))
        return datetime.fromisoformat(value)
    except ValueError:
        pass

    for fmt in ("%Y-%m-%d %H:%M:%S",):
        try:
            return datetime.strptime(value, fmt).replace(tzinfo=timezone.utc)
        except ValueError:
            continue
    return None


def duration_seconds(started_at: str | None, end_at: str | None) -> float | None:
    started = parse_api_time(started_at)
    ended = parse_api_time(end_at)
    if started is None or ended is None:
        return None
    return (ended - started).total_seconds()


def load_sandbox_credentials(config_json_path: Path) -> tuple[str, str]:
    api_key = os.getenv("SANDBOX_API_KEY", "").strip()
    api_url = os.getenv("SANDBOX_API_URL", "").strip()
    if api_key and api_url:
        return api_key, api_url.rstrip("/")

    if not config_json_path.is_file():
        raise FileNotFoundError(
            f"Sandbox credentials not found in env and missing config file: {config_json_path}"
        )

    config = json.loads(config_json_path.read_text(encoding="utf-8"))
    sandbox_cfg = config.get("sandbox", {})
    api_key = str(sandbox_cfg.get("api_key", "")).strip()
    api_url = str(sandbox_cfg.get("api_url", "")).strip()
    if not api_key or not api_url:
        raise RuntimeError(
            "Sandbox credentials missing. Set SANDBOX_API_KEY/SANDBOX_API_URL or fill api-service/config.json"
        )
    return api_key, api_url.rstrip("/")


def fetch_json(url: str, headers: dict[str, str] | None = None) -> dict[str, Any]:
    resp = requests.get(url, headers=headers or {}, timeout=30)
    resp.raise_for_status()
    return resp.json()


async def main() -> None:
    args = parse_args()
    requested_ttl_sec = parse_duration_to_seconds(args.ttl)
    sandbox_api_key, sandbox_api_url = load_sandbox_credentials(
        Path(args.config_json)
    )

    async with Environment(args.env_name, ttl=args.ttl, env=args.aenv_env) as env:
        instance_id = env.instance_id
        if not instance_id:
            raise RuntimeError("Environment initialized but instance_id is empty")

        aenv_instance_resp = fetch_json(f"{env.aenv_control_url}/env-instance/{instance_id}")
        sandbox_detail = fetch_json(
            f"{sandbox_api_url}/sandboxes/{instance_id}",
            headers={"X-API-KEY": sandbox_api_key},
        )

        aenv_instance = aenv_instance_resp.get("data", {})
        sandbox_duration_sec = duration_seconds(
            sandbox_detail.get("startedAt"),
            sandbox_detail.get("endAt"),
        )

        output = {
            "requested": {
                "env_name": args.env_name,
                "ttl": args.ttl,
                "ttl_seconds": requested_ttl_sec,
                "aenv_env": args.aenv_env,
            },
            "runtime": {
                "aenv_control_url": env.aenv_control_url,
                "sandbox_api_url": sandbox_api_url,
                "instance_id": instance_id,
            },
            "aenv_env_instance": {
                "status": aenv_instance.get("status"),
                "created_at": aenv_instance.get("created_at"),
                "updated_at": aenv_instance.get("updated_at"),
                "ttl": aenv_instance.get("ttl"),
                "owner": aenv_instance.get("owner"),
            },
            "sandbox_detail": {
                "state": sandbox_detail.get("state"),
                "startedAt": sandbox_detail.get("startedAt"),
                "endAt": sandbox_detail.get("endAt"),
                "duration_seconds": sandbox_duration_sec,
                "timeout_field_present": "timeout" in sandbox_detail,
            },
            "comparison": {
                "requested_vs_aenv_ttl_match": aenv_instance.get("ttl") == args.ttl,
                "requested_vs_sandbox_duration_sec_diff": (
                    None
                    if requested_ttl_sec is None or sandbox_duration_sec is None
                    else sandbox_duration_sec - requested_ttl_sec
                ),
            },
        }

        print(json.dumps(output, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    asyncio.run(main())
