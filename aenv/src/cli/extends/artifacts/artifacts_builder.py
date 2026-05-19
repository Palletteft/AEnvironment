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

import os
import re
import subprocess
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
    remove_after_push: Optional[bool] = False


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


_IMAGE_DIGEST_RE = re.compile(r"\bdigest:\s*(sha256:[0-9a-fA-F]{64})\b", re.IGNORECASE)


def parse_image_digest_from_text(text: str) -> str:
    """Return the pushed image digest from registry/build output, if present."""
    match = _IMAGE_DIGEST_RE.search(text or "")
    return match.group(1).lower() if match else ""


def image_ref_with_digest(image_ref: str, digest: str) -> str:
    """Replace a tag ref with a digest ref while preserving registry ports."""
    if not image_ref or not digest or "@" in image_ref:
        return image_ref
    last_slash = image_ref.rfind("/")
    last_colon = image_ref.rfind(":")
    repo = image_ref[:last_colon] if last_colon > last_slash else image_ref
    return f"{repo}@{digest}"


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
        self.config = config
        self.pushed_digest_refs: dict[str, str] = {}
        # Build backend selection: cli-buildkit uses `docker buildx build --push`,
        # which bypasses containerd CreateDiff during push.
        # Priority: env var > config field > default ("docker-py")
        self.build_backend = (
            os.environ.get("AENV_DOCKER_BUILD_BACKEND")
            or build_args.get("backend")
            or "docker-py"
        )

    def trigger(self, ctx: ArtifactBuildContext):
        """Trigger Docker image build and push operations.

        This method orchestrates the complete Docker image lifecycle:
        1. Parse build configuration
        2. Build Docker image from Dockerfile using Docker Python API
        3. Tag image with appropriate registry and tags
        4. Push image to registry using Docker Python API
        5. Sign pushed image with Cosign (if cosign_key_path is configured)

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

        if self.build_backend == "cli-buildkit":
            self._build_and_push_with_buildx(ctx)
            return

        self._build_image(dockerfile_path, image_name, ctx.platform, tags, ctx.work_dir)

        # Push the image to registry
        if ctx.push_required:
            self.pushed_digest_refs = self._push_image(image_name, tags)
            # Only attempt Cosign signing when a key is explicitly configured;
            # local dev machines typically don't have the signing key.
            if self.config.get("cosign_key_path"):
                image_refs = [f"{image_name}:{tag}" for tag in tags]
                self._cosign_sign(image_refs)
            if ctx.remove_after_push:
                self._remove_local_image(image_name, tags)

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

    def _push_image(self, image_name: str, tags: list[str]) -> dict[str, str]:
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
        passwd = registry_settings.get("password", "")
        # 只有 username 和 password 都非空时才显式传 auth_config，
        # 否则让 Docker 使用 ~/.docker/config.json 中的凭证
        auth_config = (
            {"username": user, "password": passwd} if user and passwd else None
        )
        digest_refs = {}
        for tag in tags:
            full_image_name = f"{image_name}:{tag}"
            digest = ""

            print(f"Pushing Docker image: {full_image_name}")

            try:
                # Push the image and process streaming response
                push_kwargs = dict(
                    repository=image_name, tag=tag, stream=True, decode=True
                )
                if auth_config:
                    push_kwargs["auth_config"] = auth_config
                push_logs = self.docker_client.images.push(**push_kwargs)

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
                    if "aux" in log_data:
                        aux_digest = (log_data.get("aux") or {}).get("Digest", "")
                        if aux_digest:
                            digest = aux_digest

                print(f"Successfully pushed image: {full_image_name}")
                if digest:
                    digest_ref = image_ref_with_digest(full_image_name, digest)
                    digest_refs[tag] = digest_ref
                    print(f"Pushed image digest: {digest_ref}")

            except Exception as e:
                msg = _extract_docker_error(e)
                print(f"Push failed: {msg}")
                raise RuntimeError(msg) from e
        return digest_refs

    def _build_and_push_with_buildx(self, ctx: ArtifactBuildContext):
        """Build and push using ``docker buildx build --push``.

        This entirely bypasses the docker-py SDK and containerd's CreateDiff
        during push. The image is assembled in BuildKit's content-addressed
        store and pushed directly to the registry — no local containerd
        snapshotter involvement.
        """
        dockerfile_path = self._get_dockerfile_path(ctx)
        image_name = self._get_image_name(ctx)
        tags = self._get_image_tags(ctx)

        cmd = [
            "docker", "buildx", "build",
            "--push",
        ]
        for tag in tags:
            cmd.extend(["-t", f"{image_name}:{tag}"])
        if ctx.platform:
            cmd.extend(["--platform", ctx.platform])
        cmd.extend(["-f", dockerfile_path, ctx.work_dir])

        print(f"🐳 Building + pushing via buildx: {image_name}:{tags}")
        print("─" * 80)
        sys.stdout.flush()

        proc = subprocess.Popen(
            cmd,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
            bufsize=1,
        )

        digest = ""
        for line in proc.stdout:
            print(line, end="")
            sys.stdout.flush()
            # buildx prints "digest: sha256:..." on stderr (captured in stdout
            # since we merged stderr into stdout).  Parse it for cosign.
            d = parse_image_digest_from_text(line)
            if d:
                digest = d

        retcode = proc.wait()
        print("─" * 80)
        if retcode != 0:
            raise RuntimeError(
                f"buildx build --push failed (exit {retcode})"
            )
        print(f"✅ Successfully built and pushed: {image_name}:{tags}")

        self.pushed_digest_refs = {}
        for tag in tags:
            ref = image_ref_with_digest(f"{image_name}:{tag}", digest)
            if ref:
                self.pushed_digest_refs[tag] = ref
                print(f"  Pushed image digest: {ref}")

    def _build_and_push_with_buildx(self, ctx: ArtifactBuildContext):
        """Build and push in one step using ``docker buildx build --push``.

        This bypasses containerd ``CreateDiff`` during push because BuildKit
        pushes layers directly from its content-addressed store, avoiding the
        overlayfs-mount-to-tar-diff path that fails under high concurrency.

        Steps:
        1. Spawn ``docker buildx build --push`` as a subprocess
        2. Stream stdout in real time
        3. Extract the pushed digest from buildx output
        4. Sign with cosign if configured
        5. Remove local image cache if requested
        """
        dockerfile_path = self._get_dockerfile_path(ctx)
        image_name = self._get_image_name(ctx)
        tags = self._get_image_tags(ctx)
        dockerfile_name = Path(dockerfile_path).name
        build_context = ctx.work_dir or str(Path(dockerfile_path).parent)

        for tag in tags:
            full_image_name = f"{image_name}:{tag}"
            print(f"🐳 Building and pushing (buildx) Docker image: {full_image_name}")
            print("─" * 80)

            cmd = [
                "docker", "buildx", "build", "--push",
                "-f", dockerfile_name,
                "-t", full_image_name,
            ]
            if ctx.platform:
                cmd.extend(["--platform", ctx.platform])
            cmd.append(build_context)

            last_digest = ""
            try:
                process = subprocess.Popen(
                    cmd,
                    stdout=subprocess.PIPE,
                    stderr=subprocess.STDOUT,
                    text=True,
                    bufsize=1,
                )

                for line in iter(process.stdout.readline, ""):
                    line_stripped = line.rstrip()
                    if line_stripped:
                        print(f"   {line_stripped}")
                        sys.stdout.flush()
                    d = parse_image_digest_from_text(line)
                    if d:
                        last_digest = d

                exit_code = process.wait()
                if exit_code != 0:
                    raise RuntimeError(
                        f"buildx build --push failed for {full_image_name} "
                        f"(exit {exit_code})"
                    )

                print("\n" + "─" * 80)
                print(f"✅ Successfully built and pushed image: {full_image_name}")

                if last_digest:
                    digest_ref = image_ref_with_digest(full_image_name, last_digest)
                    self.pushed_digest_refs[tag] = digest_ref
                    print(f"   📝 Pushed digest: {digest_ref}")

            except FileNotFoundError:
                raise RuntimeError(
                    "docker command not found. Ensure Docker is installed "
                    "and available in PATH."
                ) from None
            except Exception as e:
                print(f"\n❌ buildx build --push failed: {e}")
                raise

        # Cosign signing (same as the docker-py path)
        if ctx.push_required and self.config.get("cosign_key_path"):
            image_refs = [f"{image_name}:{tag}" for tag in tags]
            self._cosign_sign(image_refs)

        # Remove local cache if requested
        if ctx.remove_after_push:
            self._remove_local_image(image_name, tags)

    def _cosign_sign(self, image_refs: list[str]):
        """Sign image with Cosign using tag or digest references.

        Uses the exact flag set required by the internal Harbor deployment:
          --yes --new-bundle-format=false --use-signing-config=false
          --tlog-upload=false --registry-referrers-mode=legacy -r

        Skips silently if ``cosign_key_path`` is not configured or the key
        file does not exist. Streams cosign output in real time.
        """
        import os
        import subprocess

        cosign_key = self.config.get("cosign_key_path", "")
        cosign_password = self.config.get("cosign_password", "")
        key_path = Path(cosign_key).expanduser()
        if not key_path.exists():
            raise RuntimeError(f"Cosign key not found at {key_path}")

        print(f"Cosign signing {len(image_refs)} ref(s): {image_refs}")

        env = {**os.environ, "COSIGN_PASSWORD": cosign_password}
        for ref in image_refs:
            print(f"Signing image with Cosign: {ref}")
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

    def _remove_local_image(self, image_name: str, tags: list[str]):
        """Remove local Docker images after successful push to free up disk space.

        Args:
            image_name: Base name of the image (with registry/namespace).
            tags: List of tags to remove.
        """
        for tag in tags:
            full_image_name = f"{image_name}:{tag}"
            print(f"Removing local image: {full_image_name}")
            try:
                # noprune=True: only untag, don't attempt to delete the image ID.
                # This avoids "image has dependent child images" errors when child
                # images (e.g. intermediate build cache layers) still reference the
                # same image ID. The underlying image will be reclaimed by the
                # dangling-image prune below once all children are gone.
                self.docker_client.images.remove(full_image_name, force=False, noprune=True)
                print(f"Removed local image tag: {full_image_name}")
            except Exception as e:
                print(f"Warning: failed to remove local image {full_image_name}: {e}")

        # Prune dangling images (untagged + no dependents) to actually free disk space.
        try:
            result = self.docker_client.images.prune(filters={"dangling": True})
            deleted = result.get("ImagesDeleted") or []
            if deleted:
                reclaimed_mb = result.get("SpaceReclaimed", 0) // 1024 // 1024
                print(f"Pruned {len(deleted)} dangling image(s), reclaimed {reclaimed_mb} MB")
        except Exception as e:
            print(f"Warning: failed to prune dangling images: {e}")


SANDBOX_PLATFORM = "linux/amd64"
SANDBOX_REGISTRY_HOST = "harbor.shopeemobile.com"
SANDBOX_REGISTRY_NAMESPACE = "ai-infra"


class RemoteArtifactBuilder(ArtifactBuilder):
    """Triggers a remote build_bot service and streams logs locally.

    Uses the api-service build-bot proxy by default. Optional
    ``build_config.build_bot`` in cli_config.json can override the proxy base:
        {
          "type": "remote",
          "build_bot": {
            "url": "https://compass.llm.shopee.io/aenv-api-service/api/build-bot"
          },
          ...
        }

    The caller must have already uploaded code to USS and provide
    ``ctx.build_config["uss_url"]`` with the USS directory path.
    """

    DEFAULT_BOT_PATH = "api/build-bot"
    ROUTE_HEADER = "AEnv-BuildBot-Target"

    def __init__(self, config: dict):
        build_bot_cfg = config.get("build_bot", {})
        self.bot_url = (build_bot_cfg.get("url", "") or self.default_bot_url()).rstrip(
            "/"
        )
        self.route_target = ""
        self.config = config
        self.pushed_digest_refs: dict[str, str] = {}
        self._last_digest = ""

    @classmethod
    def default_bot_url(cls) -> str:
        from cli.utils.api_helpers import get_system_url

        return f"{get_system_url().rstrip('/')}/{cls.DEFAULT_BOT_PATH}"

    def _auth_headers(self) -> dict:
        from cli.utils.api_helpers import get_api_headers

        headers = get_api_headers()
        headers.pop("Content-Type", None)
        return headers

    def trigger(self, ctx: ArtifactBuildContext):
        import json as _json
        import urllib.request
        import urllib.error

        uss_url = (ctx.build_config or {}).get("uss_url", "")
        if not uss_url:
            raise ValueError(
                "ctx.build_config['uss_url'] must be set before calling RemoteBotBuilder"
            )

        # Step 1: submit task
        tag = (
            ctx.image_tag
            if isinstance(ctx.image_tag, str)
            else (ctx.image_tag[0] if ctx.image_tag else "")
        )
        payload = _json.dumps(
            {
                "env_name": ctx.image_name,
                "version": tag,
                "uss_url": uss_url,
            }
        ).encode()
        req = urllib.request.Request(
            f"{self.bot_url}/trigger",
            data=payload,
            headers={**self._auth_headers(), "Content-Type": "application/json"},
            method="POST",
        )
        try:
            with urllib.request.urlopen(req, timeout=15) as resp:
                self.route_target = resp.headers.get(self.ROUTE_HEADER, "")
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
        # Cosign signing is handled by the remote build_bot, which calls
        # `aenv build --push` (local type) on a machine that has docker and
        # the cosign key configured.
        self._last_digest = ""
        self._stream_logs(task_id)
        if self._last_digest:
            image_name = ctx.image_name
            if ctx.namespace:
                image_name = f"{ctx.namespace}/{image_name}"
            if ctx.registry:
                image_name = f"{ctx.registry}/{image_name}"
            self.pushed_digest_refs[tag] = image_ref_with_digest(
                f"{image_name}:{tag}", self._last_digest
            )
            print(f"  Pushed image digest: {self.pushed_digest_refs[tag]}")

    def _stream_logs(self, task_id: str):
        import urllib.request
        import urllib.error
        import socket

        url = f"{self.bot_url}/tasks/{task_id}/stream"
        headers = {**self._auth_headers(), "Accept": "text/event-stream"}
        if self.route_target:
            headers[self.ROUTE_HEADER] = self.route_target
        req = urllib.request.Request(url, headers=headers)

        try:
            with urllib.request.urlopen(req, timeout=600) as resp:
                last_status = None
                buf = ""
                event_type = "log"
                for raw in resp:
                    line = (
                        raw.decode("utf-8", errors="replace").rstrip("\n").rstrip("\r")
                    )
                    if line.startswith("event:"):
                        event_type = line[6:].strip()
                        continue
                    if line.startswith("data:"):
                        data = line[5:].strip()
                        if event_type == "log":
                            digest = parse_image_digest_from_text(data)
                            if digest:
                                self._last_digest = digest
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
                    raise RuntimeError(
                        f"Remote build ended with unexpected status: {last_status}"
                    )

        except urllib.error.URLError as e:
            raise RuntimeError(f"Failed to connect to build_bot stream: {e}") from e
        except socket.timeout:
            raise RuntimeError("build_bot stream timed out (10 min)") from None


_BUILDER_REGISTRY: dict[str, type[ArtifactBuilder]] = {
    "local": DockerArtifactBuilder,
    "remote": RemoteArtifactBuilder,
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
