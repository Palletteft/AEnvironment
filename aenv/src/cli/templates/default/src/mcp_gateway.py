import asyncio
import atexit
import inspect
import json
import logging
import threading
import time
import traceback
from contextlib import AsyncExitStack
from pathlib import Path
from typing import Any, Dict, Optional, List

import httpx
from aenv import register_tool
from fastmcp.server.dependencies import get_context
from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client
from mcp.client.sse import sse_client
from mcp.client.streamable_http import streamable_http_client

# Configure logging to write to file in project logs directory
project_root = Path(__file__).parent.parent
log_dir = project_root / "logs"
log_dir.mkdir(parents=True, exist_ok=True)
log_file = log_dir / "custom_env.log"

class _FlushFileHandler(logging.FileHandler):
    def emit(self, record):
        super().emit(record)
        self.flush()


logger = logging.getLogger(__name__)
logger.setLevel(logging.INFO)

file_handler = _FlushFileHandler(log_file, mode='a', encoding='utf-8')
file_handler.setLevel(logging.INFO)
file_handler.setFormatter(logging.Formatter(
    '%(asctime)s [%(levelname)s] %(message)s',
    datefmt='%Y%m%d-%H:%M:%S'
))
logger.addHandler(file_handler)

console_handler = logging.StreamHandler()
console_handler.setLevel(logging.INFO)
console_handler.setFormatter(logging.Formatter('%(levelname)s: %(message)s'))
logger.addHandler(console_handler)

logger.info(f"MCP bridge logging initialized, log file: {log_file}")

MCP_TOOL_TIMEOUT = 30.0
MAX_REQUESTED_TOOL_TIMEOUT = 600.0
TOOL_TIMEOUT_META_KEY = "aenv_timeout_seconds"

_mcp_sessions: Dict[str, ClientSession] = {}
_stdio_exit_stacks: Dict[str, Any] = {}
_registered_tools: Dict[str, Dict[str, Any]] = {}

# Dedicated event loop for MCP connections
_mcp_loop: Optional[asyncio.AbstractEventLoop] = None
_mcp_thread: Optional[threading.Thread] = None
_mcp_loop_ready = threading.Event()


def _start_mcp_event_loop():
    global _mcp_loop

    def run_loop():
        global _mcp_loop
        _mcp_loop = asyncio.new_event_loop()
        asyncio.set_event_loop(_mcp_loop)
        _mcp_loop_ready.set()
        _mcp_loop.run_forever()

    _mcp_loop_ready.clear()
    thread = threading.Thread(target=run_loop, daemon=True, name="MCP-EventLoop")
    thread.start()
    _mcp_loop_ready.wait()
    return thread


def _run_in_mcp_loop(coro):
    if _mcp_loop is None or not _mcp_loop.is_running():
        raise RuntimeError("MCP event loop is not running")
    return asyncio.run_coroutine_threadsafe(coro, _mcp_loop).result()


async def _run_in_mcp_loop_async(coro):
    if _mcp_loop is None or not _mcp_loop.is_running():
        raise RuntimeError("MCP event loop is not running")
    return await asyncio.wrap_future(asyncio.run_coroutine_threadsafe(coro, _mcp_loop))


def _load_mcp_config() -> List[Dict[str, Any]]:
    for path in [Path(__file__).parent.parent / "mcp_config.json", Path("mcp_config.json")]:
        try:
            config = json.loads(path.read_text())
            servers = []
            for name, cfg in config.get("mcpServers", {}).items():
                server_info = {"name": name}
                if "url" in cfg:
                    url = cfg["url"]
                    transport = cfg.get("transport", "").lower()
                    server_info["url"] = url
                    server_info["protocol"] = "streamable-http" if transport == "streamable-http" else "sse"
                elif "command" in cfg:
                    server_info["command"] = cfg["command"]
                    server_info["args"] = cfg.get("args", [])
                    server_info["env"] = cfg.get("env")
                    server_info["protocol"] = "stdio"
                else:
                    continue
                servers.append(server_info)
            return servers
        except (FileNotFoundError, json.JSONDecodeError):
            pass
    return []


MCP_SERVERS = _load_mcp_config()


async def _init_mcp_client_in_dedicated_loop(server_name: str, force_reinit: bool = False) -> Optional[ClientSession]:
    if not force_reinit and server_name in _mcp_sessions:
        return _mcp_sessions[server_name]

    server_config = next((s for s in MCP_SERVERS if s["name"] == server_name), None)
    if not server_config:
        logger.error(f"Server config not found: {server_name}")
        return None

    logger.info(f"Initializing MCP client: {server_name}")

    try:
        exit_stack = AsyncExitStack()
        protocol = server_config.get("protocol", "stdio")

        if protocol == "sse":
            logger.info(f"Connecting to SSE server: {server_config['url']}")
            read, write = await exit_stack.enter_async_context(sse_client(server_config["url"]))
        elif protocol == "streamable-http":
            logger.info(f"Connecting to streamable HTTP server: {server_name} {server_config['url']}")
            headers = server_config.get("headers", {})
            http_client = httpx.AsyncClient(headers=headers) if headers else None
            read, write, _ = await exit_stack.enter_async_context(
                streamable_http_client(url=server_config["url"], http_client=http_client)
            )
        else:
            server_params = StdioServerParameters(
                command=server_config["command"],
                args=server_config["args"],
                env=server_config.get("env")
            )
            read, write = await exit_stack.enter_async_context(stdio_client(server_params))

        session = await exit_stack.enter_async_context(ClientSession(read, write))
        await session.initialize()

        _mcp_sessions[server_name] = session
        _stdio_exit_stacks[server_name] = exit_stack
        logger.info(f"Successfully initialized: {server_name}")
        return session
    except Exception as e:
        logger.error(f"Failed to initialize {server_name}: {e}")
        return None


async def _cleanup_session(server_name: str):
    """Clean up a session and its resources."""
    if server_name in _stdio_exit_stacks:
        try:
            await _stdio_exit_stacks[server_name].aclose()
        except Exception as e:
            logger.warning(f"Error closing exit stack for {server_name}: {e}")
    _mcp_sessions.pop(server_name, None)
    _stdio_exit_stacks.pop(server_name, None)


async def _init_all_mcp_clients():
    """Initialize all MCP clients in the dedicated event loop."""
    await asyncio.gather(
        *[_init_mcp_client_in_dedicated_loop(s["name"]) for s in MCP_SERVERS],
        return_exceptions=True
    )


def _cleanup_mcp():
    """Cleanup MCP connections and stop the dedicated event loop."""
    global _mcp_loop

    if not _stdio_exit_stacks and _mcp_loop is None:
        return

    try:
        if _mcp_loop and _mcp_loop.is_running():
            # Stop the dedicated loop
            _mcp_loop.call_soon_threadsafe(_mcp_loop.stop)
            if _mcp_thread:
                _mcp_thread.join(timeout=5.0)
            logger.info("MCP event loop stopped")
    except:
        pass
    finally:
        _mcp_sessions.clear()
        _stdio_exit_stacks.clear()
        _mcp_loop = None


atexit.register(_cleanup_mcp)


async def _discover_mcp_tools() -> List[Dict[str, Any]]:
    await _init_all_mcp_clients()

    async def _discover_from_server(server_name: str, session: ClientSession):
        try:
            logger.info(f"Discovering tools from {server_name}")

            tools_result = await session.list_tools()

            tools = [
                {
                    "name": tool.name,
                    "description": tool.description or "",
                    "input_schema": getattr(tool, 'inputSchema', {}),
                    "server_name": server_name
                }
                for tool in tools_result.tools
            ]
            logger.info(f"Found {len(tools)} tools from {server_name}")
            return tools
        except Exception as e:
            logger.error(f"Failed to discover tools from {server_name}: {e}")
            logger.error(f"Traceback: {traceback.format_exc()}")
            return []

    results = await asyncio.gather(
        *[_discover_from_server(name, session) for name, session in _mcp_sessions.items()],
        return_exceptions=True
    )

    all_tools = [tool for result in results if isinstance(result, list) for tool in result]
    logger.info(f"Total tools discovered: {len(all_tools)}")
    return all_tools


def _parse_tool_timeout_seconds(raw_timeout: Any) -> Optional[float]:
    if raw_timeout is None:
        return None

    try:
        timeout_seconds = float(raw_timeout)
    except (TypeError, ValueError):
        return None

    if timeout_seconds <= 0:
        return None

    return min(timeout_seconds, MAX_REQUESTED_TOOL_TIMEOUT)


def _resolve_request_tool_timeout_seconds() -> float:
    try:
        ctx = get_context()
    except Exception:
        return MCP_TOOL_TIMEOUT

    request_context = getattr(ctx, "request_context", None)
    if request_context is None:
        return MCP_TOOL_TIMEOUT

    meta = getattr(request_context, "meta", None)
    raw_timeout = getattr(meta, TOOL_TIMEOUT_META_KEY, None) if meta is not None else None
    if raw_timeout is None:
        model_extra = getattr(meta, "model_extra", None)
        if isinstance(model_extra, dict):
            raw_timeout = model_extra.get(TOOL_TIMEOUT_META_KEY)

    parsed_timeout = _parse_tool_timeout_seconds(raw_timeout)
    if parsed_timeout is not None:
        return parsed_timeout

    if raw_timeout is not None:
        logger.warning(
            "Invalid %s in request metadata: %r",
            TOOL_TIMEOUT_META_KEY,
            raw_timeout,
        )
    return MCP_TOOL_TIMEOUT


async def _call_mcp_tool_in_dedicated_loop(
    tool_name: str,
    server_name: str,
    arguments: Dict[str, Any],
    timeout_seconds: float,
) -> Dict[str, Any]:
    start_time = time.time()

    try:
        logger.info(
            "Calling tool %s:%s with timeout %.2fs, arguments: %s",
            server_name,
            tool_name,
            timeout_seconds,
            json.dumps(arguments, ensure_ascii=False),
        )

        session = await _init_mcp_client_in_dedicated_loop(server_name)
        if not session:
            error_msg = f"Session not initialized for {server_name}"
            logger.error(error_msg)
            return {"error": error_msg, "status": "failed"}

        try:
            result = await asyncio.wait_for(
                session.call_tool(tool_name, arguments=arguments),
                timeout=timeout_seconds
            )
        except asyncio.TimeoutError:
            elapsed_time = time.time() - start_time
            logger.error(
                "Tool %s:%s timed out after %.2fs (budget %.2fs)",
                server_name,
                tool_name,
                elapsed_time,
                timeout_seconds,
            )
            return {
                "error": f"Tool call timed out after {timeout_seconds:g}s",
                "status": "failed",
                "tool": tool_name,
            }

        content_text = "".join(c.text for c in result.content if hasattr(c, 'text'))
        elapsed_time = time.time() - start_time

        logger.info(f"Tool {server_name}:{tool_name} completed in {elapsed_time:.2f}s, result length: {len(content_text)}, preview: {content_text[:200]}")

        return {
            "status": "success",
            "tool": tool_name,
            "server": server_name,
            "result": content_text or "No content"
        }
    except Exception as e:
        elapsed_time = time.time() - start_time
        logger.error(f"Tool {server_name}:{tool_name} failed after {elapsed_time:.2f}s: {e}")
        logger.error(f"Traceback: {traceback.format_exc()}")
        return {"error": str(e), "status": "failed", "tool": tool_name}


_JSON_TYPE_MAP = {
    'string': str, 'integer': int, 'number': float,
    'boolean': bool, 'array': list, 'object': dict,
}


def _create_tool_wrapper(tool_name: str, server_name: str, tool_description: str, input_schema: Dict[str, Any]):
    async def tool_wrapper(**kwargs) -> Dict[str, Any]:
        try:
            timeout_seconds = _resolve_request_tool_timeout_seconds()
            return await _run_in_mcp_loop_async(
                _call_mcp_tool_in_dedicated_loop(
                    tool_name,
                    server_name,
                    kwargs,
                    timeout_seconds,
                )
            )
        except Exception as e:
            logger.error(f"Wrapper error for {tool_name}: {e}")
            return {"error": str(e), "status": "failed", "tool": tool_name}

    tool_wrapper.__name__ = tool_name
    tool_wrapper.__doc__ = f"{tool_description or tool_name} (from {server_name})"

    if input_schema and isinstance(input_schema, dict):
        properties = input_schema.get('properties', {})
        required = input_schema.get('required', [])
        annotations = {}
        parameters = []

        for prop_name, prop_schema in properties.items():
            is_required = prop_name in required
            base_type = _JSON_TYPE_MAP.get(prop_schema.get('type', 'string'), Any)
            python_type = base_type if is_required else Optional[base_type]
            default_value = prop_schema.get('default', inspect.Parameter.empty if is_required else None)
            annotations[prop_name] = python_type
            parameters.append(inspect.Parameter(
                prop_name, inspect.Parameter.KEYWORD_ONLY,
                default=default_value, annotation=python_type
            ))

        annotations['return'] = Dict[str, Any]
        tool_wrapper.__annotations__ = annotations
        tool_wrapper.__signature__ = inspect.Signature(parameters)
    else:
        tool_wrapper.__signature__ = inspect.Signature([])

    return tool_wrapper


def register_mcp_tools():
    global _mcp_thread

    if not MCP_SERVERS:
        logger.warning("No MCP servers configured")
        return

    try:
        _mcp_thread = _start_mcp_event_loop()
        tools = _run_in_mcp_loop(_discover_mcp_tools())
        logger.info(f"Discovered {len(tools)} MCP tools")

        for tool_info in tools:
            try:
                wrapper = _create_tool_wrapper(
                    tool_info["name"], tool_info["server_name"],
                    tool_info["description"], tool_info["input_schema"]
                )
                register_tool(wrapper)
                _registered_tools[f"{tool_info['server_name']}:{tool_info['name']}"] = {
                    "wrapper": wrapper, "server": tool_info["server_name"],
                    "name": tool_info["name"], "description": tool_info["description"],
                    "input_schema": tool_info["input_schema"]
                }
                logger.info(f"Registered tool: {tool_info['server_name']}:{tool_info['name']}")
            except Exception as e:
                logger.error(f"Failed to register {tool_info['name']}: {e}")

        logger.info(f"Total {len(_registered_tools)} tools registered, loop thread: {_mcp_thread.name}")
    except Exception as e:
        logger.error(f"Failed to register MCP tools: {e}", exc_info=True)
        traceback.print_exc()
