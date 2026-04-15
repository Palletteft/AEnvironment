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
api-service modular end-to-end test.

Split into independent phases so each stage can be observed separately:
  Phase 1: Create instance (POST /env-instance)
  Phase 2: Wait for Running (poll GET /env-instance/:id)
  Phase 3: Health check (GET /health via MCP proxy)
  Phase 4: list_tools (MCP tools/list)
  Phase 5: call_tool (MCP tools/call)
  Phase 6: call_function (POST /functions/:name)
  Phase 7: call_reward (POST /task/reward)
  Phase 8: Release instance (DELETE /env-instance/:id)

Usage:
    python -m aenv.tests.test_api_service
    python -m aenv.tests.test_api_service --phase 1       # only create instance
    python -m aenv.tests.test_api_service --phase 1,2,3   # create + wait + health
    python -m aenv.tests.test_api_service --instance-id <id> --instance-ip <ip> --phase 4,5,6
    DUMMY_INSTANCE_IP=127.0.0.1 python -m aenv.tests.test_api_service
"""

import argparse
import asyncio
import sys
import time
import traceback
from typing import Optional

import httpx

from aenv.client.scheduler_client import AEnvSchedulerClient
from aenv.core.endpoints import get_aenv_endpoints
from aenv.core.environment import Environment, make_mcp_url
from aenv.core.models import EnvStatus


# ---------------------------------------------------------------------------
# Helpers
# ---------------------------------------------------------------------------

class Colors:
    GREEN = "\033[92m"
    RED = "\033[91m"
    YELLOW = "\033[93m"
    CYAN = "\033[96m"
    BOLD = "\033[1m"
    END = "\033[0m"


def phase_header(num: int, title: str):
    print(f"\n{Colors.BOLD}{Colors.CYAN}{'='*60}")
    print(f"  Phase {num}: {title}")
    print(f"{'='*60}{Colors.END}")


def phase_pass(msg: str, elapsed: float):
    print(f"  {Colors.GREEN}[PASS]{Colors.END} {msg}  ({elapsed:.2f}s)")


def phase_fail(msg: str, elapsed: float, err: str):
    print(f"  {Colors.RED}[FAIL]{Colors.END} {msg}  ({elapsed:.2f}s)")
    for line in err.strip().split("\n"):
        print(f"         {line}")


def phase_info(msg: str):
    print(f"  {Colors.YELLOW}[INFO]{Colors.END} {msg}")


# ---------------------------------------------------------------------------
# Phase implementations
# ---------------------------------------------------------------------------

async def phase1_create_instance(
    client: AEnvSchedulerClient,
    env_name: str,
    ttl: str,
) -> Optional[dict]:
    """Phase 1: Create env instance, return {id, ip, port, status}."""
    phase_header(1, "创建环境实例 (POST /env-instance)")
    t0 = time.time()
    try:
        name_parts = env_name.split("@", 1)
        env_vars = {}
        if len(name_parts) == 2:
            env_vars = {"envNAME": name_parts[0], "envversion": name_parts[1]}

        instance = await client.create_env_instance(
            name=env_name,
            datasource="",
            ttl=ttl,
            environment_variables=env_vars,
            arguments=[],
        )
        phase_pass(f"实例已创建: id={instance.id}", time.time() - t0)
        phase_info(f"status={instance.status}, ip={instance.ip}, port={instance.port}")
        return {
            "id": instance.id,
            "ip": instance.ip,
            "port": instance.port or "8081",
            "status": instance.status,
        }
    except Exception as e:
        phase_fail("创建实例失败", time.time() - t0, str(e))
        return None


async def phase2_wait_running(
    client: AEnvSchedulerClient,
    instance_id: str,
    timeout: float = 300.0,
) -> Optional[dict]:
    """Phase 2: Poll until instance is Running. Returns {ip, port}."""
    phase_header(2, "等待实例 Running (GET /env-instance/:id)")
    t0 = time.time()
    try:
        instance = await client.wait_for_status(
            instance_id,
            target_status=EnvStatus.Running,
            timeout=timeout,
            check_interval=2.0,
        )
        phase_pass(f"实例已 Running: id={instance.id}", time.time() - t0)
        phase_info(f"ip={instance.ip}, port={instance.port}")
        return {"ip": instance.ip, "port": instance.port or "8081"}
    except Exception as e:
        phase_fail("等待 Running 超时", time.time() - t0, str(e))
        return None


async def phase3_health_check(
    health_url: str,
    proxy_headers: dict,
    timeout: float = 120.0,
    interval: float = 2.0,
) -> bool:
    """Phase 3: Poll health endpoint until healthy."""
    phase_header(3, "实例健康检查 (GET /health)")
    phase_info(f"health_url={health_url}")
    phase_info(f"proxy_headers={proxy_headers}")
    t0 = time.time()
    round_num = 0
    last_err = ""

    while time.time() - t0 < timeout:
        round_num += 1
        try:
            async with httpx.AsyncClient(timeout=5.0) as http:
                resp = await http.get(health_url, headers=proxy_headers)
                if resp.status_code == 200:
                    body = resp.json()
                    status = body.get("status", "")
                    if status in ("success", "healthy"):
                        phase_pass(f"健康检查通过 (round {round_num})", time.time() - t0)
                        phase_info(f"response={body}")
                        return True
                    last_err = f"status={status}, body={body}"
                else:
                    last_err = f"HTTP {resp.status_code}"
        except Exception as e:
            last_err = str(e)

        if round_num <= 3 or round_num % 10 == 0:
            phase_info(f"round {round_num}: {last_err}")
        await asyncio.sleep(interval)

    phase_fail(f"健康检查超时 ({timeout}s, {round_num} rounds)", time.time() - t0, last_err)
    return False


async def phase4_list_tools(env: Environment) -> bool:
    """Phase 4: list_tools via MCP."""
    phase_header(4, "获取工具列表 (MCP tools/list)")
    t0 = time.time()
    try:
        tools = await env.list_tools()
        phase_pass(f"获取到 {len(tools)} 个工具", time.time() - t0)
        for t in tools:
            phase_info(f"  - {t.get('name', '?')}: {t.get('description', '')[:60]}")
        return True
    except Exception as e:
        phase_fail("list_tools 失败", time.time() - t0, str(e))
        return False


async def phase5_call_tool(
    env: Environment,
    tool_name: str,
    arguments: dict,
) -> bool:
    """Phase 5: call_tool via MCP."""
    phase_header(5, f"调用工具 (MCP tools/call: {tool_name})")
    t0 = time.time()
    try:
        result = await env.call_tool(tool_name, arguments)
        if result.is_error:
            phase_fail("工具返回 is_error=True", time.time() - t0, str(result.content))
            return False
        phase_pass(f"工具调用成功", time.time() - t0)
        phase_info(f"content={result.content}")
        return True
    except Exception as e:
        phase_fail("call_tool 失败", time.time() - t0, str(e))
        return False


async def phase6_call_function(
    env: Environment,
    function_name: str,
    arguments: dict,
) -> bool:
    """Phase 6: call_function via HTTP."""
    phase_header(6, f"调用函数 (POST /functions/{function_name})")
    t0 = time.time()
    try:
        result = await env.call_function(function_name, arguments)
        phase_pass("函数调用成功", time.time() - t0)
        phase_info(f"result={result}")
        return True
    except Exception as e:
        phase_fail("call_function 失败", time.time() - t0, str(e))
        return False


async def phase7_call_reward(
    env: Environment,
    arguments: dict,
) -> bool:
    """Phase 7: call_reward via HTTP."""
    phase_header(7, "调用奖励函数 (POST /task/reward)")
    t0 = time.time()
    try:
        result = await env.call_reward(arguments)
        phase_pass("奖励函数调用成功", time.time() - t0)
        phase_info(f"result={result}")
        return True
    except Exception as e:
        phase_fail("call_reward 失败", time.time() - t0, str(e))
        return False


async def phase8_release(
    client: AEnvSchedulerClient,
    instance_id: str,
) -> bool:
    """Phase 8: Delete instance."""
    phase_header(8, "释放环境实例 (DELETE /env-instance/:id)")
    t0 = time.time()
    try:
        ok = await client.delete_env_instance(instance_id)
        if ok:
            phase_pass(f"实例已删除: {instance_id}", time.time() - t0)
        else:
            phase_fail("删除返回 false", time.time() - t0, "delete_env_instance returned False")
        return ok
    except Exception as e:
        phase_fail("删除实例失败", time.time() - t0, str(e))
        return False


# ---------------------------------------------------------------------------
# Main
# ---------------------------------------------------------------------------

async def run(args):
    phases = set()
    if args.phase:
        for p in args.phase.split(","):
            phases.add(int(p.strip()))
    else:
        phases = {1, 2, 3, 4, 5, 6, 7, 8}

    results = {}  # phase_num -> bool

    # Build scheduler client for phases 1/2/8
    client = AEnvSchedulerClient(
        base_url=args.url,
        timeout=60.0,
        max_retries=3,
        api_key=args.api_key,
    )
    await client.connect()

    instance_id = args.instance_id
    instance_ip = args.instance_ip
    instance_port = args.instance_port or "8081"

    # Determine MCP proxy URLs
    mcp_base = args.mcp_url
    health_url = f"{mcp_base}/health"

    try:
        # ---- Phase 1: Create ----
        if 1 in phases:
            info = await phase1_create_instance(client, args.env_name, args.ttl)
            results[1] = info is not None
            if not info:
                return results
            instance_id = info["id"]
            if info.get("ip"):
                instance_ip = info["ip"]
                instance_port = info.get("port", "8081")
            if info.get("status") == "Running" and instance_ip:
                phase_info("实例已 Running，Phase 2 将自动跳过")

        if not instance_id:
            print(f"\n{Colors.RED}错误: 需要 --instance-id 或运行 Phase 1{Colors.END}")
            return results

        # ---- Phase 2: Wait Running ----
        if 2 in phases:
            if instance_ip and instance_port:
                phase_header(2, "等待实例 Running (GET /env-instance/:id)")
                phase_info(f"实例已 Running: ip={instance_ip}, port={instance_port}")
                phase_pass("跳过等待 (已获取 IP)", 0)
                results[2] = True
            else:
                info = await phase2_wait_running(client, instance_id)
                results[2] = info is not None
                if info:
                    instance_ip = info["ip"]
                    instance_port = info["port"]
                else:
                    phase_info("等待 Running 失败，后续阶段无法继续")
                    return results

        if not instance_ip:
            print(f"\n{Colors.RED}错误: 需要 --instance-ip 或运行 Phase 2{Colors.END}")
            return results

        # Build proxy headers for MCP calls
        proxy_url = make_mcp_url(instance_ip, instance_port)
        proxy_headers = {
            "AEnvCore-MCPProxy-URL": proxy_url,
            "AEnvCore-EnvInstance-ID": instance_id,
        }
        phase_info(f"proxy_url={proxy_url}, instance_id={instance_id}")

        # ---- Phase 3: Health check ----
        if 3 in phases:
            results[3] = await phase3_health_check(
                health_url, proxy_headers, timeout=args.health_timeout
            )
            if not results[3]:
                phase_info("健康检查未通过，后续 Phase 可能失败")

        # ---- Phases 4-7: use Environment instance (skip init, inject state) ----
        tool_phases = phases & {4, 5, 6, 7}
        if tool_phases:
            env = Environment(
                env_name=args.env_name,
                ttl=args.ttl,
                api_key=args.api_key,
                skip_for_healthy=True,
            )
            # Manually inject initialized state to avoid re-creating instance
            env._initialized = True
            env._client = client
            from aenv.core.models import EnvInstance as EnvInstanceModel
            env._instance = EnvInstanceModel(
                id=instance_id,
                status="Running",
                ip=instance_ip,
                port=instance_port,
            )
            env.proxy_headers = proxy_headers
            env.aenv_data_url = f"{mcp_base}/mcp"
            env.aenv_health_url = health_url
            env.aenv_reward_url = f"{mcp_base}/task/reward"
            env.aenv_functions_base_url = f"{mcp_base}/functions"

            if 4 in phases:
                results[4] = await phase4_list_tools(env)

            if 5 in phases:
                results[5] = await phase5_call_tool(
                    env, args.tool_name, {"url": args.tool_arg}
                )

            if 6 in phases:
                results[6] = await phase6_call_function(
                    env, args.function_name, {}
                )

            if 7 in phases:
                results[7] = await phase7_call_reward(
                    env, {"city": "Beijing"}
                )

            # Detach client so release() below doesn't close it
            env._client = None
            env._initialized = False

        # ---- Phase 8: Release ----
        if 8 in phases:
            results[8] = await phase8_release(client, instance_id)

    finally:
        await client.close()

    return results


def print_summary(results: dict):
    phase_names = {
        1: "创建环境实例",
        2: "等待 Running",
        3: "健康检查",
        4: "获取工具列表",
        5: "调用工具",
        6: "调用函数",
        7: "调用奖励函数",
        8: "释放实例",
    }

    print(f"\n{Colors.BOLD}{'='*60}")
    print("  测试总结")
    print(f"{'='*60}{Colors.END}")

    passed = 0
    failed = 0
    for num in sorted(results):
        ok = results[num]
        name = phase_names.get(num, f"Phase {num}")
        if ok:
            print(f"  {Colors.GREEN}[PASS]{Colors.END} Phase {num}: {name}")
            passed += 1
        else:
            print(f"  {Colors.RED}[FAIL]{Colors.END} Phase {num}: {name}")
            failed += 1

    print(f"\n  总计: {passed + failed}  通过: {passed}  失败: {failed}")
    print(f"{'='*60}")
    return failed == 0


def parse_args():
    live_endpoints = get_aenv_endpoints("live")
    p = argparse.ArgumentParser(
        description="api-service 分阶段端到端测试",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog="""
示例:
  # 运行全部阶段
  python -m aenv.tests.test_api_service

  # 仅创建实例
  python -m aenv.tests.test_api_service --phase 1

  # 仅创建 + 等待 + 健康检查
  python -m aenv.tests.test_api_service --phase 1,2,3

  # 跳过创建，直接测试已有实例的工具调用
  python -m aenv.tests.test_api_service --instance-id <id> --instance-ip <ip> --phase 4,5,6

  # 本地测试
  DUMMY_INSTANCE_IP=127.0.0.1 python -m aenv.tests.test_api_service --phase 4,5,6
        """,
    )
    p.add_argument("--env-name", default="project@1.6.0",
                    help="环境名 name@version (默认: project@1.6.0)")
    p.add_argument("--ttl", default="60m",
                    help="实例存活时间 (默认: 60m)")
    p.add_argument("--api-key", default=None,
                    help="Bearer Token")
    p.add_argument("--url", default=live_endpoints.api_service,
                    help="api-service 地址")
    p.add_argument("--mcp-url", default=live_endpoints.mcp_proxy,
                    help="MCP proxy 地址")
    p.add_argument("--phase", default=None,
                    help="逗号分隔的阶段编号 1-8，不指定则全部运行")
    p.add_argument("--instance-id", default=None,
                    help="已有实例 ID（跳过创建阶段时使用）")
    p.add_argument("--instance-ip", default=None,
                    help="已有实例 IP（跳过创建/等待阶段时使用）")
    p.add_argument("--instance-port", default="8081",
                    help="实例端口 (默认: 8081)")
    p.add_argument("--tool-name", default="project@1.5.0/search",
                    help="调用的工具名 (默认: project@1.5.0/search)")
    p.add_argument("--tool-arg", default="e2",
                    help="工具参数 url 值 (默认: e2)")
    p.add_argument("--function-name", default="http_test",
                    help="调用的函数名 (默认: http_test)")
    p.add_argument("--health-timeout", type=float, default=120.0,
                    help="健康检查超时秒数 (默认: 120)")
    return p.parse_args()


def main():
    args = parse_args()

    print(f"{Colors.BOLD}api-service 分阶段测试{Colors.END}")
    print(f"  env_name  = {args.env_name}")
    print(f"  ttl       = {args.ttl}")
    print(f"  api_url   = {args.url}")
    print(f"  mcp_url   = {args.mcp_url}")
    if args.phase:
        print(f"  phases    = {args.phase}")
    if args.instance_id:
        print(f"  instance  = {args.instance_id} @ {args.instance_ip}:{args.instance_port}")

    try:
        results = asyncio.run(run(args))
    except KeyboardInterrupt:
        print(f"\n{Colors.YELLOW}用户中断{Colors.END}")
        sys.exit(1)
    except Exception as e:
        print(f"\n{Colors.RED}未捕获异常: {e}{Colors.END}")
        traceback.print_exc()
        sys.exit(1)

    success = print_summary(results)
    sys.exit(0 if success else 1)


if __name__ == "__main__":
    main()
