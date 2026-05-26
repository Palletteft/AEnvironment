import json
import time
from pathlib import Path
from typing import Tuple


MARKER_PATH = Path(".aenv") / "last_remote_build_codeurl.json"


def record_remote_build_codeurl(
    work_dir: str,
    name: str,
    version: str,
    code_url: str,
) -> None:
    """Record the source URL produced by the most recent remote build upload."""
    if not code_url:
        return

    root = Path(work_dir).resolve()
    marker = root / MARKER_PATH
    marker.parent.mkdir(parents=True, exist_ok=True)
    payload = {
        "name": name,
        "version": version,
        "codeUrl": code_url,
        "createdAtUnix": time.time(),
    }
    marker.write_text(json.dumps(payload, indent=2), encoding="utf-8")


def should_reuse_remote_build_codeurl(
    work_dir: str,
    name: str,
    version: str,
    code_url: str,
) -> Tuple[bool, str]:
    """Return whether push can reuse a codeUrl written by a recent remote build."""
    if not code_url:
        return False, "codeUrl is empty"

    root = Path(work_dir).resolve()
    marker = root / MARKER_PATH
    if not marker.exists():
        return False, "no recent remote build marker"

    try:
        data = json.loads(marker.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        return False, f"invalid remote build marker: {exc}"

    if data.get("name") != name:
        return False, "remote build marker env name does not match"
    if data.get("version") != version:
        return False, "remote build marker version does not match"
    if data.get("codeUrl") != code_url:
        return False, "remote build marker codeUrl does not match"

    try:
        marker_time = float(data["createdAtUnix"])
    except (KeyError, TypeError, ValueError):
        return False, "remote build marker timestamp is missing"

    changed = _first_source_file_changed_after(root, marker_time)
    if changed:
        return False, f"{changed} changed after remote build"

    return True, "codeUrl was produced by the latest remote build"


def _first_source_file_changed_after(root: Path, marker_time: float) -> str:
    for path in root.rglob("*"):
        if not path.is_file():
            continue
        rel = path.relative_to(root)
        if any(part.startswith(".") for part in rel.parts):
            continue
        try:
            modified_at = path.stat().st_mtime
        except OSError:
            continue
        if modified_at > marker_time:
            return rel.as_posix()
    return ""
