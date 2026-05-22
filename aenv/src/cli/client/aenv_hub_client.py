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
AEnv Hub client - Complete HTTP API wrapper

Provides CRUD operations and advanced features for AEnv Hub
"""

import json
import logging
from enum import Enum
from typing import Any, Dict, List, Optional
from urllib.parse import urljoin

import requests
from requests.adapters import HTTPAdapter
from urllib3.util.retry import Retry

from aenv.core.ca_bundle import ensure_default_ca_bundle
from cli.utils.api_helpers import get_hub_base_url
from cli.utils.cli_config import get_config_manager
from cli.utils.credentials import load_cli_token, load_cookie
from cli.utils.dns_cache import install_dns_cache

ensure_default_ca_bundle()
install_dns_cache()


class EnvStatus(Enum):
    PENDING = "pending"
    COMPLETED = "completed"
    UNKNOWN = "unknown"

    @classmethod
    def parse_state(cls, raw_state: str):
        try:
            return EnvStatus(raw_state)
        except ValueError:
            return EnvStatus.UNKNOWN

    def running(self):
        return self == EnvStatus.PENDING


class AEnvHubError(Exception):
    """AEnv Hub client exception base class"""

    pass


class AuthenticationError(AEnvHubError):
    """Authentication error"""

    pass


class NotFoundError(AEnvHubError):
    """Resource not found error"""

    pass


class ValidationError(AEnvHubError):
    """Data validation error"""

    pass


class RateLimitError(AEnvHubError):
    """Rate limit error"""

    pass


class AEnvHubClient:
    """
    AEnv Hub client

    Provides complete CRUD operations and advanced features including:
    - Environment variable CRUD operations
    - Batch operations
    - Version control
    - Permission management
    - Audit logs
    """

    def __init__(
        self,
        base_url: str,
        api_key: Optional[str] = None,
        timeout: int = 30,
        max_retries: int = 3,
        verify_ssl: bool = True,
        user_agent: str = "AEnv-Hub-Client/1.0.0",
    ):
        """
        Initialize client

        Args:
            base_url: AEnv Hub base URL
            api_key: API key for authentication
            timeout: Request timeout in seconds
            max_retries: Maximum retry attempts
            verify_ssl: Whether to verify SSL certificates
            user_agent: User agent string
        """
        # Ensure base_url ends with / for proper urljoin behavior
        self.base_url = base_url.rstrip("/") + "/"
        self.api_key = api_key
        self.timeout = timeout
        self.user_agent = user_agent

        # Configure session
        self.session = requests.Session()
        self.session.headers.update(
            {
                "User-Agent": user_agent,
                "Content-Type": "application/json",
                "Accept": "application/json",
            }
        )

        if api_key:
            self.session.headers["Authorization"] = f"Bearer {api_key}"

        # Attach saved CLI token (preferred) or legacy SSO cookie when no api_key configured.
        if not api_key:
            cli_token = load_cli_token()
            if cli_token:
                self.session.headers["X-Cli-Token"] = cli_token
            else:
                cookie = load_cookie()
                if cookie:
                    self.session.headers["Cookie"] = cookie

        # Configure retry strategy
        retry_strategy = Retry(
            total=max_retries,
            status_forcelist=[429, 500, 502, 503, 504],
            backoff_factor=1,
        )
        adapter = HTTPAdapter(max_retries=retry_strategy)
        self.session.mount("http://", adapter)
        self.session.mount("https://", adapter)

        # Configure SSL verification
        self.session.verify = verify_ssl

        # Configure logging
        self.logger = logging.getLogger(__name__)

    def _make_request(
        self,
        method: str,
        endpoint: str,
        data: Optional[Dict[str, Any]] = None,
        params: Optional[Dict[str, Any]] = None,
        files: Optional[Dict[str, Any]] = None,
    ) -> Dict[str, Any]:
        """
        Send HTTP request

        Args:
            method: HTTP method
            endpoint: API endpoint
            data: Request data
            params: URL parameters
            files: Uploaded files

        Returns:
            API response data

        Raises:
            AEnvHubError: Various API errors
        """
        url = urljoin(self.base_url, endpoint.lstrip("/"))

        try:
            if files:
                response = self.session.request(
                    method=method,
                    url=url,
                    data=data,
                    params=params,
                    files=files,
                    timeout=self.timeout,
                )
            else:
                response = self.session.request(
                    method=method,
                    url=url,
                    json=data,
                    params=params,
                    timeout=self.timeout,
                )

            # Handle response
            if response.status_code == 204:
                return {}

            try:
                json_data = response.json()
            except json.JSONDecodeError:
                json_data = {"message": response.text}

            # Error handling
            if response.status_code >= 400:
                self._handle_error_response(response.status_code, json_data)

            status = json_data.get("success", False)
            if not status:
                raise AEnvHubError(json_data)
            return json_data.get("data", {})

        except requests.exceptions.Timeout:
            raise AEnvHubError(f"Request timeout: {self.timeout} seconds")
        except requests.exceptions.ConnectionError as e:
            raise AEnvHubError(f"Connection error: {e}")
        except requests.exceptions.RequestException as e:
            raise AEnvHubError(f"Request error: {e}")

    def _handle_error_response(self, status_code: int, response_data: Dict[str, Any]):
        """Handle error response"""
        message = response_data.get("message", "Unknown error")

        if status_code == 401:
            raise AuthenticationError(message)
        elif status_code == 404:
            raise NotFoundError(message)
        elif status_code == 422:
            raise ValidationError(message)
        elif status_code == 429:
            raise RateLimitError(message)
        else:
            raise AEnvHubError(f"HTTP {status_code}: {message}")

    # ===== Environment Management CRUD Operations =====

    def check_env(self, name: str, version: str):
        response = self._make_request("GET", f"/env/{name}/{version}/exists")
        return response.get("exists", False)

    def list_environments(self, limit: int = 100, offset: int = 0):
        """List all environments"""
        params = {"limit": limit, "offset": offset}
        response = self._make_request("GET", "env", params=params)
        return response

    def get_environment(self, name: str, version: str) -> Dict[str, Any]:
        """Get specified environment details"""
        normalized_version = (version or "").strip()
        params = {"name": name}
        if normalized_version and normalized_version.lower() != "latest":
            params["version"] = normalized_version
        response = self._make_request(
            "GET",
            "/env-detail",
            params=params,
        )
        return response

    def state_environment(self, name: str, version: str):
        response = self._make_request("GET", f"/env/{name}/{version}/status")
        return response

    def create_environment(self, meta_data) -> Dict[str, Any]:
        """Create new environment
        meta_data = {
            "name": "envName",
            "version": "0.0.1",
            "tags": ["swe", "python", "linux"],
            "buildConfig": {"dockerfile": "./Dockerfile"},
            "deployConfig": {"cpu": "1C", "memory": "2G", "os": "linux"},
            "status": "Ready",
            "codeUrl": "oss://xxx",  # Code file
        }
        """
        return self._make_request("POST", "/env", data=meta_data)

    def create_sandbox_template(
        self,
        name: str,
        ref_image: str,
        cpu: str,
        memory: str,
        port: Optional[int] = None,
        health_check_port: Optional[int] = None,
        warm_up_replica: Optional[int] = None,
        ttl_seconds: Optional[int] = None,
    ) -> Dict[str, Any]:
        data: Dict[str, Any] = {
            "name": name,
            "ref_image": ref_image,
            "cpu": cpu,
            "memory": memory,
        }
        if port is not None:
            data["port"] = port
        if health_check_port is not None:
            data["health_check_port"] = health_check_port
        if warm_up_replica is not None:
            data["warm_up_replica"] = warm_up_replica
        if ttl_seconds is not None:
            data["ttl_seconds"] = ttl_seconds
        return self._make_request("POST", "/sandbox-template", data=data)

    def get_sandbox_template(self, name: str) -> Dict[str, Any]:
        return self._make_request("GET", f"/sandbox-template/{name}")

    def update_environment_warm_pool_size(
        self,
        name: str,
        version: str,
        warm_pool_size: int,
    ) -> Dict[str, Any]:
        env = self.get_environment(name, version)
        deploy_config = dict(env.get("deployConfig") or env.get("deploy_config") or {})
        deploy_config["warm_pool_size"] = warm_pool_size
        payload = {
            "name": env.get("name") or name,
            "version": env.get("version") or version,
            "deployConfig": deploy_config,
        }
        self.update_environment(payload)
        env["deployConfig"] = deploy_config
        return env

    def update_environment(self, meta_data):
        name = meta_data.get("name")
        version = meta_data.get("version")
        return self._make_request("PUT", f"/env/{name}/{version}", data=meta_data)

    def release_environment(self, name: str, version: str):
        response = self._make_request("POST", f"/env/{name}/{version}/release")
        return response

    def delete_environment(self, name: str) -> bool:
        """Delete environment"""
        self._make_request("DELETE", f"/env/{name}")
        return True

    # ===== Advanced Features =====
    def clone_environment(
        self, source_name: str, target_name: str, description: str = ""
    ) -> Dict[str, Any]:
        """Clone environment"""
        data = {
            "source_name": source_name,
            "target_name": target_name,
            "description": description,
        }
        return self._make_request("POST", "/api/v1/environments/clone", data=data)

    def search_environments(
        self, query: str, tags: Optional[List[str]] = None
    ) -> List[Dict[str, Any]]:
        """Search environments"""
        params = {"q": query}
        if tags:
            params["tags"] = ",".join(tags)
        response = self._make_request(
            "GET", "/api/v1/environments/search", params=params
        )
        return response.get("environments", [])

    def whoami(self) -> str:
        """Return the username associated with the current CLI token. Empty string if unavailable."""
        try:
            data = self._make_request("GET", "/auth/whoami")
            return data.get("username", "")
        except Exception:
            return ""

    def apply_sign_url(self, name, version, style=None, file=None):
        params = {}
        if style:
            params["style"] = style
        if file:
            params["file"] = file
        response = self._make_request("POST", f"/env/{name}/{version}/sign", params=params if params else None)
        return response
    
    def list_env_files(self, name, version, code_url: str = "", max_depth=20) -> list:
        """List all files in an environment's OSS storage.

        Args:
            name: Environment name
            version: Environment version
            code_url: codeUrl from environment metadata (used to derive s3_path)
            max_depth: Maximum directory depth

        Returns a flat list of relative file paths (relative to env root, e.g. "src/main.py").
        """
        env_key = f"{name}-{version}"
        # Derive s3_path from codeUrl; codeUrl is like https://host/bucket/keyprefix/name-version
        # Pass it directly since /pipeline/tree also accepts https:// URLs.
        s3_path = code_url if code_url else f"s3://{env_key}"
        params = {
            "s3_path": s3_path,
            "max_depth": max_depth,
        }
        response = self._make_request("GET", "/pipeline/tree", params=params)
        tree = response.get("tree", [])
        prefix_to_strip = f"{env_key}/"
        return self._flatten_tree(tree, prefix_to_strip)

    def _flatten_tree(self, nodes, strip_prefix="") -> list:
        """Recursively flatten a pipeline tree into a list of relative file paths.

        Each node's 'path' field is the full path relative to s3Prefix (e.g. 'name-version/src/main.py').
        We strip strip_prefix to get paths relative to the env root.
        """
        paths = []
        for node in nodes:
            if node.get("type") == "file":
                path = node.get("path", "")
                if strip_prefix and path.startswith(strip_prefix):
                    path = path[len(strip_prefix):]
                if path:
                    paths.append(path)
            elif node.get("children"):
                paths.extend(self._flatten_tree(node["children"], strip_prefix))
        return paths

    def push_to_gitlab(self, name, version, tag=None, branch="main"):
        """
        Request envhub to push code to GitLab.
        
        Args:
            name: Environment name
            version: Environment version
            tag: Optional Git tag
            branch: Git branch (default: main)
            
        Returns:
            Dict with GitLab repository URL and commit info
        """
        data = {
            "tag": tag,
            "branch": branch,
        }
        endpoint = f"/env/{name}/{version}/gitlab-push"
        response = self._make_request("POST", endpoint, data=data)
        return response

    _singleton_instance = None
    _singleton_lock = False

    @classmethod
    def load_client(cls, base_url: str = None, api_key: str = None):
        """
        Singleton method to create and return AEnvHubClient instance.

        This method implements the singleton pattern to ensure only one instance
        of AEnvHubClient is created and reused across the application.

        Configuration loading precedence:
        1. Custom values provided as arguments
        2. Global config file values
        3. Environment variables
        4. Default values

        Args:
            base_url: Optional custom base URL
            api_key: Optional custom API key

        Returns:
            Singleton AEnvHubClient instance
        """
        # If custom args provided, create new instance (bypass singleton for custom config)
        if base_url is not None or api_key is not None:
            return cls._create_client_instance(base_url, api_key)

        # Prevent recursive calls during singleton creation
        if cls._singleton_lock:
            raise RuntimeError(
                "Recursive call detected during AEnvHubClient singleton creation"
            )

        cls._singleton_lock = True
        try:
            settings = cls._resolve_client_settings()
            if cls._singleton_instance is None or not cls._matches_singleton(settings):
                cls._singleton_instance = cls._create_client_instance(**settings)
            return cls._singleton_instance
        finally:
            cls._singleton_lock = False

    @classmethod
    def _create_client_instance(
        cls,
        base_url: str = None,
        api_key: str = None,
        timeout: Optional[int] = None,
    ):
        """
        Internal method to create a new AEnvHubClient instance.

        Args:
            base_url: Optional custom base URL
            api_key: Optional custom API key

        Returns:
            New AEnvHubClient instance
        """
        settings = cls._resolve_client_settings(
            base_url=base_url,
            api_key=api_key,
        )
        if timeout is not None:
            settings["timeout"] = timeout

        return AEnvHubClient(
            base_url=settings["base_url"],
            api_key=settings["api_key"],
            timeout=settings["timeout"],
        )

    @classmethod
    def _resolve_client_settings(
        cls,
        base_url: Optional[str] = None,
        api_key: Optional[str] = None,
    ) -> Dict[str, Any]:
        hub_config = get_config_manager().get_hub_config()

        resolved_base_url = base_url if base_url is not None else get_hub_base_url()
        resolved_api_key = api_key if api_key is not None else hub_config.get("api_key")
        resolved_timeout = hub_config.get("timeout", 30)

        return {
            "base_url": resolved_base_url,
            "api_key": resolved_api_key,
            "timeout": resolved_timeout,
        }

    @classmethod
    def _matches_singleton(cls, settings: Dict[str, Any]) -> bool:
        if cls._singleton_instance is None:
            return False
        instance = cls._singleton_instance
        return (
            instance.base_url == settings["base_url"].rstrip("/") + "/"
            and instance.api_key == settings["api_key"]
            and instance.timeout == settings["timeout"]
        )

    @classmethod
    def reset_singleton(cls):
        """
        Reset the singleton instance (mainly for testing purposes).

        This method allows clearing the singleton instance, useful for testing
        scenarios where you need to create a fresh instance.
        """
        cls._singleton_instance = None
        cls._singleton_lock = False

    @classmethod
    def get_instance(cls):
        """
        Get the current singleton instance without creating a new one.

        Returns:
            Current singleton instance or None if not created
        """
        return cls._singleton_instance
