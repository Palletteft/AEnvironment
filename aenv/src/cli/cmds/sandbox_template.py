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
import time
from typing import Any, Dict, Optional

import click

from cli.client.aenv_hub_client import AEnvHubClient
from cli.cmds.common import Config, pass_config
from cli.utils.api_helpers import get_system_url_raw, make_api_url
from cli.utils.table_formatter import print_detail_table

_DEFAULT_WAIT_TIMEOUT_SECONDS = 300
_DEFAULT_POLL_INTERVAL_SECONDS = 2


def _get_system_url() -> str:
    system_url = get_system_url_raw()
    if not system_url:
        system_url = "http://localhost:8080"
    return make_api_url(system_url, port=8080)


def _template_is_ready(template_info: Dict[str, Any]) -> bool:
    ecp_status = template_info.get("ecpStatus") or {}
    warm_up_replica = template_info.get("warmUpReplica") or 1
    return bool(ecp_status.get("ready")) and int(ecp_status.get("warmSizeAvailable") or 0) >= int(warm_up_replica)


def _render_template_details(template_info: Dict[str, Any]) -> list[Dict[str, Any]]:
    ecp_status = template_info.get("ecpStatus") or {}
    warm_up_replica = template_info.get("warmUpReplica") or 1
    warm_available = ecp_status.get("warmSizeAvailable", 0)
    warm_desired = ecp_status.get("warmSizeDesired", 0)
    warm_creating = ecp_status.get("warmSizeCreating", 0)

    return [
        {"Property": "Template Name", "Value": template_info.get("templateName", "-")},
        {"Property": "Ref Image", "Value": template_info.get("refImage", "-")},
        {"Property": "CPU", "Value": str(template_info.get("cpuCount", "-"))},
        {"Property": "Memory (MiB)", "Value": str(template_info.get("memoryMb", "-"))},
        {"Property": "Port", "Value": str(template_info.get("port", "-"))},
        {"Property": "Health Check Port", "Value": str(template_info.get("healthCheckPort", "-"))},
        {"Property": "Warm Up Replica", "Value": str(warm_up_replica)},
        {"Property": "Warm Pool", "Value": f"{warm_available}/{warm_desired} available ({warm_creating} creating)"},
        {"Property": "Ready", "Value": "yes" if _template_is_ready(template_info) else "no"},
        {"Property": "Status Message", "Value": ecp_status.get("message", "-") or "-"},
        {"Property": "TTL Seconds", "Value": str(template_info.get("ttlSeconds", "-"))},
    ]


def _wait_for_sandbox_template_ready(
    client: AEnvHubClient,
    name: str,
    timeout_seconds: int = _DEFAULT_WAIT_TIMEOUT_SECONDS,
    poll_interval_seconds: int = _DEFAULT_POLL_INTERVAL_SECONDS,
) -> Dict[str, Any]:
    deadline = time.monotonic() + timeout_seconds
    last_info: Optional[Dict[str, Any]] = None

    while True:
        last_info = client.get_sandbox_template(name)
        if _template_is_ready(last_info):
            return last_info
        if time.monotonic() >= deadline:
            raise click.ClickException(
                f"Timed out waiting for sandbox template {name} to become ready after {timeout_seconds} seconds"
            )
        time.sleep(poll_interval_seconds)


@click.group("sandbox-template")
@pass_config
def sandbox_template(cfg: Config):
    """Manage sandbox templates and their fixed resource profiles."""
    pass


@sandbox_template.command("create")
@click.argument("name")
@click.option("--ref-image", required=True, help="Base image reference for the template.")
@click.option("--cpu", required=True, help="Template CPU count, for example: 2 or 2C.")
@click.option("--memory", required=True, help="Template memory, for example: 4Gi or 512Mi.")
@click.option("--port", type=int, help="Template service port (default: 49999).")
@click.option("--health-check-port", type=int, help="Template health check port (default: 49999).")
@click.option("--warm-up-replica", type=int, help="Warm pool replica count (default: 1).")
@click.option("--ttl-seconds", type=int, help="Template TTL in seconds (default: 0).")
@click.option("--system-url", help="AEnv system URL (defaults to AENV_SYSTEM_URL env var or config).")
@click.option("--api-key", help="API key for authentication.")
@click.option("--no-wait", is_flag=True, help="Return immediately after create without waiting for warm pool readiness.")
@click.option("--output", "-o", type=click.Choice(["table", "json"]), default="table", help="Output format.")
@pass_config
def create(
    cfg: Config,
    name: str,
    ref_image: str,
    cpu: str,
    memory: str,
    port: Optional[int],
    health_check_port: Optional[int],
    warm_up_replica: Optional[int],
    ttl_seconds: Optional[int],
    system_url: Optional[str],
    api_key: Optional[str],
    no_wait: bool,
    output: str,
):
    """Create a sandbox template."""
    console = cfg.console.console()
    api_base = system_url or _get_system_url()
    client = AEnvHubClient.load_client(base_url=api_base, api_key=api_key)

    console.print(f"[cyan]🚀 Creating sandbox template:[/cyan] {name}")
    console.print(f"   Ref Image: {ref_image}")
    console.print(f"   CPU: {cpu}")
    console.print(f"   Memory: {memory}")
    console.print()

    try:
        with console.status("[bold green]Creating sandbox template..."):
            template_info = client.create_sandbox_template(
                name=name,
                ref_image=ref_image,
                cpu=cpu,
                memory=memory,
                port=port,
                health_check_port=health_check_port,
                warm_up_replica=warm_up_replica,
                ttl_seconds=ttl_seconds,
            )

        if not no_wait:
            with console.status("[bold green]Waiting for sandbox template warm pool..."):
                template_info = _wait_for_sandbox_template_ready(client, name)

        console.print("[green]✅ Sandbox template ready![/green]\n" if not no_wait else "[green]✅ Sandbox template created.[/green]\n")

        if output == "json":
            console.print(json.dumps(template_info, indent=2, ensure_ascii=False))
        else:
            print_detail_table(
                _render_template_details(template_info),
                console,
                title="Sandbox Template",
            )
    except Exception as e:
        console.print(f"[red]❌ Sandbox template create failed:[/red] {str(e)}")
        if cfg.verbose:
            import traceback

            console.print(traceback.format_exc())
        raise click.Abort()


@sandbox_template.command("get")
@click.argument("name")
@click.option("--system-url", help="AEnv system URL (defaults to AENV_SYSTEM_URL env var or config).")
@click.option("--api-key", help="API key for authentication.")
@click.option("--output", "-o", type=click.Choice(["table", "json"]), default="table", help="Output format.")
@pass_config
def get(cfg: Config, name: str, system_url: Optional[str], api_key: Optional[str], output: str):
    """Get a sandbox template."""
    console = cfg.console.console()
    api_base = system_url or _get_system_url()
    client = AEnvHubClient.load_client(base_url=api_base, api_key=api_key)

    try:
        with console.status("[bold green]Fetching sandbox template..."):
            template_info = client.get_sandbox_template(name)

        if output == "json":
            console.print(json.dumps(template_info, indent=2, ensure_ascii=False))
        else:
            print_detail_table(
                _render_template_details(template_info),
                console,
                title="Sandbox Template",
            )
    except Exception as e:
        console.print(f"[red]❌ Failed to fetch sandbox template:[/red] {str(e)}")
        if cfg.verbose:
            import traceback

            console.print(traceback.format_exc())
        raise click.Abort()
