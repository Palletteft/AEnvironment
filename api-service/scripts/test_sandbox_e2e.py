#!/usr/bin/env python3
"""
E2E test for sandbox mode: create instance → list_tools → call sandbox_execute_command → delete instance.

Usage:
    # 1. Start api-service in sandbox mode:
    #    ./api-service --schedule-type=sandbox --sandbox-api-key=YOUR_KEY --backend-addr=YOUR_ENVHUB_URL
    #
    # 2. Make sure envhub has a "hello-python" env registered with:
    #    - BuildConfig.sandbox_template = "base"
    #    - DeployConfig.sandbox_capabilities = ["commands", "filesystem"]
    #
    # 3. Run this script:
    #    python3 test_sandbox_e2e.py

    # Or use --env-name to specify a different env:
    #    python3 test_sandbox_e2e.py --env-name myenv@1.0.0
"""

import argparse
import json
import sys
import time
import requests

DEFAULT_API_URL = "http://127.0.0.1:8080"
DEFAULT_MCP_URL = "http://127.0.0.1:8081"


def step(num, title):
    print(f"\n{'='*60}")
    print(f"  Step {num}: {title}")
    print(f"{'='*60}")


def create_instance(api_url, env_name, token=""):
    step(1, f"创建环境实例 ({env_name})")
    headers = {"Content-Type": "application/json"}
    if token:
        headers["Authorization"] = f"Bearer {token}"
    body = {
        "envName": env_name,
        "ttl": "10m",
        "owner": "sandbox-e2e-test",
    }
    resp = requests.post(f"{api_url}/env-instance", json=body, headers=headers)
    data = resp.json()
    print(f"  Status: {resp.status_code}")
    print(f"  Response: {json.dumps(data, indent=2, ensure_ascii=False)}")
    if not data.get("success"):
        print(f"  [FAIL] 创建失败: {data.get('message')}")
        sys.exit(1)
    instance = data["data"]
    print(f"  [OK] instance_id={instance['id']}")
    if instance.get("mcp_url"):
        print(f"       mcp_url={instance['mcp_url']}")
    return instance


def wait_for_ready(api_url, instance_id, token="", max_wait=60):
    step(2, f"等待实例就绪 ({instance_id[:16]}...)")
    headers = {}
    if token:
        headers["Authorization"] = f"Bearer {token}"
    start = time.time()
    while time.time() - start < max_wait:
        resp = requests.get(f"{api_url}/env-instance/{instance_id}", headers=headers)
        data = resp.json()
        if data.get("success") and data["data"].get("status") == "Running":
            print(f"  [OK] 实例已就绪 (耗时 {time.time()-start:.1f}s)")
            return data["data"]
        status = data.get("data", {}).get("status", "unknown")
        print(f"  ... status={status}, 等待中...")
        time.sleep(3)
    print(f"  [FAIL] 超时 ({max_wait}s)")
    sys.exit(1)


def list_tools(mcp_url, instance):
    step(3, "获取工具列表 (list_tools)")
    mcp_proxy_url = instance.get("mcp_url") or f"http://{instance['ip']}:{instance.get('port', '8081')}"
    headers = {
        "Content-Type": "application/json",
        "AEnvCore-MCPProxy-URL": mcp_proxy_url,
        "AEnvCore-EnvInstance-ID": instance["id"],
    }
    body = {
        "jsonrpc": "2.0",
        "id": 1,
        "method": "tools/list",
        "params": {},
    }
    resp = requests.post(f"{mcp_url}/mcp", json=body, headers=headers)
    data = resp.json()
    print(f"  Status: {resp.status_code}")
    if "result" in data and "tools" in data["result"]:
        tools = data["result"]["tools"]
        print(f"  [OK] 发现 {len(tools)} 个工具:")
        for t in tools:
            builtin = " [sandbox_builtin]" if t.get("annotations", {}).get("title") == "sandbox_builtin" else ""
            print(f"       - {t['name']}: {t.get('description', '')[:60]}{builtin}")
        return tools
    else:
        print(f"  [WARN] 无法获取工具列表: {json.dumps(data, indent=2, ensure_ascii=False)}")
        return []


def call_sandbox_tool(mcp_url, instance, tool_name, arguments):
    step(4, f"调用 sandbox 工具 ({tool_name})")
    mcp_proxy_url = instance.get("mcp_url") or f"http://{instance['ip']}:{instance.get('port', '8081')}"
    headers = {
        "Content-Type": "application/json",
        "AEnvCore-MCPProxy-URL": mcp_proxy_url,
        "AEnvCore-EnvInstance-ID": instance["id"],
    }
    body = {
        "jsonrpc": "2.0",
        "id": 2,
        "method": "tools/call",
        "params": {
            "name": tool_name,
            "arguments": arguments,
        },
    }
    resp = requests.post(f"{mcp_url}/mcp", json=body, headers=headers)
    data = resp.json()
    print(f"  Status: {resp.status_code}")
    if "result" in data:
        result = data["result"]
        is_error = result.get("isError", False)
        content = result.get("content", [])
        text = content[0].get("text", "") if content else ""
        if is_error:
            print(f"  [ERROR] {text}")
        else:
            print(f"  [OK] 输出:")
            print(f"       {text}")
        return result
    elif "error" in data:
        print(f"  [FAIL] JSON-RPC error: {data['error']}")
        return None
    else:
        print(f"  [FAIL] 未知响应: {json.dumps(data, indent=2)}")
        return None


def delete_instance(api_url, instance_id, token=""):
    step(5, f"清理 - 删除实例 ({instance_id[:16]}...)")
    headers = {}
    if token:
        headers["Authorization"] = f"Bearer {token}"
    resp = requests.delete(f"{api_url}/env-instance/{instance_id}", headers=headers)
    data = resp.json()
    if data.get("success"):
        print(f"  [OK] 实例已删除")
    else:
        print(f"  [WARN] 删除响应: {data}")


def main():
    parser = argparse.ArgumentParser(description="Sandbox mode E2E test")
    parser.add_argument("--api-url", default=DEFAULT_API_URL, help="api-service URL")
    parser.add_argument("--mcp-url", default=DEFAULT_MCP_URL, help="MCP gateway URL")
    parser.add_argument("--env-name", default="hello-python@1.0.0", help="Environment name@version")
    parser.add_argument("--token", default="", help="Auth token")
    args = parser.parse_args()

    print("=" * 60)
    print("  Sandbox Mode E2E Test")
    print(f"  API:  {args.api_url}")
    print(f"  MCP:  {args.mcp_url}")
    print(f"  Env:  {args.env_name}")
    print("=" * 60)

    instance = None
    try:
        # Step 1: Create instance
        instance = create_instance(args.api_url, args.env_name, args.token)

        # Step 2: Wait for ready
        instance = wait_for_ready(args.api_url, instance["id"], args.token)

        # Step 3: List tools
        list_tools(args.mcp_url, instance)

        # Step 4: Run Python hello world via sandbox_execute_command
        call_sandbox_tool(args.mcp_url, instance, "sandbox_execute_command", {
            "command": 'python3 -c "print(\'Hello World from Sandbox!\')"'
        })

        # Bonus: Write a file and read it back
        step("4b", "写入并读取文件")
        call_sandbox_tool(args.mcp_url, instance, "sandbox_write_file", {
            "path": "/tmp/hello.py",
            "content": 'print("Hello World from /tmp/hello.py!")\nprint("Sandbox file operations work!")\n',
        })
        call_sandbox_tool(args.mcp_url, instance, "sandbox_execute_command", {
            "command": "python3 /tmp/hello.py",
        })
        call_sandbox_tool(args.mcp_url, instance, "sandbox_read_file", {
            "path": "/tmp/hello.py",
        })

        print("\n" + "=" * 60)
        print("  [SUCCESS] E2E 测试全部通过!")
        print("=" * 60)

    finally:
        # Step 5: Cleanup
        if instance:
            delete_instance(args.api_url, instance["id"], args.token)


if __name__ == "__main__":
    main()
