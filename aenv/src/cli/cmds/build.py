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

import json
import os
import time
from pathlib import Path
from typing import Any, Dict

import click
from rich.console import Console
from rich.panel import Panel
from rich.progress import (
    BarColumn,
    Progress,
    SpinnerColumn,
    TaskProgressColumn,
    TextColumn,
    TimeElapsedColumn,
    TimeRemainingColumn,
)
from rich.table import Table

from cli.cmds.common import Config, pass_config
from cli.extends.artifacts.artifacts_builder import (
    ArtifactBuildContext,
    load_builder,
)
from cli.extends.storage.storage_manager import StorageContext, load_storage
from cli.utils.build_codeurl_marker import record_remote_build_codeurl
from cli.utils.cli_config import get_config_manager
from aenv.build.core import BuildRequest
from aenv.daemon.client import forward_build_to_daemon


class BuildProgressTracker:
    """Real-time build progress tracker with rich UI components."""

    def __init__(self):
        self.console = None
        self.progress = Progress(
            SpinnerColumn(),
            TextColumn("[bold blue]{task.description}"),
            BarColumn(bar_width=40),
            TaskProgressColumn(),
            TimeElapsedColumn(),
            TimeRemainingColumn(),
            console=self.console,
        )

    def start_build(
        self, image_name: str, tag: str, platform: str, build_type: str = "local"
    ) -> None:
        """Start the build process with progress display."""
        self.console.print(
            Panel(
                f"[bold green]Starting Docker Build[/bold green]\n"
                f"Image: [cyan]{image_name}[/cyan]\n"
                f"Tags: [yellow]{tag}[/yellow]\n"
                f"Platform: [yellow]{platform}[/yellow]\n"
                f"Build Type: [magenta]{build_type}[/magenta]",
                title="Build Information",
                border_style="green",
            )
        )

    def update_stage(self, stage: str, status: str, progress: float = 0.0) -> None:
        """Update build stage with progress."""
        self.console.print(
            f"[dim]{stage}[/dim]: [bold]{status}[/bold] ({progress:.1f}%)"
        )

    def log_message(self, message: str, style: str = "info") -> None:
        """Log a message with appropriate styling."""
        styles = {
            "info": "[blue]ℹ[/blue]",
            "success": "[green]✓[/green]",
            "warning": "[yellow]⚠[/yellow]",
            "error": "[red]✗[/red]",
        }
        prefix = styles.get(style, "[blue]ℹ[/blue]")
        self.console.print(f"{prefix} {message}")

    def show_build_summary(
        self, image_name: str, tag: str, duration: float, build_type: str = "local"
    ) -> None:
        """Display build summary."""
        table = Table(
            title="Build Summary", show_header=True, header_style="bold magenta"
        )
        table.add_column("Property", style="cyan")
        table.add_column("Value", style="green")

        table.add_row("Image Name", image_name)
        table.add_row("Tags", tag)
        table.add_row("Build Type", build_type)
        table.add_row("Duration", f"{duration:.2f}s")
        table.add_row("Status", "[bold green]SUCCESS[/bold green]")

        self.console.print(table)


@click.command()
@click.option(
    "--work-dir",
    "-w",
    type=click.Path(exists=True, file_okay=False, dir_okay=True),
    default=".",
    help="Docker build context directory (defaults to current directory)",
)
@click.option("--image-name", "-n", type=str, help="Name for the Docker image")
@click.option(
    "--image-tag",
    "-t",
    type=str,
    multiple=True,
    help="Tags for the Docker image (can be used multiple times)",
)
@click.option("--registry", "-r", type=str, help="Docker registry URL")
@click.option("--namespace", "-s", type=str, help="Namespace for the Docker image")
@click.option(
    "--push/--no-push", default=False, help="Push image to registry after build"
)
@click.option("--platform", "-p", type=str, help="Platform for the Docker image")
@click.option(
    "--dockerfile",
    "-f",
    type=str,
    help="Path to the Dockerfile (relative to work-dir, defaults to Dockerfile)",
)
@click.option(
    "--type",
    "build_type_override",
    type=click.Choice(["local", "remote"]),
    default=None,
    help="Override build type (local or remote). Takes highest precedence over config files.",
)
@click.option(
    "--remove-after-push",
    is_flag=True,
    default=False,
    help="Remove local image after it has been pushed to the registry.",
)
@pass_config
def build(
    cfg: Config,
    work_dir,
    image_name,
    image_tag,
    registry,
    namespace,
    platform,
    push,
    dockerfile,
    build_type_override,
    remove_after_push,
):
    """
    Build Docker images with real-time progress display.

    This command builds Docker images from your project and provides
    real-time progress updates with beautiful UI components.

    Examples:
        aenv build
        aenv build --image-name myapp --image-tag v1.0
        aenv build --work-dir ./myproject --registry myregistry.com
        aenv build --work-dir ./build --dockerfile ./Dockerfile.prod
    """
    console = cfg.console.console() if cfg.console else Console()
    # config.json must be in current directory, not work-dir
    env_build_config = _load_env_config()

    # Get build configuration from CLI config
    config_manager = get_config_manager()
    config_path = config_manager.config_path
    build_config = config_manager.get_build_config().copy()

    # --type flag takes highest precedence, then project config.json, then cli_config
    build_type = (
        build_type_override
        or env_build_config.get("buildConfig", {}).get("type")
        or build_config.get("type", "local")
    )

    # Initialize build context
    work_path = Path(work_dir).resolve()
    if not work_path.exists():
        console.print(f"[red]Error: Working directory {work_path} does not exist[/red]")
        raise click.Abort()

    custom_build_config = env_build_config.get("buildConfig", {})
    if image_name is None:
        image_name = custom_build_config.get("image_name", "")
        if not image_name:
            image_name = env_build_config.get("name")
    if not image_tag:
        image_tag = custom_build_config.get("image_tag")
        if not image_tag:
            image_tag = env_build_config.get("version")
    if not image_name or not image_tag:
        console.print("[red]Error: Image name or tag is not configured[/red]")
        raise click.Abort()

    # ── Remote build_bot path ──────────────────────────────────────────────────
    # build_type "remote": upload source to USS then delegate to the remote
    # build_bot service; no local Docker daemon required.
    if build_type == "remote":
        request = BuildRequest(
            config_dir=str(Path(".").resolve()),
            work_dir=str(work_path),
            image_name=image_name,
            image_tag=(
                image_tag
                if isinstance(image_tag, str)
                else (image_tag[0] if image_tag else "")
            ),
            build_type=build_type,
            build_config=build_config,
            env_build_config=env_build_config,
            push=push,
        )
        if _should_use_daemon():
            try:
                result = forward_build_to_daemon(request, console)
            except Exception as e:
                console.print(f"[red]Daemon build failed: {e}[/red]")
                raise click.Abort() from e
            result_image = result.get("image", "")
            if result_image:
                _refresh_env_artifact(env_build_config, result_image)
                if _is_mutable_image_ref(result_image):
                    console.print(
                        "[yellow]Warning: daemon returned a mutable image tag; "
                        "same-version rebuilds may still hit sandbox runtime cache.[/yellow]"
                    )
            console.print(
                Panel(
                    f"[bold green]Build completed successfully![/bold green]\n"
                    f"Image: [cyan]{result_image}[/cyan]\n"
                    f"Tags: [yellow]{request.image_tag}[/yellow]\n"
                    f"Build Type: [magenta]remote[/magenta]\n"
                    f"Duration: [magenta]{float(result.get('duration', 0.0)):.2f}s[/magenta]",
                    title="Build Complete",
                    border_style="green",
                )
            )
            return
        _run_remote_bot_build(
            console=console,
            work_path=work_path,
            image_name=image_name,
            image_tag=image_tag,
            build_config=build_config,
            env_build_config=env_build_config,
            push=push,
        )
        return
    # ──────────────────────────────────────────────────────────────────────────

    # Local build path: check docker socket exists
    docker_sock = build_config.get("build_args", {}).get("socket", "")
    docker_sock_path = docker_sock.removeprefix("unix://")
    docker_sock_idx = Path(docker_sock_path)
    if not docker_sock_idx.exists():
        console.print(
            f"[red]Error: Docker socket {docker_sock_idx} specified in config {config_path} does not exist[/red]"
        )
        raise click.Abort()

    if not platform:
        platform = "linux/amd64"

    registry_settings = build_config.get("registry", {})
    if registry is None:
        registry = registry_settings.get("host", "docker.io")
    if not namespace:
        namespace = registry_settings.get("namespace", "")
    full_image = f"{image_name}:{image_tag}"
    if namespace:
        full_image = f"{namespace}/{full_image}"
    if registry:
        full_image = f"{registry}/{full_image}"

    user = registry_settings.get("username", "")
    password = registry_settings.get("password", "")
    if push:
        if not user or not password:
            warn_text = f"""Warning: Your provided username or password in config:{config_path} is invalid.
             Push may fail due to authentication issues.!"""
            console.print(warn_text, style="bold yellow")

    # Set dockerfile path: if specified use it, otherwise default to work-dir/Dockerfile
    if dockerfile:
        build_config["dockerfile"] = dockerfile
    else:
        # Default to Dockerfile in work-dir
        build_config["dockerfile"] = "Dockerfile"

    # Create build context
    ctx = ArtifactBuildContext(
        work_dir=str(work_path),
        image_name=image_name,
        image_tag=image_tag,
        registry=registry,
        build_config=build_config,
        push_required=push,
        namespace=namespace,
        platform=platform,
        remove_after_push=remove_after_push,
    )

    # Initialize progress tracker
    tracker = BuildProgressTracker()
    tracker.console = console

    # Display build information
    tracker.start_build(image_name, image_tag, platform, build_type)
    artifact_ref = full_image

    # Create progress display
    with Progress(
        SpinnerColumn(),
        TextColumn("[bold blue]{task.description}"),
        BarColumn(bar_width=40),
        TaskProgressColumn(),
        TimeElapsedColumn(),
        console=console,
    ) as progress:

        # Build stages
        stages = [
            "Loading build configuration",
            "Building Docker image",
        ]
        if push:
            ctx.push_required = True
        tasks = []
        for stage in stages:
            task = progress.add_task(stage, total=100)
            tasks.append((task, stage))

        start_time = time.time()

        try:
            # Initialize Docker builder
            builder = load_builder(build_type)

            # Stage 1: Load build configuration
            task, stage = tasks[0]
            progress.update(task, description=f"[cyan]{stage}[/cyan]")
            if cfg.verbose:
                tracker.log_message(f"Loading build config from {work_path}")
            progress.update(task, completed=100)

            # Stage 2: Build Docker image
            task, stage = tasks[1]
            progress.update(task, description=f"[cyan]{stage}[/cyan]")
            with console.status("[bold green]Building Docker image..."):
                try:
                    builder.trigger(ctx)
                    artifact_ref = _artifact_ref_after_build(
                        builder, full_image, image_tag, push, console
                    )
                    if cfg.verbose:
                        tracker.log_message(
                            "Docker image built successfully", "success"
                        )
                except Exception as e:
                    console.print(f"[red]Build failed: {e}[/red]")
                    raise
            progress.update(task, completed=100)

            # Calculate duration
            duration = time.time() - start_time

            # Display success summary
            console.print(
                Panel(
                    f"[bold green]Build completed successfully![/bold green]\n"
                    f"Image: [cyan]{artifact_ref}[/cyan]\n"
                    f"Tags: [yellow]{image_tag}[/yellow]\n"
                    f"Build Type: [magenta]{build_type}[/magenta]\n"
                    f"Duration: [magenta]{duration:.2f}s[/magenta]",
                    title="Build Complete",
                    border_style="green",
                )
            )

            tracker.show_build_summary(artifact_ref, image_tag, duration, build_type)

        except Exception as e:
            console.print(
                Panel(
                    f"[bold red]Build failed[/bold red]\n{str(e)}",
                    title="Build Error",
                    border_style="red",
                )
            )
            raise click.Abort()

    # config.json is always in current directory
    _refresh_env_artifact(env_build_config, artifact_ref)


def _load_env_config() -> Dict[str, Any]:
    """Load build configuration from config.json in current directory.

    Returns:
        Dictionary containing build configuration.

    Raises:
        click.Abort: If config.json is not found in current directory.
    """
    # config.json must be in current working directory
    config_path = Path(".").resolve() / "config.json"
    if not config_path.exists():
        raise click.Abort("config.json does not exist in current directory")

    with open(config_path, "r") as f:
        config = json.load(f)

    return config


def _save_env_config(env_config):
    """Write env_config back to config.json in current directory."""
    config_path = Path(".").resolve() / "config.json"
    if not config_path.exists():
        raise click.Abort("config.json does not exist in current directory")
    with open(config_path, "w+") as f:
        f.write(json.dumps(env_config, indent=4))


def _refresh_env_artifact(env_config, artifact):
    """Refresh build configuration to config.json in current directory.

    Args:
        env_config: Environment configs.
        artifact: Current build.
    """
    # config.json is always in current directory
    config_path = Path(".").resolve() / "config.json"
    if not config_path.exists():
        raise click.Abort("config.json does not exist in current directory")

    with open(config_path, "w+") as f:
        artifacts = env_config.setdefault("artifacts", [])
        image_exist_flag = False
        for arti in artifacts:
            arti_type = arti.get("type")
            if arti_type != "image":
                continue
            arti["content"] = artifact
            image_exist_flag = True
        if not image_exist_flag:
            artifacts.append({"type": "image", "content": artifact})
        f.write(json.dumps(env_config, indent=4))


def _artifact_ref_after_build(builder, tag_ref, tag, pushed, console):
    """Prefer a digest ref captured from a successful push over the mutable tag."""
    digest_refs = getattr(builder, "pushed_digest_refs", {}) or {}
    digest_ref = digest_refs.get(tag)
    if not digest_ref and len(digest_refs) == 1:
        digest_ref = next(iter(digest_refs.values()))
    if digest_ref:
        return digest_ref
    if pushed:
        console.print(
            "[yellow]Warning: pushed image digest could not be resolved; "
            "config.json will keep the mutable tag, which may be cached by the sandbox runtime.[/yellow]"
        )
    return tag_ref


def _is_mutable_image_ref(image_ref):
    if not isinstance(image_ref, str) or not image_ref or "@" in image_ref:
        return False
    return ":" in image_ref.rsplit("/", 1)[-1]


def _run_remote_bot_build(
    console,
    work_path,
    image_name,
    image_tag,
    build_config,
    env_build_config,
    push=False,
):
    """Upload source to USS then trigger remote build_bot and stream logs.

    This is the remote build path: no local Docker required.
    """
    from cli.extends.artifacts.artifacts_builder import (
        ArtifactBuildContext,
        RemoteArtifactBuilder,
        SANDBOX_PLATFORM,
        SANDBOX_REGISTRY_HOST,
        SANDBOX_REGISTRY_NAMESPACE,
    )

    tag = (
        image_tag if isinstance(image_tag, str) else (image_tag[0] if image_tag else "")
    )
    full_image = (
        f"{SANDBOX_REGISTRY_HOST}/{SANDBOX_REGISTRY_NAMESPACE}/{image_name}:{tag}"
    )

    console.print(
        Panel(
            f"[bold green]Starting Docker Build[/bold green]\n"
            f"Image: [cyan]{image_name}[/cyan]\n"
            f"Tags: [yellow]{tag}[/yellow]\n"
            f"Platform: [yellow]{SANDBOX_PLATFORM}[/yellow]\n"
            f"Build Type: [magenta]remote[/magenta]",
            title="Build Information",
            border_style="green",
        )
    )
    console.print(
        f"[dim]build_bot:[/dim] "
        f"{build_config.get('build_bot', {}).get('url') or RemoteArtifactBuilder.default_bot_url()}"
    )
    console.print()

    # Step 1: upload source to USS
    console.print("[bold]Step 1/2[/bold]  Uploading source to USS ...")
    storage = load_storage()
    ctx_upload = StorageContext(
        src_url=str(work_path),
        infos={"name": image_name, "version": tag},
    )
    result = storage.upload(ctx_upload)
    if not result.state:
        console.print("[red]Upload failed[/red]")
        raise click.Abort()
    uss_url = result.dest_url
    console.print(f"[green]Uploaded:[/green] {uss_url}")
    # Persist the USS URL into config.json so `aenv push` can reuse it
    env_build_config["codeUrl"] = uss_url
    _save_env_config(env_build_config)
    record_remote_build_codeurl(str(work_path), image_name, tag, uss_url)
    console.print()

    # Step 2: trigger remote build and stream logs
    console.print("[bold]Step 2/2[/bold]  Building remotely ...")
    build_config = build_config.copy()
    build_config["uss_url"] = uss_url

    bot_ctx = ArtifactBuildContext(
        work_dir=str(work_path),
        image_name=image_name,
        image_tag=tag,
        registry=SANDBOX_REGISTRY_HOST,
        namespace=SANDBOX_REGISTRY_NAMESPACE,
        platform=SANDBOX_PLATFORM,
        build_config=build_config,
        push_required=push,
    )
    start_time = time.time()
    bot_builder = RemoteArtifactBuilder(build_config)
    try:
        bot_builder.trigger(bot_ctx)
    except RuntimeError as e:
        console.print(f"\n[red]Remote build failed:[/red] {e}")
        raise click.Abort() from e

    duration = time.time() - start_time
    artifact_ref = _artifact_ref_after_build(
        bot_builder, full_image, tag, push, console
    )
    console.print(
        Panel(
            f"[bold green]Build completed successfully![/bold green]\n"
            f"Image: [cyan]{artifact_ref}[/cyan]\n"
            f"Tags: [yellow]{tag}[/yellow]\n"
            f"Build Type: [magenta]remote[/magenta]\n"
            f"Duration: [magenta]{duration:.2f}s[/magenta]",
            title="Build Complete",
            border_style="green",
        )
    )
    tracker = BuildProgressTracker()
    tracker.console = console
    tracker.show_build_summary(artifact_ref, tag, duration, "remote")
    _refresh_env_artifact(env_build_config, artifact_ref)


def _should_use_daemon() -> bool:
    value = os.environ.get("AENV_DAEMON", "1").strip().lower()
    return value not in {"0", "false", "no", "off"}
