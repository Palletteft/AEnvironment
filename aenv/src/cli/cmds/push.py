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
push command - Push current aenv project to remote backend aenv hub
"""
import json
import os

import click

from cli.client.aenv_hub_client import AEnvHubClient, AEnvHubError, EnvStatus
from cli.extends.storage.storage_manager import StorageContext, load_storage
from cli.utils.build_codeurl_marker import should_reuse_remote_build_codeurl


@click.command()
@click.option(
    "--work-dir",
    help="Specify aenv project root directory, defaults to current directory",
    default=os.getcwd(),
)
@click.option(
    "--dry-run",
    is_flag=True,
    help="Only display data to be pushed, do not actually push",
)
@click.option("--force", is_flag=True, help="Force overwrite existing environment")
@click.option("--version", "-v", help="Pointed aenv version")
@click.option("--tag", "-t", help="Git tag for GitLab release")
@click.option("--use-gitlab", is_flag=True, help="Push code to GitLab repository")
def push(work_dir, dry_run, force, version, tag, use_gitlab):
    """Push current aenv project to remote backend aenv hub

    Example:
        aenv push
    """
    config_file = f"{work_dir}/config.json"
    if not os.path.exists(config_file):
        click.echo("Please push in root directory", err=True)
        raise click.Abort()
    with open(config_file) as config:
        meta_data = json.load(config)

    env_name = meta_data["name"]
    version = version if version else meta_data["version"]
    meta_data["version"] = version

    hub_client = AEnvHubClient.load_client()

    # Auto-fill owner via whoami if not already set in config
    if not meta_data.get("owner"):
        username = hub_client.whoami()
        if username:
            meta_data["owner"] = username

    click.echo(
        f"Releasing aenv:{env_name}:{version} to remote aenv_hub",
        err=False,
    )
    exist = hub_client.check_env(name=env_name, version=version)
    if exist:
        click.echo(
            f"aenv:{env_name}:{version} already exists in remote aenv_hub", err=False
        )
        state = hub_client.state_environment(env_name, version)
        env_state = EnvStatus.parse_state(state)
        if env_state.running() and not force:
            click.echo("❌ Environment is being prepared, use --force to overwrite")
            raise click.Abort()
        _warn_mutable_image_artifacts(meta_data)

    # Default push uploads current source. Only reuse codeUrl when it was just
    # produced by a matching remote build and the source has not changed since.
    build_type = meta_data.get("buildConfig", {}).get("type")
    existing_code_url = meta_data.get("codeUrl", "")
    directory = work_dir if work_dir else os.getcwd()
    should_reuse_code_url = False
    if build_type == "remote" and existing_code_url:
        should_reuse_code_url, reuse_reason = should_reuse_remote_build_codeurl(
            directory,
            env_name,
            version,
            existing_code_url,
        )
        if should_reuse_code_url:
            click.echo(
                "ℹ️  Reusing codeUrl from the latest remote build: "
                f"{existing_code_url}"
            )
        else:
            click.echo(
                "ℹ️  Existing codeUrl will not be reused "
                f"({reuse_reason}); uploading current source."
            )

    if not should_reuse_code_url:
        storage = load_storage()
        infos = {
            "name": env_name,
            "version": version,
            "tag": tag,
            "use_gitlab": use_gitlab,
        }
        ctx = StorageContext(src_url=directory, infos=infos)

        store_response = storage.upload(ctx)

        if not store_response.state:
            click.echo("❌Upload failed......")
            raise click.Abort()
        meta_data["codeUrl"] = store_response.dest_url

    # Add GitLab metadata if requested
    if use_gitlab and tag:
        meta_data["codeType"] = "git"
        meta_data["gitRef"] = tag

    try:
        if exist:
            hub_client.update_environment(meta_data)
        else:
            hub_client.create_environment(meta_data)
    except AEnvHubError as e:
        raise RuntimeError("Failed call hub") from e
    click.echo(
        "✅Push successfully! Now you can get environment status with `aenv get`"
    )


def _warn_mutable_image_artifacts(meta_data):
    for artifact in meta_data.get("artifacts", []):
        if artifact.get("type") != "image":
            continue
        image_ref = artifact.get("content", "")
        if _is_mutable_image_ref(image_ref):
            click.echo(
                "⚠️  Image artifact uses a mutable tag. When rebuilding the same "
                "environment version, prefer `aenv build --push` or set the artifact "
                "to a repo@sha256 digest so sandbox runtime cache cannot keep the old image.",
                err=True,
            )


def _is_mutable_image_ref(image_ref):
    if not isinstance(image_ref, str) or not image_ref or "@" in image_ref:
        return False
    last_part = image_ref.rsplit("/", 1)[-1]
    return ":" in last_part
