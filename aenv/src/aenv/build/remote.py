import asyncio
import json
import time
from pathlib import Path
from typing import Awaitable, Callable, Dict, Optional

from aenv.build.core import BuildRequest, BuildResult
from aenv.client.build_bot_client import BuildBotClient


async def run_remote_build_async(
    request: BuildRequest,
    *,
    emit: Optional[Callable[[str], Awaitable[None]]] = None,
) -> BuildResult:
    from cli.extends.artifacts.artifacts_builder import (
        RemoteArtifactBuilder,
        SANDBOX_REGISTRY_HOST,
        SANDBOX_REGISTRY_NAMESPACE,
        image_ref_with_digest,
        parse_image_digest_from_text,
    )
    from cli.extends.storage.storage_manager import StorageContext, load_storage

    tag = request.image_tag
    full_image = (
        f"{SANDBOX_REGISTRY_HOST}/{SANDBOX_REGISTRY_NAMESPACE}/"
        f"{request.image_name}:{tag}"
    )
    start_time = time.time()

    await _emit(emit, "Step 1/2  Uploading source to USS ...")
    storage = load_storage()
    ctx_upload = StorageContext(
        src_url=request.work_dir,
        infos={"name": request.image_name, "version": tag},
    )
    result = await asyncio.to_thread(storage.upload, ctx_upload)
    if not result.state:
        raise RuntimeError("Upload failed")
    uss_url = result.dest_url
    await _emit(emit, f"Uploaded: {uss_url}")

    env_build_config = dict(request.env_build_config)
    env_build_config["codeUrl"] = uss_url
    await asyncio.to_thread(_save_env_config_at, request.config_dir, env_build_config)

    await _emit(emit, "Step 2/2  Building remotely ...")
    build_config = dict(request.build_config)
    build_config["uss_url"] = uss_url
    bot_url = (
        build_config.get("build_bot", {}).get("url")
        or RemoteArtifactBuilder.default_bot_url()
    )
    headers = RemoteArtifactBuilder(build_config)._auth_headers()

    async with BuildBotClient(bot_url, headers=headers) as client:
        task = await client.trigger_build(request.image_name, tag, uss_url)
        await _emit(emit, f"Remote build task: {task.task_id[:8]}...")
        last_status = None
        last_digest = ""
        async for event in client.poll_logs(
            task.task_id, route_target=task.route_target, poll_interval=1.0
        ):
            if event.event == "log":
                digest = parse_image_digest_from_text(event.data)
                if digest:
                    last_digest = digest
                await _emit(emit, event.data)
            elif event.event in {"status", "done"}:
                last_status = event.data
            if event.event == "done":
                break

    if last_status == "failed":
        raise RuntimeError("Remote build failed. See logs above.")
    if last_status != "success":
        raise RuntimeError(f"Remote build ended with unexpected status: {last_status}")

    artifact_ref = (
        image_ref_with_digest(full_image, last_digest) if last_digest else full_image
    )
    await asyncio.to_thread(
        _refresh_env_artifact_at, request.config_dir, env_build_config, artifact_ref
    )
    return BuildResult(
        success=True,
        image=artifact_ref,
        duration=time.time() - start_time,
        task_id=task.task_id,
        route_target=task.route_target,
    )


async def _emit(emit: Optional[Callable[[str], Awaitable[None]]], message: str):
    if emit is not None:
        await emit(message)


def _save_env_config_at(config_dir: str, env_config: Dict):
    config_path = Path(config_dir).resolve() / "config.json"
    if not config_path.exists():
        raise FileNotFoundError("config.json does not exist in current directory")
    with open(config_path, "w+") as f:
        f.write(json.dumps(env_config, indent=4))


def _refresh_env_artifact_at(config_dir: str, env_config: Dict, artifact: str):
    config_path = Path(config_dir).resolve() / "config.json"
    if not config_path.exists():
        raise FileNotFoundError("config.json does not exist in current directory")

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
