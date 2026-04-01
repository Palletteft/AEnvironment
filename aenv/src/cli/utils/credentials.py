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
Local credentials storage for aenv CLI (~/.aenv/credentials).
"""
import json
from pathlib import Path
from typing import Optional

_CREDENTIALS_PATH = Path.home() / ".aenv" / "credentials"


def save_credentials(data: dict) -> None:
    """Save credentials dict to local file."""
    _CREDENTIALS_PATH.parent.mkdir(parents=True, exist_ok=True)
    existing = {}
    if _CREDENTIALS_PATH.exists():
        try:
            existing = json.loads(_CREDENTIALS_PATH.read_text())
        except (json.JSONDecodeError, OSError):
            pass
    existing.update(data)
    _CREDENTIALS_PATH.write_text(json.dumps(existing, indent=2))
    _CREDENTIALS_PATH.chmod(0o600)


def load_credentials() -> Optional[dict]:
    """Load credentials dict from local file."""
    if not _CREDENTIALS_PATH.exists():
        return None
    try:
        return json.loads(_CREDENTIALS_PATH.read_text()) or None
    except (json.JSONDecodeError, OSError):
        return None


def load_cli_token() -> Optional[str]:
    """Return saved CLI token if present."""
    creds = load_credentials()
    return creds.get("cli_token") if creds else None


def load_username() -> Optional[str]:
    """Return saved username if present."""
    creds = load_credentials()
    return creds.get("username") if creds else None


def clear_credentials() -> None:
    """Remove local credentials file."""
    if _CREDENTIALS_PATH.exists():
        _CREDENTIALS_PATH.unlink()


# ---------------------------------------------------------------------------
# Legacy helpers (kept for backward compatibility)
# ---------------------------------------------------------------------------

def save_cookie(cookie: str) -> None:
    save_credentials({"cookie": cookie})


def load_cookie() -> Optional[str]:
    creds = load_credentials()
    return creds.get("cookie") if creds else None
