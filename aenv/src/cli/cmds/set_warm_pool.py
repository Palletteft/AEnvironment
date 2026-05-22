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
from typing import Optional, Tuple

import click

from cli.client.aenv_hub_client import AEnvHubClient
from cli.cmds.common import Config, pass_config
from cli.utils.api_helpers import get_system_url_raw, make_api_url
from cli.utils.table_formatter import print_detail_table


def _get_system_url() -> str:
    system_url = get_system_url_raw()
    if not system_url:
        system_url = "http://localhost:8080"
    return make_api_url(system_url, port=8080)


def _split_env_ref(env: str) -> Tuple[str, str]:
    name, sep, version = env.partition("@")
    if not sep or not name or not version:
        raise click.ClickException("env must be in NAME@VERSION format, for example: demo@1.0.0")
    return name, version


@click.command("set-warm-pool", context_settings={"ignore_unknown_options": True})
@click.argument("env")
@click.argument("warm_pool_size", type=int)
@click.option("--system-url", help="AEnv system URL (defaults to AENV_SYSTEM_URL env var or config).")
@click.option("--api-key", help="API key for authentication.")
@click.option("--output", "-o", type=click.Choice(["table", "json"]), default="table", help="Output format.")
@pass_config
def set_warm_pool(
    cfg: Config,
    env: str,
    warm_pool_size: int,
    system_url: Optional[str],
    api_key: Optional[str],
    output: str,
):
    """Update deployConfig.warm_pool_size for one environment version."""
    name, version = _split_env_ref(env)
    if warm_pool_size < 0:
        raise click.ClickException("warm_pool_size must be >= 0")

    console = cfg.console.console()
    api_base = system_url or _get_system_url()
    client = AEnvHubClient.load_client(base_url=api_base, api_key=api_key)

    try:
        with console.status("[bold green]Updating environment warm pool size..."):
            updated_env = client.update_environment_warm_pool_size(
                name=name,
                version=version,
                warm_pool_size=warm_pool_size,
            )

        console.print("[green]✅ Environment warm pool size updated.[/green]\n")
        if output == "json":
            console.print(json.dumps(updated_env, indent=2, ensure_ascii=False))
        else:
            print_detail_table(
                [
                    {"Property": "Environment", "Value": name},
                    {"Property": "Version", "Value": version},
                    {"Property": "Warm Pool Size", "Value": str(warm_pool_size)},
                ],
                console,
                title="Environment Deploy Config",
            )
    except Exception as e:
        console.print(f"[red]❌ Environment warm pool update failed:[/red] {str(e)}")
        if cfg.verbose:
            import traceback

            console.print(traceback.format_exc())
        raise click.Abort()
