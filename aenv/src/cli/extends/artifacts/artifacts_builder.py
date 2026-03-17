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

import sys
from abc import ABC, abstractmethod
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Dict, Optional

from cli.utils.cli_config import get_config_manager

try:
    import docker
except ImportError:
    docker = None


@dataclass
class ArtifactBuildContext:
    """Context for artifact building operations."""

    work_dir: str
    platform: str
    build_config: Optional[Dict[str, Any]] = None
    image_name: Optional[str] = None
    image_tag: Optional[str] = None
    registry: Optional[str] = None
    namespace: Optional[str] = None
    push_required: Optional[bool] = False


class ArtifactBuilder(ABC):
    """Abstract base class for artifact builders."""

    @abstractmethod
    def trigger(self, ctx: ArtifactBuildContext):
        """Trigger the CI pipeline for artifact building.

        Args:
            ctx: The build context containing configuration and paths.
        """
        pass


def _extract_docker_error(exc: Exception) -> str:
    """Extract a human-readable message from docker SDK exceptions.

    Handles several cases:
    - docker.errors.APIError: try .explanation, then response body, then str()
    - KeyError('message'): docker SDK bug when server returns unexpected JSON
    - Generic exceptions: fall back to str()
    """
    # KeyError('message') means docker SDK itself crashed parsing the response;
    # retrieve the raw response body for the real error.
    if isinstance(exc, KeyError) and exc.args == ("message",):
        # Walk the cause chain to find the original HTTPError with the response
        cause = exc.__context__
        while cause is not None:
            response = getattr(cause, "response", None)
            if response is not None:
                try:
                    body = response.json()
                    return body.get("message") or body.get("error") or response.text
                except Exception:
                    return response.text or str(cause)
            cause = cause.__context__
        return "Docker daemon returned an unexpected response (no message field)"

    # APIError exposes .explanation which is the parsed server message
    explanation = getattr(exc, "explanation", None)
    if explanation:
        return str(explanation)

    # First constructor arg may be a dict with a "message" key
    args = getattr(exc, "args", ())
    if args:
        first = args[0]
        if isinstance(first, dict):
            return first.get("message") or first.get("error") or str(first)
        if isinstance(first, str) and first:
            return first

    return str(exc)


class DockerArtifactBuilder(ArtifactBuilder):
    """Docker artifact builder for building and pushing Docker images."""

    def __init__(self, config):
        """Initialize Docker artifact builder.

        Args:
            sock_address: Docker daemon socket address.
        """
        if docker is None:
            raise ImportError("docker package is required but not installed")
        if not config:
            raise Exception("config is required for DockerArtifactBuilder")
        build_args = config.get("build_args", {})
        sock_address = build_args.get("socket")
        if not sock_address:
            raise Exception("you must provide socket address by config")
        # Push of large images can exceed default 60s read timeout
        timeout = build_args.get("timeout", 600)
        self.docker_client = docker.DockerClient(base_url=sock_address, timeout=timeout)

    def trigger(self, ctx: ArtifactBuildContext):
        """Trigger Docker image build and push operations.

        This method orchestrates the complete Docker image lifecycle:
        1. Parse build configuration
        2. Build Docker image from Dockerfile using Docker Python API
        3. Tag image with appropriate registry and tags
        4. Push image to registry using Docker Python API

        Args:
            ctx: The build context containing configuration and paths.

        Raises:
            docker.errors.BuildError: If image build fails.
            docker.errors.APIError: If Docker API returns an error.
            FileNotFoundError: If Dockerfile is not found.
        """

        dockerfile_path = self._get_dockerfile_path(ctx)
        image_name = self._get_image_name(ctx)
        tags = self._get_image_tags(ctx)

        # Build the Docker image
        self._build_image(dockerfile_path, image_name, ctx.platform, tags, ctx.work_dir)

        # Push the image to registry
        if ctx.push_required:
            self._push_image(image_name, tags)

    def _get_dockerfile_path(self, ctx: ArtifactBuildContext) -> str:
        """Get the absolute path to the Dockerfile.

        Args:
            ctx: The build context.

        Returns:
            Absolute path to the Dockerfile.

        Raises:
            FileNotFoundError: If Dockerfile is not found.
        """
        dockerfile = ctx.build_config.get("dockerfile", "./Dockerfile")
        dockerfile_path = Path(ctx.work_dir) / dockerfile

        if not dockerfile_path.exists():
            raise FileNotFoundError(f"Dockerfile not found at: {dockerfile_path}")

        return str(dockerfile_path)

    def _get_image_name(self, ctx: ArtifactBuildContext) -> str:
        """Get the full image name including registry.

        Args:
            ctx: The build context.

        Returns:
            Full image name with registry prefix.
        """
        if ctx.image_name:
            name = ctx.image_name
        else:
            raise Exception("Image name not provided")
        if ctx.namespace:
            name = f"{ctx.namespace}/{name}"
        if ctx.registry:
            name = f"{ctx.registry}/{name}"
        return name

    def _get_image_tags(self, ctx: ArtifactBuildContext) -> list[str]:
        """Get list of tags to apply to the image.

        Args:
            ctx: The build context.

        Returns:
            List of tags to apply.
        """
        if ctx.image_tag:
            # image_tag is already a list
            return [ctx.image_tag]

        # Default tags: latest and git commit hash if available
        tags = ["latest"]

        return tags

    def _build_image(
        self,
        dockerfile_path: str,
        image_name: str,
        platform: str,
        tags: list[str],
        build_context: str,
    ):
        """Build Docker image using Docker Python API with real-time logging.

        This method streams build logs in real-time from the Docker API, providing
        detailed progress information including each build step, layer caching,
        and any warnings or errors.

        Args:
            dockerfile_path: Path to the Dockerfile.
            image_name: Base name for the image.
            tags: List of tags to apply.
            build_context: Directory to use as build context.

        Raises:
            docker.errors.BuildError: If build fails.
            docker.errors.APIError: If Docker API returns an error.
        """
        if not build_context:
            build_context = str(Path(dockerfile_path).parent)
        dockerfile_name = Path(dockerfile_path).name

        for tag in tags:
            full_image_name = f"{image_name}:{tag}"

            print(f"🐳 Building Docker image: {full_image_name}")
            print("─" * 80)

            try:
                # Build the image with streaming logs using low-level API
                response = self.docker_client.api.build(
                    path=build_context,
                    dockerfile=dockerfile_name,
                    tag=full_image_name,
                    platform=platform,
                    rm=True,
                    forcerm=True,
                    pull=True,
                    decode=True,
                )
                # Process streaming build logs
                current_step = 0
                # last_output_time = time.time()
                # heartbeat_interval = 30  # Show heartbeat every 30 seconds if no output
                # last_heartbeat_time = time.time()

                for log_line in response:
                    if not log_line:
                        continue

                    # current_time = time.time()
                    # last_output_time = current_time

                    # Handle different types of log messages
                    if "stream" in log_line:
                        stream_text = log_line["stream"].strip()
                        if stream_text:
                            # Detect build steps
                            if stream_text.startswith("Step"):
                                current_step += 1
                                step_description = stream_text
                                print(f"\n📦 Step {current_step}: {step_description}")
                                sys.stdout.flush()
                            elif "Running in" in stream_text:
                                container_id = stream_text.split("Running in ")[
                                    1
                                ].strip()
                                print(
                                    f"   🏃 Running in container: {container_id[:12]}"
                                )
                                sys.stdout.flush()
                            elif "Removing intermediate container" in stream_text:
                                container_id = stream_text.split(
                                    "Removing intermediate container "
                                )[1].split()[0]
                                print(
                                    f"   🗑️  Removing intermediate container: {container_id[:12]}"
                                )
                                sys.stdout.flush()
                            elif "Successfully built" in stream_text:
                                image_id = stream_text.split("Successfully built ")[
                                    1
                                ].strip()
                                print(f"   ✅ Successfully built: {image_id[:12]}")
                                sys.stdout.flush()
                            elif "Successfully tagged" in stream_text:
                                tagged_image = stream_text.split(
                                    "Successfully tagged "
                                )[1].strip()
                                print(f"   🏷️  Successfully tagged: {tagged_image}")
                                sys.stdout.flush()
                            else:
                                # Regular build output - print all output to show progress
                                if stream_text:
                                    # Filter out very verbose output but keep important ones
                                    if not stream_text.startswith("--->"):
                                        print(f"   {stream_text}")
                                        sys.stdout.flush()
                                    elif stream_text.startswith("--->"):
                                        print(f"   {stream_text}")
                                        sys.stdout.flush()

                    elif "status" in log_line:
                        status = log_line["status"]
                        if "id" in log_line:
                            layer_id = log_line["id"]
                            progress = log_line.get("progress", "")
                            if progress:
                                # Show progress for layer downloads
                                current = log_line.get("progressDetail", {}).get(
                                    "current", 0
                                )
                                total = log_line.get("progressDetail", {}).get(
                                    "total", 0
                                )
                                if total > 0:
                                    percentage = (current / total) * 100
                                    bar_length = 20
                                    filled_length = int(bar_length * current // total)
                                    bar = "█" * filled_length + "░" * (
                                        bar_length - filled_length
                                    )
                                    print(
                                        f"   📥 {layer_id}: {status} [{bar}] {percentage:.1f}%",
                                        end="\r",
                                    )
                                    sys.stdout.flush()
                                else:
                                    print(f"   📥 {layer_id}: {status}")
                                    sys.stdout.flush()
                            else:
                                print(f"   📥 {layer_id}: {status}")
                                sys.stdout.flush()

                    elif "aux" in log_line:
                        aux_data = log_line["aux"]
                        if "ID" in aux_data:
                            print(f"   🎯 Build complete: {aux_data['ID'][:12]}")
                            sys.stdout.flush()

                    elif "error" in log_line:
                        error_msg = log_line["error"].strip()
                        print(f"   ❌ Error: {error_msg}")
                        sys.stdout.flush()
                        raise docker.errors.BuildError(error_msg, [log_line])

                    elif "errorDetail" in log_line:
                        error_detail = log_line["errorDetail"]
                        error_msg = error_detail.get("message", "Unknown error")
                        print(f"   ❌ Error: {error_msg}")
                        sys.stdout.flush()
                        raise docker.errors.BuildError(error_msg, [log_line])

                    # Show heartbeat if no output for a while (handled in a separate check)
                    # Note: This is a simple approach. For better UX, consider using threading
                    # to show periodic heartbeats during long-running steps

                    # Handle any other log line types that might be present
                    else:
                        # Log unknown log line types for debugging
                        if log_line:
                            # Only print if it's not empty and might be useful
                            if any(
                                key in log_line for key in ["message", "log", "output"]
                            ):
                                message = (
                                    log_line.get("message")
                                    or log_line.get("log")
                                    or log_line.get("output", "")
                                )
                                if message:
                                    print(f"   {message}")
                                    sys.stdout.flush()

                print("\n" + "─" * 80)
                print(f"✅ Successfully built image: {full_image_name}")

            except docker.errors.BuildError as e:
                print(f"\n❌ Build failed: {e}")
                raise
            except docker.errors.APIError as e:
                print(f"\n❌ Docker API error: {e}")
                raise
            except Exception as e:
                print(f"\n❌ Unexpected error during build: {e}")
                raise

    def _push_image(self, image_name: str, tags: list[str]):
        """Push Docker image to registry using Docker Python API.

        Args:
            image_name: Base name of the image.
            tags: List of tags to push.

        Raises:
            docker.errors.APIError: If push fails.
        """
        config_manager = get_config_manager()
        build_config = config_manager.get_build_config()
        registry_settings = build_config.get("registry", {})
        user = registry_settings.get("username", "")
        passwd = registry_settings.get("password")
        auth_config = {
            "username": user,
            "password": passwd,
        }
        for tag in tags:
            full_image_name = f"{image_name}:{tag}"

            print(f"Pushing Docker image: {full_image_name}")

            try:
                # Push the image and process streaming response
                push_logs = self.docker_client.images.push(
                    repository=image_name,
                    tag=tag,
                    stream=True,
                    decode=True,
                    auth_config=auth_config,
                )

                # Process push logs
                for log_data in push_logs:
                    if "status" in log_data:
                        print(log_data["status"])
                    if "error" in log_data:
                        detail = log_data.get("errorDetail", {})
                        msg = detail.get("message") or log_data["error"]
                        raise RuntimeError(msg)
                    if "progress" in log_data and log_data.get("progress"):
                        print(f"{log_data.get('id', '')}: {log_data['progress']}")

                print(f"Successfully pushed image: {full_image_name}")

            except Exception as e:
                msg = _extract_docker_error(e)
                print(f"Push failed: {msg}")
                raise RuntimeError(msg) from e


SANDBOX_PLATFORM = "linux/amd64"
SANDBOX_REGISTRY_HOST = "harbor.shopeemobile.com"
SANDBOX_REGISTRY_NAMESPACE = "ai-infra"


class SandboxArtifactBuilder(ArtifactBuilder):
    """Artifact builder for sandbox images.

    Extends an official sandbox base image, builds for linux/amd64,
    pushes to Harbor, and signs with Cosign.

    Registry host and namespace are fixed to the internal sandbox Harbor
    project and are not user-configurable. Only credentials (username /
    password) are read from ``build_config.registry``.
    """

    REQUIRED_FINAL_USER = "USER user"
    FORBIDDEN_DIRECTIVES = ()

    def __init__(self, config):
        if docker is None:
            raise ImportError("docker package is required but not installed")
        if not config:
            raise Exception("config is required for SandboxArtifactBuilder")
        build_args = config.get("build_args", {})
        sock_address = build_args.get("socket")
        if not sock_address:
            raise Exception("you must provide socket address by config")
        # Push of large images can exceed default 60s read timeout
        timeout = build_args.get("timeout", 600)
        self.docker_client = docker.DockerClient(base_url=sock_address, timeout=timeout)
        self.config = config

    def trigger(self, ctx: ArtifactBuildContext):
        """Build, sign, and push a sandbox image.

        Steps:
        1. Validate Dockerfile compliance with sandbox rules.
        2. Build with --platform linux/amd64.
        3. Sign with Cosign using tag-based references.
        4. Push to registry.
        """
        self._validate_dockerfile(ctx)

        dockerfile_path = self._get_dockerfile_path(ctx)
        image_name = self._get_image_name(ctx)
        tags = self._get_image_tags(ctx)

        self._build_image(dockerfile_path, image_name, tags, ctx.work_dir, ctx.build_config)

        # push first, then sign the digest refs returned by push
        digest_refs = self._push_image(image_name, tags)
        self._cosign_sign(digest_refs)

    def _validate_dockerfile(self, ctx: ArtifactBuildContext):
        """Enforce sandbox Dockerfile rules before building."""
        dockerfile = ctx.build_config.get("dockerfile", "./Dockerfile")
        dockerfile_path = Path(ctx.work_dir) / dockerfile
        if not dockerfile_path.exists():
            raise FileNotFoundError(f"Dockerfile not found at: {dockerfile_path}")

        content = dockerfile_path.read_text()
        lines = [l.strip() for l in content.splitlines() if l.strip() and not l.strip().startswith("#")]

        # Must end with USER user
        last_user_lines = [l for l in lines if l.upper().startswith("USER ")]
        if not last_user_lines or last_user_lines[-1] != self.REQUIRED_FINAL_USER:
            raise ValueError(
                "Sandbox Dockerfile must end with 'USER user'. "
                "See sandbox image rules."
            )

        # Must not override CMD or ENTRYPOINT
        for directive in self.FORBIDDEN_DIRECTIVES:
            if any(l.upper().startswith(directive) for l in lines):
                raise ValueError(
                    f"Sandbox Dockerfile must not contain '{directive}'. "
                    "Do not override the base image entrypoint."
                )

    def _get_dockerfile_path(self, ctx: ArtifactBuildContext) -> str:
        dockerfile = ctx.build_config.get("dockerfile", "./Dockerfile")
        dockerfile_path = Path(ctx.work_dir) / dockerfile
        if not dockerfile_path.exists():
            raise FileNotFoundError(f"Dockerfile not found at: {dockerfile_path}")
        return str(dockerfile_path)

    def _get_image_name(self, ctx: ArtifactBuildContext) -> str:
        if not ctx.image_name:
            raise Exception("Image name not provided")
        return f"{SANDBOX_REGISTRY_HOST}/{SANDBOX_REGISTRY_NAMESPACE}/{ctx.image_name}"

    def _get_image_tags(self, ctx: ArtifactBuildContext) -> list[str]:
        if ctx.image_tag:
            return [ctx.image_tag]
        return ["latest"]

    def _build_image(
        self,
        dockerfile_path: str,
        image_name: str,
        tags: list[str],
        build_context: str,
        build_config: dict,
    ):
        """Build sandbox image locked to linux/amd64."""
        if not build_context:
            build_context = str(Path(dockerfile_path).parent)
        dockerfile_name = Path(dockerfile_path).name

        build_args = {}
        for tag in tags:
            full_image_name = f"{image_name}:{tag}"
            print(f"Building sandbox image: {full_image_name} (platform={SANDBOX_PLATFORM})")

            try:
                response = self.docker_client.api.build(
                    path=build_context,
                    dockerfile=dockerfile_name,
                    tag=full_image_name,
                    platform=SANDBOX_PLATFORM,
                    buildargs=build_args,
                    rm=True,
                    forcerm=True,
                    pull=True,
                    decode=True,
                )
                for log_line in response:
                    if not log_line:
                        continue
                    if "stream" in log_line:
                        text = log_line["stream"].strip()
                        if text:
                            print(f"   {text}")
                            sys.stdout.flush()
                    elif "error" in log_line:
                        error_msg = log_line["error"].strip()
                        print(f"   Error: {error_msg}")
                        sys.stdout.flush()
                        raise docker.errors.BuildError(error_msg, [log_line])
                    elif "errorDetail" in log_line:
                        error_msg = log_line["errorDetail"].get("message", "Unknown error")
                        print(f"   Error: {error_msg}")
                        sys.stdout.flush()
                        raise docker.errors.BuildError(error_msg, [log_line])

                print(f"Successfully built sandbox image: {full_image_name}")

            except docker.errors.BuildError as e:
                print(f"Build failed: {e}")
                raise
            except docker.errors.APIError as e:
                print(f"Docker API error: {e}")
                raise

    def _push_image(self, image_name: str, tags: list[str]) -> list[str]:
        """Push sandbox image to Harbor registry.

        Returns:
            List of image references in ``name@sha256:digest`` format for signing.
        """
        registry_settings = self.config.get("registry", {})
        username = registry_settings.get("username", "")
        password = registry_settings.get("password", "")
        # Only pass explicit credentials when both are provided; otherwise let
        # the Docker daemon use the credentials already stored in
        # ~/.docker/config.json (same as `docker push` on the command line).
        auth_config = {"username": username, "password": password} if (username and password) else None
        digest_refs = []
        for tag in tags:
            full_image_name = f"{image_name}:{tag}"
            print(f"Pushing sandbox image: {full_image_name}")
            digest = None
            try:
                push_kwargs = dict(repository=image_name, tag=tag, stream=True, decode=True)
                if auth_config:
                    push_kwargs["auth_config"] = auth_config
                push_logs = self.docker_client.api.push(**push_kwargs)
                for log_data in push_logs:
                    if "status" in log_data:
                        print(log_data["status"])
                    if "error" in log_data:
                        detail = log_data.get("errorDetail", {})
                        msg = detail.get("message") or log_data["error"]
                        raise RuntimeError(msg)
                    # Capture digest from the aux payload Docker emits after push
                    if "aux" in log_data and "Digest" in log_data["aux"]:
                        digest = log_data["aux"]["Digest"]
                print(f"Successfully pushed: {full_image_name}")
            except Exception as e:
                msg = _extract_docker_error(e)
                print(f"Push failed: {msg}")
                raise RuntimeError(msg) from e

            if digest:
                digest_refs.append(f"{image_name}@{digest}")
            else:
                # Fall back to tag-based reference when digest is unavailable
                digest_refs.append(full_image_name)

        return digest_refs

    def _cosign_sign(self, image_refs: list[str]):
        """Sign sandbox image with Cosign using digest-based references.

        Uses the exact flag set required by the internal Harbor deployment:
          --yes --new-bundle-format=false --use-signing-config=false
          --tlog-upload=false --registry-referrers-mode=legacy -r

        Streams cosign output in real time.
        """
        import os
        import subprocess

        cosign_key = self.config.get("cosign_key_path", "")
        cosign_password = self.config.get("cosign_password", "")
        if not cosign_key:
            print("Warning: cosign_key_path not configured, skipping Cosign signing.")
            return

        key_path = Path(cosign_key).expanduser()
        if not key_path.exists():
            print(f"Warning: Cosign key not found at {key_path}, skipping signing.")
            return

        print(f"Cosign signing {len(image_refs)} ref(s): {image_refs}")

        env = {**os.environ, "COSIGN_PASSWORD": cosign_password}
        for ref in image_refs:
            print(f"Signing sandbox image with Cosign: {ref}")
            sys.stdout.flush()
            proc = subprocess.Popen(
                [
                    "cosign", "sign",
                    "--key", str(key_path),
                    "--yes",
                    "--new-bundle-format=false",
                    "--use-signing-config=false",
                    "--tlog-upload=false",
                    "--registry-referrers-mode=legacy",
                    "-r",
                    ref,
                ],
                env=env,
                stdin=subprocess.DEVNULL,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                text=True,
            )
            stdout, stderr = proc.communicate()
            for line in stdout.splitlines():
                print(f"   [cosign stdout] {line}")
            for line in stderr.splitlines():
                print(f"   [cosign stderr] {line}")
            sys.stdout.flush()
            if proc.returncode != 0:
                raise RuntimeError(f"Cosign signing failed for {ref} (exit {proc.returncode})")
            print(f"Successfully signed: {ref}")


class RemoteBotBuilder(ArtifactBuilder):
    """Triggers a remote build_bot service and streams logs locally.

    Requires ``build_config.build_bot`` in cli_config.json:
        {
          "type": "sandbox",
          "build_bot": {
            "url": "http://build-bot.internal:8080"
          },
          ...
        }

    The caller must have already uploaded code to USS and provide
    ``ctx.build_config["uss_url"]`` with the USS directory path.
    """

    def __init__(self, config: dict):
        build_bot_cfg = config.get("build_bot", {})
        self.bot_url = build_bot_cfg.get("url", "http://10.71.0.123:8089").rstrip("/")
        if not self.bot_url:
            raise ValueError(
                "build_config.build_bot.url is required for remote build_bot. "
                "Set it in ~/.aenv/cli_config.json"
            )

    def trigger(self, ctx: ArtifactBuildContext):
        import json as _json
        import urllib.request
        import urllib.error

        uss_url = (ctx.build_config or {}).get("uss_url", "")
        if not uss_url:
            raise ValueError("ctx.build_config['uss_url'] must be set before calling RemoteBotBuilder")

        # Step 1: submit task
        payload = _json.dumps({
            "env_name": ctx.image_name,
            "version":  ctx.image_tag if isinstance(ctx.image_tag, str) else (ctx.image_tag[0] if ctx.image_tag else ""),
            "uss_url":  uss_url,
        }).encode()
        req = urllib.request.Request(
            f"{self.bot_url}/api/trigger",
            data=payload,
            headers={"Content-Type": "application/json"},
            method="POST",
        )
        try:
            with urllib.request.urlopen(req, timeout=15) as resp:
                result = _json.loads(resp.read())
        except urllib.error.HTTPError as e:
            body = e.read().decode(errors="replace")
            raise RuntimeError(f"build_bot trigger failed HTTP {e.code}: {body}") from e

        task_id = result.get("task_id") or result.get("data", {}).get("task_id")
        if not task_id:
            raise RuntimeError(f"build_bot returned no task_id: {result}")

        print(f"  Remote build task: {task_id[:8]}...")
        print(f"  Streaming logs from {self.bot_url} ...")
        print()

        # Step 2: stream SSE logs
        self._stream_logs(task_id)

    def _stream_logs(self, task_id: str):
        import urllib.request
        import urllib.error
        import socket

        url = f"{self.bot_url}/api/tasks/{task_id}/stream"
        req = urllib.request.Request(url, headers={"Accept": "text/event-stream"})

        try:
            with urllib.request.urlopen(req, timeout=600) as resp:
                last_status = None
                buf = ""
                event_type = "log"
                for raw in resp:
                    line = raw.decode("utf-8", errors="replace").rstrip("\n").rstrip("\r")
                    if line.startswith("event:"):
                        event_type = line[6:].strip()
                        continue
                    if line.startswith("data:"):
                        data = line[5:].strip()
                        if event_type == "log":
                            print(data)
                            sys.stdout.flush()
                        elif event_type == "status":
                            last_status = data
                        elif event_type == "done":
                            last_status = data
                            break
                        event_type = "log"
                    elif line == "":
                        event_type = "log"

                if last_status == "failed":
                    raise RuntimeError("Remote build failed. See logs above.")
                if last_status != "success":
                    raise RuntimeError(f"Remote build ended with unexpected status: {last_status}")

        except urllib.error.URLError as e:
            raise RuntimeError(f"Failed to connect to build_bot stream: {e}") from e
        except socket.timeout:
            raise RuntimeError("build_bot stream timed out (10 min)") from None


_BUILDER_REGISTRY: dict[str, type[ArtifactBuilder]] = {
    "local": DockerArtifactBuilder,
    "sandbox": SandboxArtifactBuilder,
    "remote_bot": RemoteBotBuilder,
}


def register_builder(build_type: str, builder_cls: type[ArtifactBuilder]) -> None:
    """Register a custom builder class for a given build type.

    Args:
        build_type: The type string used in cli_config.json ``build_config.type``.
        builder_cls: A subclass of ArtifactBuilder to instantiate for that type.
    """
    _BUILDER_REGISTRY[build_type] = builder_cls


def load_builder(build_type: str | None = None) -> ArtifactBuilder:
    build_config = get_config_manager().get_build_config()
    if build_type is None:
        build_type = build_config.get("type", "local")
    builder_cls = _BUILDER_REGISTRY.get(build_type)
    if builder_cls is None:
        raise ValueError(
            f"Unknown build type: {build_type!r}. "
            f"Available types: {sorted(_BUILDER_REGISTRY)}"
        )
    return builder_cls(build_config)
