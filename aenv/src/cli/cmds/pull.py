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
pull command - Pull an aenv project to local repository
"""
import json
import os

import click

from cli.client.aenv_hub_client import AEnvHubClient, AEnvHubError, NotFoundError
from cli.extends.storage.storage_manager import StorageContext, load_storage


@click.command()
@click.argument("name")
@click.option("--version", "-v", help="Version number", default="latest")
@click.option(
    "--work-dir",
    "-w",
    help="Local directory to pull into, defaults to ./<name>",
    default=None,
)
@click.option("--force", is_flag=True, help="Force overwrite local files")
def pull(name, version, work_dir, force):
    """Pull an aenv project to local repository

    NAME: aenv name, supports name@version format

    Example:
        aenv pull myenv
        aenv pull myenv@1.0.0
        aenv pull myenv --version 1.0.0 --work-dir ./myenv
    """
    if "@" in name:
        name, version = name.split("@", 1)

    hub_client = AEnvHubClient.load_client()

    try:
        env = hub_client.get_environment(name, version)
    except NotFoundError:
        click.echo(f"❌ aenv:{name}:{version} not found in remote aenv_hub", err=True)
        raise click.Abort()
    except AEnvHubError as e:
        click.echo(f"❌ Failed to get environment: {e}", err=True)
        raise click.Abort()

    actual_version = env.get("version", version)

    code_url = env.get("codeUrl") or env.get("code_url", "")
    if not code_url:
        click.echo(
            f"❌ aenv:{name}:{actual_version} has no source code (codeUrl is empty). "
            "Only envs pushed with source code can be pulled.",
            err=True,
        )
        raise click.Abort()

    dest_dir = work_dir if work_dir else os.path.join(os.getcwd(), name)

    if os.path.exists(dest_dir) and os.listdir(dest_dir) and not force:
        click.echo(
            f"❌ Directory {dest_dir} already exists and is not empty. Use --force to overwrite.",
            err=True,
        )
        raise click.Abort()

    click.echo(f"Pulling aenv:{name}:{actual_version} to {dest_dir}")

    storage = load_storage()
    ctx = StorageContext(
        src_url=dest_dir,
        dest_url=dest_dir,
        infos={"name": name, "version": actual_version, "code_url": code_url},
    )
    ok = storage.download(ctx)
    if not ok:
        click.echo("❌ Pull failed", err=True)
        raise click.Abort()

    config_file = os.path.join(dest_dir, "config.json")
    if not os.path.exists(config_file):
        with open(config_file, "w") as f:
            json.dump(env, f, indent=2, ensure_ascii=False)

    click.echo("✅ Pull successfully!")
