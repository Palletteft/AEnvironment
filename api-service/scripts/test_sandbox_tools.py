import asyncio
from aenv import Environment

async def main():
    env_name = "sandbox-demo@1.1.0"
    # Create environment instance
    env = Environment(env_name = env_name, ttl="60m")

    # Get available tools list
    tools = await env.list_tools()
    print("Successfully obtained tool list:", tools)

    result = await env.call_tool(f"sandbox_execute_command",
                        {"command": "which python3 || which node || echo 'no interpreter found'"})
    print("Execution result:\n", result)

    # Call remote tool to execute command
    result = await env.call_tool(f"sandbox_execute_command", {"command": "echo hello"})
    print("Execution result:\n", result)

    # 写文件
    result = await env.call_tool(f"sandbox_write_file", {"path": "/tmp/hello.py", "content": "print('hello world')"})
    print("Execution result:\n", result)

    # 执行
    result = await env.call_tool(f"sandbox_execute_command", {"command": "python3 /tmp/hello.py"})
    print("Execution result:\n", result)

    # 读文件
    # result = await env.call_tool(f"sandbox_read_file", {"path": "/tmp/hello.py"})
    # print("Execution result:\n", result)

    # 列目录
    # result = await env.call_tool(f"sandbox_list_dir", {"path": "/home/user", "depth": 1})
    # print("Execution result:\n", result)

    # 创建目录
    # result = await env.call_tool(f"sandbox_mkdir", {"path": "/tmp/mydir/sub"})
    # print("Execution result:\n", result)
    #
    # # 检查是否存在
    # result = await env.call_tool(f"sandbox_file_exists", {"path": "/tmp/hello.py"})
    # print("Execution result:\n", result)

    # 删除
    # result = await env.call_tool(f"sandbox_remove", {"path": "/tmp/hello.py"})
    # print("Execution result:\n", result)

    # Call a function
    # print(await env.call_function("http_test", {"content": "hello world"}))

    # # Call a reward function
    # print(await env.call_reward({"task": "test"}))

if __name__ == "__main__":
    asyncio.run(main())
