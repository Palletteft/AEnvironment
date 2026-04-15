from typing import Optional

from aenv.core.endpoints import normalize_aenv_env

_runtime_env: Optional[str] = None


def set_runtime_env(env: Optional[str]) -> None:
    global _runtime_env
    _runtime_env = normalize_aenv_env(env)


def get_runtime_env() -> Optional[str]:
    return _runtime_env
