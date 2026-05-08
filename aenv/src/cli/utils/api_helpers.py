# Copyright 2025.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

"""
Shared API helper functions for CLI commands.

This module provides common utility functions for API interactions, configuration
management, and environment variable parsing used across multiple CLI commands.
"""

import os
from datetime import datetime
from typing import Dict, Optional, Union
from urllib.parse import urlparse

import click

from aenv.core.endpoints import (
    build_runtime_urls_from_base_url,
    get_aenv_endpoints,
    normalize_data_plane_base_url,
)
from cli.utils.cli_config import get_config_manager
from cli.utils.runtime_env import get_runtime_env

_LEGACY_DEFAULT_SYSTEM_URLS = {
    "https://compass.llm.test.shopee.io",
}
_LEGACY_DEFAULT_HUB_BACKENDS = {
    "https://compass.llm.shopee.io/astrolabe/aenv-envhub",
}
_REMOTE_CONTROL_HOSTS = {"compass.llm.shopee.io", "compass.llm.test.shopee.io"}


def parse_env_vars(env_var_list: tuple) -> Dict[str, str]:
    """Parse environment variables from command line arguments.

    Args:
        env_var_list: Tuple of strings in format "KEY=VALUE"

    Returns:
        Dictionary of environment variables

    Raises:
        click.BadParameter: If any variable is not in KEY=VALUE format
    """
    env_vars = {}
    for env_var in env_var_list:
        if "=" not in env_var:
            raise click.BadParameter(
                f"Environment variable must be in format KEY=VALUE, got: {env_var}"
            )
        key, value = env_var.split("=", 1)
        env_vars[key.strip()] = value.strip()
    return env_vars


def get_system_url_raw() -> Optional[str]:
    """Get raw AEnv system URL from runtime env, environment variable, or config.

    Priority order:
    1. Explicit CLI runtime env preset
    2. AENV_SYSTEM_URL environment variable
    3. system_url in config file
    4. Live default

    Returns:
        Raw system URL string
    """
    runtime_env = get_runtime_env()
    if runtime_env:
        return get_aenv_endpoints(runtime_env).api_service

    system_url = os.getenv("AENV_SYSTEM_URL")
    if not system_url:
        config_manager = get_config_manager()
        system_url = config_manager.get("system_url")
        if _is_legacy_default_system_url(system_url):
            system_url = None

    if system_url:
        return system_url.rstrip("/")

    return get_aenv_endpoints("live").api_service


def get_data_url_raw(system_url: Optional[str] = None) -> str:
    """Get MCP/data-plane base URL from runtime env, env var, config, or system URL."""
    if system_url:
        data_url = os.getenv("AENV_DATA_URL")
        if not data_url:
            data_url = get_config_manager().get("data_url")
        if data_url:
            return normalize_data_plane_base_url(data_url)

        runtime_urls = build_runtime_urls_from_base_url(system_url)
        return runtime_urls.data_url.rsplit("/mcp", 1)[0]

    runtime_env = get_runtime_env()
    if runtime_env:
        return get_aenv_endpoints(runtime_env).mcp_proxy

    data_url = os.getenv("AENV_DATA_URL")
    if not data_url:
        data_url = get_config_manager().get("data_url")

    if data_url:
        return normalize_data_plane_base_url(data_url)

    system_url = os.getenv("AENV_SYSTEM_URL")
    if not system_url:
        system_url = get_config_manager().get("system_url")

    if system_url:
        runtime_urls = build_runtime_urls_from_base_url(system_url)
        return runtime_urls.data_url.rsplit("/mcp", 1)[0]

    return get_aenv_endpoints("live").mcp_proxy


def get_hub_base_url() -> str:
    """Get envhub base URL from runtime env, environment variable, or config."""
    runtime_env = get_runtime_env()
    if runtime_env:
        return get_aenv_endpoints(runtime_env).envhub

    hub_backend = os.getenv("HUB_BACKEND")
    if not hub_backend:
        hub_backend = get_config_manager().get_hub_config().get("hub_backend")

    if hub_backend:
        if _is_legacy_default_hub_backend(hub_backend):
            return get_aenv_endpoints("live").envhub
        return hub_backend.rstrip("/")

    return get_aenv_endpoints("live").envhub


def get_compass_base_url() -> str:
    """Get Compass base URL aligned with the selected envhub backend."""
    runtime_env = get_runtime_env()
    if runtime_env:
        return get_aenv_endpoints(runtime_env).compass

    hub = get_hub_base_url()
    parsed = urlparse(hub)
    if parsed.scheme and parsed.netloc:
        return f"{parsed.scheme}://{parsed.netloc}"
    return get_aenv_endpoints("live").compass


def make_api_url(aenv_url: str, port: int = 8080) -> str:
    """Make API URL with specified port.

    Args:
        aenv_url: Base URL (with or without protocol)
        port: Port number (default 8080)

    Returns:
        URL with specified port
    """
    if not aenv_url:
        aenv_url = get_aenv_endpoints("live").api_service

    runtime_urls = build_runtime_urls_from_base_url(aenv_url)
    if port == 8080:
        return runtime_urls.control_url
    if port == 8081:
        return runtime_urls.data_url.rsplit("/mcp", 1)[0]
    return runtime_urls.control_url


def get_system_url() -> str:
    """Get AEnv system URL from runtime env, environment variable, or config.

    Priority order:
    1. Explicit CLI runtime env preset
    2. AENV_SYSTEM_URL environment variable
    3. system_url in config file
    4. Live default

    Returns:
        System URL string
    """
    system_url = get_system_url_raw()
    if _should_normalize_remote_control_url(system_url):
        return make_api_url(system_url, port=8080)
    return system_url.rstrip("/")


def _is_legacy_default_system_url(system_url: Optional[str]) -> bool:
    return _normalized_url(system_url) in _LEGACY_DEFAULT_SYSTEM_URLS


def _is_legacy_default_hub_backend(hub_backend: Optional[str]) -> bool:
    return _normalized_url(hub_backend) in _LEGACY_DEFAULT_HUB_BACKENDS


def _normalized_url(value: Optional[str]) -> str:
    return (value or "").strip().rstrip("/")


def _should_normalize_remote_control_url(system_url: Optional[str]) -> bool:
    normalized = _normalized_url(system_url)
    if not normalized:
        return False
    parsed = urlparse(normalized if "://" in normalized else f"https://{normalized}")
    path = parsed.path.rstrip("/")
    return (
        parsed.hostname in _REMOTE_CONTROL_HOSTS
        or path.endswith("/aenv-api-service")
        or path.endswith("/aenv-mcp-proxy")
    )


def get_api_headers() -> Dict[str, str]:
    """Get API headers with authentication if available.

    Returns:
        Dictionary of HTTP headers including authentication if API key is configured
    """
    config_manager = get_config_manager()
    hub_config = config_manager.get_hub_config()
    api_key = hub_config.get("api_key") or os.getenv("AENV_API_KEY")

    headers = {"Content-Type": "application/json", "Accept": "application/json"}
    if api_key:
        headers["Authorization"] = f"Bearer {api_key}"
    return headers


def format_time_to_local(time_value: Optional[Union[str, datetime]]) -> str:
    """Convert UTC time to local timezone and format as string.

    Args:
        time_value: UTC time as string (ISO format) or datetime object

    Returns:
        Formatted time string in local timezone (YYYY-MM-DD HH:MM:SS)
        Returns "-" if time_value is None or invalid
    """
    if not time_value:
        return "-"

    try:
        # Parse string to datetime if needed
        if isinstance(time_value, str):
            # Try parsing ISO format with or without timezone info
            if time_value.endswith("Z"):
                dt = datetime.fromisoformat(time_value.replace("Z", "+00:00"))
            elif "+" in time_value or time_value.count("-") > 2:
                dt = datetime.fromisoformat(time_value)
            else:
                # Assume UTC if no timezone info
                dt = datetime.fromisoformat(time_value).replace(tzinfo=None)
                # Convert from UTC to local
                from datetime import timezone

                dt = dt.replace(tzinfo=timezone.utc).astimezone()
        elif isinstance(time_value, datetime):
            dt = time_value
            # Convert to local timezone if it has timezone info
            if dt.tzinfo is not None:
                dt = dt.astimezone()
        else:
            return "-"

        # Convert to local timezone if it has timezone info
        if dt.tzinfo is not None:
            dt = dt.astimezone()

        # Format as local time string
        return dt.strftime("%Y-%m-%d %H:%M:%S")
    except (ValueError, AttributeError, TypeError):
        # If parsing fails, return the original value as string
        return str(time_value) if time_value else "-"
