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

import fnmatch
import os
import random
import shutil
import tarfile
import tempfile
import time
import zipfile
from abc import ABC, abstractmethod
from concurrent.futures import ThreadPoolExecutor, as_completed
from dataclasses import dataclass
from pathlib import Path
from typing import Literal, Optional
from urllib.parse import urlparse

import requests
from requests.adapters import HTTPAdapter

from cli.client.aenv_hub_client import AEnvHubClient, AEnvHubError, RateLimitError
from cli.utils.cli_config import get_config_manager

# Patterns always excluded from uploads regardless of .dockerignore
_BUILTIN_EXCLUDE = [
    "__pycache__",
    "*.py[cod]",
    "*$py.class",
    "*.so",
    ".Python",
    ".venv",
    "venv/",
    ".pytest_cache",
    ".coverage",
    "*.egg-info",
    ".DS_Store",
    "Thumbs.db",
]

_RETRYABLE_HTTP_STATUS_CODES = {408, 409, 425, 429, 500, 502, 503, 504}


def _env_int(name: str, default: int) -> int:
    try:
        return max(1, int(os.getenv(name, default)))
    except (TypeError, ValueError):
        return default


def _env_float(name: str, default: float) -> float:
    try:
        return max(0.0, float(os.getenv(name, default)))
    except (TypeError, ValueError):
        return default


_REMOTE_STORAGE_MAX_ATTEMPTS = _env_int("AENV_REMOTE_STORAGE_MAX_ATTEMPTS", 5)
_REMOTE_STORAGE_RETRY_BASE_SECONDS = _env_float(
    "AENV_REMOTE_STORAGE_RETRY_BASE_SECONDS", 1.0
)
_REMOTE_STORAGE_RETRY_MAX_SECONDS = _env_float(
    "AENV_REMOTE_STORAGE_RETRY_MAX_SECONDS", 20.0
)
_REMOTE_STORAGE_CONNECT_TIMEOUT_SECONDS = _env_float(
    "AENV_REMOTE_STORAGE_CONNECT_TIMEOUT_SECONDS", 10.0
)
_REMOTE_STORAGE_READ_TIMEOUT_SECONDS = _env_float(
    "AENV_REMOTE_STORAGE_READ_TIMEOUT_SECONDS", 120.0
)
_REMOTE_STORAGE_POOL_CONNECTIONS = _env_int("AENV_REMOTE_STORAGE_POOL_CONNECTIONS", 32)
_REMOTE_STORAGE_POOL_MAXSIZE = _env_int("AENV_REMOTE_STORAGE_POOL_MAXSIZE", 128)
_REMOTE_STORAGE_SESSION: Optional[requests.Session] = None


def _is_retryable_remote_storage_error(exc: Exception) -> bool:
    if isinstance(exc, RateLimitError):
        return True

    if isinstance(exc, requests.HTTPError):
        response = exc.response
        return (
            response is not None
            and response.status_code in _RETRYABLE_HTTP_STATUS_CODES
        )

    if isinstance(exc, (requests.ConnectionError, requests.Timeout)):
        return True

    if isinstance(exc, AEnvHubError):
        message = str(exc).lower()
        transient_markers = (
            "request timeout",
            "connection error",
            "request error",
            "too many requests",
        )
        if any(marker in message for marker in transient_markers):
            return True
        return any(
            f"http {status}" in message for status in _RETRYABLE_HTTP_STATUS_CODES
        )

    return False


def _remote_storage_error_summary(exc: Exception) -> str:
    if isinstance(exc, requests.HTTPError) and exc.response is not None:
        return f"HTTP {exc.response.status_code}"
    return exc.__class__.__name__


def _remote_storage_retry_delay(attempt: int) -> float:
    delay = min(
        _REMOTE_STORAGE_RETRY_MAX_SECONDS,
        _REMOTE_STORAGE_RETRY_BASE_SECONDS * (2 ** (attempt - 1)),
    )
    return delay + random.uniform(0, min(1.0, delay * 0.2))


def _with_remote_storage_retries(operation, description: str):
    for attempt in range(1, _REMOTE_STORAGE_MAX_ATTEMPTS + 1):
        try:
            return operation()
        except Exception as exc:
            if (
                attempt >= _REMOTE_STORAGE_MAX_ATTEMPTS
                or not _is_retryable_remote_storage_error(exc)
            ):
                raise
            delay = _remote_storage_retry_delay(attempt)
            print(
                f"⚠️  {description} failed with {_remote_storage_error_summary(exc)}; "
                f"retrying in {delay:.1f}s ({attempt}/{_REMOTE_STORAGE_MAX_ATTEMPTS})"
            )
            time.sleep(delay)


def _get_remote_storage_session() -> requests.Session:
    global _REMOTE_STORAGE_SESSION
    if _REMOTE_STORAGE_SESSION is None:
        session = requests.Session()
        adapter = HTTPAdapter(
            pool_connections=_REMOTE_STORAGE_POOL_CONNECTIONS,
            pool_maxsize=_REMOTE_STORAGE_POOL_MAXSIZE,
            max_retries=0,
        )
        session.mount("http://", adapter)
        session.mount("https://", adapter)
        _REMOTE_STORAGE_SESSION = session
    return _REMOTE_STORAGE_SESSION


def _load_ignore_patterns(work_dir: Path) -> list[str]:
    """Load ignore patterns from .dockerignore, falling back to builtins."""
    dockerignore = work_dir / ".dockerignore"
    patterns = list(_BUILTIN_EXCLUDE)
    if dockerignore.is_file():
        for line in dockerignore.read_text().splitlines():
            line = line.strip()
            if line and not line.startswith("#"):
                patterns.append(line)
    return patterns


def _is_excluded(rel_path: Path, patterns: list[str]) -> bool:
    """Check if a relative path matches any of the ignore patterns."""
    rel_str = rel_path.as_posix()
    parts = rel_path.parts
    for pattern in patterns:
        clean = pattern.rstrip("/")
        # Match any path component against the pattern
        if any(fnmatch.fnmatch(part, clean) for part in parts):
            return True
        # Also match the full relative path
        if fnmatch.fnmatch(rel_str, pattern) or fnmatch.fnmatch(
            rel_str, f"**/{pattern}"
        ):
            return True
    return False


@dataclass
class StorageContext:
    """Context for storage operations."""

    src_url: str
    infos: dict[str, str]
    dest_url: Optional[str] = None


@dataclass
class StorageStatus:
    state: bool
    dest_url: str


class Storage(ABC):
    """Abstract base class for storage operations."""

    @abstractmethod
    def upload(self, context: StorageContext) -> StorageStatus:
        """
        Upload file using storage context.

        Args:
            context: Storage context containing src_url and dest_url

        Returns:
            True if upload successful, False otherwise
        """
        pass

    @abstractmethod
    def download(self, context: StorageContext) -> bool:
        """
        Download file using storage context.

        Args:
            context: Storage context containing src_url and dest_url

        Returns:
            True if download successful, False otherwise
        """
        pass


class LocalStorage(Storage):
    """Local file system storage implementation with compression support."""

    def __init__(
        self,
        context: Optional[StorageContext] = None,
        compression_format: Literal["zip", "tar", "tar.gz"] = "zip",
    ):
        """
        Initialize LocalStorage with optional context and compression settings.

        Args:
            context: Storage context for configuration
            compression_format: Compression format for directories (zip, tar, tar.gz)
        """
        self.context = context
        self.compression_format = compression_format

    def upload(self, context: StorageContext) -> StorageStatus:
        """
        Upload file/directory by compressing source and copying to destination.

        For directories: Creates a compressed archive before copying
        For files: Copies directly without compression

        Args:
            context: Storage context containing src_url (source path)
                    and dest_url (destination path)

        Returns:
            True if upload was successful

        Raises:
            FileNotFoundError: If source path doesn't exist
            PermissionError: If lacking permissions to read/write
            ValueError: If compression format is invalid
            OSError: If other file system errors occur
        """
        src_path = Path(context.src_url)

        config = get_config_manager().get_storage_config()

        custom = config.get("custom", {})
        raw_prefix = custom.get("prefix", "/home/aenvs")

        default_prefix = str(Path.home() / ".aenv" / "envs")
        # Ensure prefix is safe and not root directory
        if raw_prefix in ("", "/", None):
            prefix = default_prefix
        else:
            prefix = str(Path(raw_prefix).expanduser().resolve())
            # Double check it's not root
            if prefix == "/":
                prefix = default_prefix
        infos = context.infos
        name = infos.get("name")
        version = infos.get("version")
        full_path = f"{prefix}/{name}_{version}.zip"
        dest_path = Path(full_path)

        # Validate source path exists
        if not src_path.exists():
            raise FileNotFoundError(f"Source path not found: {context.src_url}")

        # Create destination directory
        dest_path.parent.mkdir(parents=True, exist_ok=True)

        if src_path.is_dir():
            # Directory: compress before copying
            status = self._upload_directory_compressed(src_path, dest_path)
        else:
            # File: copy directly
            status = self._upload_file_direct(src_path, dest_path)

        return StorageStatus(state=status, dest_url=full_path)

    def _upload_directory_compressed(self, src_path: Path, dest_path: Path) -> bool:
        """
        Upload directory by creating compressed archive.

        Args:
            src_path: Storage context
            dest_path: Destination path
        Returns:
            True if upload successful
        """
        # Create temporary archive
        with tempfile.TemporaryDirectory() as temp_dir:
            temp_path = Path(temp_dir)

            # Determine archive name and format
            archive_name = src_path.name or "archive"
            archive_filename = f"{archive_name}.{self.compression_format}"
            archive_path = temp_path / archive_filename

            print(f"📦 Compressing directory: {src_path} → {archive_filename}")

            # Create archive based on format
            if self.compression_format == "zip":
                self._create_zip_archive(src_path, archive_path)
            elif self.compression_format == "tar":
                self._create_tar_archive(src_path, archive_path, "w")
            elif self.compression_format == "tar.gz":
                self._create_tar_archive(src_path, archive_path, "w:gz")
            else:
                raise ValueError(
                    f"Unsupported compression format: {self.compression_format}"
                )

            # Copy compressed archive to destination
            final_dest = (
                dest_path / archive_filename if dest_path.is_dir() else dest_path
            )
            shutil.copy2(archive_path, final_dest)

            print(f"✅ Successfully uploaded compressed directory: {final_dest}")
            return True

    def _upload_file_direct(self, src_path: Path, dest_path: Path) -> bool:
        """
        Upload file directly without compression.

        Args:
            src_path: Src path
            dest_path: Destination path

        Returns:
            True if upload successful
        """
        # Ensure destination is a file path
        if dest_path.is_dir():
            dest_path = dest_path / src_path.name

        shutil.copy2(src_path, dest_path)
        print(f"✅ Successfully uploaded file: {dest_path}")
        return True

    def _create_zip_archive(self, source_dir: Path, archive_path: Path) -> None:
        """Create ZIP archive from directory, respecting .dockerignore patterns."""
        ignore_patterns = _load_ignore_patterns(source_dir)
        with zipfile.ZipFile(archive_path, "w", zipfile.ZIP_DEFLATED) as zipf:
            for root, dirs, files in os.walk(source_dir):
                for file in files:
                    file_path = Path(root) / file
                    arc_path = file_path.relative_to(source_dir)
                    if not _is_excluded(arc_path, ignore_patterns):
                        zipf.write(file_path, arc_path)

    def _create_tar_archive(
        self, source_dir: Path, archive_path: Path, mode: str
    ) -> None:
        """Create TAR archive from directory."""
        with tarfile.open(archive_path, mode) as tarf:
            tarf.add(source_dir, arcname=source_dir.name)

    def download(self, context: StorageContext) -> bool:
        """
        Download file/directory by extracting from compressed archive.

        For compressed archives: Extracts to destination
        For regular files: Copies directly

        Args:
            context: Storage context containing src_url (source path)
                    and dest_url (destination path)

        Returns:
            True if download successful

        Raises:
            FileNotFoundError: If source path doesn't exist
            PermissionError: If lacking permissions to read/write
            ValueError: If archive format is unsupported
            OSError: If other file system errors occur
        """
        src_path = Path(context.src_url)
        dest_path = Path(context.dest_url)

        # Validate source path exists
        if not src_path.exists():
            raise FileNotFoundError(f"Source path not found: {context.src_url}")

        # Create destination directory
        dest_path.mkdir(parents=True, exist_ok=True)

        # Check if source is a compressed archive
        if src_path.suffix in [".zip", ".tar", ".tar.gz", ".tgz"]:
            return self._download_archive_extracted(context)
        else:
            return self._download_file_direct(context)

    def _download_archive_extracted(self, context: StorageContext) -> bool:
        """
        Download by extracting compressed archive.

        Args:
            context: Storage context

        Returns:
            True if download successful
        """
        src_path = Path(context.src_url)
        dest_path = Path(context.dest_url)

        print(f"📂 Extracting archive: {src_path}")

        # Create temporary extraction directory
        with tempfile.TemporaryDirectory() as temp_dir:
            temp_path = Path(temp_dir)

            # Extract based on archive format
            if src_path.suffix == ".zip":
                with zipfile.ZipFile(src_path, "r") as zipf:
                    zipf.extractall(temp_path)
            elif src_path.suffix == ".tar":
                with tarfile.open(src_path, "r") as tarf:
                    tarf.extractall(temp_path)
            elif src_path.suffix in [".tar.gz", ".tgz"]:
                with tarfile.open(src_path, "r:gz") as tarf:
                    tarf.extractall(temp_path)
            else:
                raise ValueError(f"Unsupported archive format: {src_path.suffix}")

            # Move extracted contents to destination
            extracted_items = list(temp_path.iterdir())
            if len(extracted_items) == 1 and extracted_items[0].is_dir():
                # Single directory extracted
                shutil.move(str(extracted_items[0]), str(dest_path))
            else:
                # Multiple items extracted
                for item in extracted_items:
                    dest_item = dest_path / item.name
                    if item.is_dir():
                        shutil.move(str(item), str(dest_item))
                    else:
                        shutil.move(str(item), str(dest_item))

        print(f"✅ Successfully extracted archive to: {dest_path}")
        return True

    def _download_file_direct(self, context: StorageContext) -> bool:
        """
        Download file directly without extraction.

        Args:
            context: Storage context

        Returns:
            True if download successful
        """
        src_path = Path(context.src_url)
        dest_path = Path(context.dest_url)

        # Ensure destination is a file path
        if dest_path.is_dir():
            dest_path = dest_path / src_path.name

        shutil.copy2(src_path, dest_path)
        print(f"✅ Successfully downloaded file: {dest_path}")
        return True

    def upload_directory(self, context: StorageContext) -> bool:
        """
        Upload directory by compressing to archive.

        Args:
            context: Storage context containing src_url (source directory)
                    and dest_url (destination path)

        Returns:
            True if upload successful
        """
        return self.upload(context)

    def exists(self, context: StorageContext) -> bool:
        """
        Check if a file or directory exists at the given path using storage context.

        Args:
            context: Storage context containing src_url (path to check)

        Returns:
            True if path exists, False otherwise
        """
        return Path(context.src_url).exists()

    def delete(self, context: StorageContext) -> bool:
        """
        Delete a file or directory using storage context.

        Args:
            context: Storage context containing src_url (path to delete)

        Returns:
            True if deletion was successful

        Raises:
            FileNotFoundError: If path doesn't exist
            PermissionError: If lacking permissions to delete
        """
        path_obj = Path(context.src_url)

        if not path_obj.exists():
            raise FileNotFoundError(f"Path not found: {context.src_url}")

        if path_obj.is_file():
            path_obj.unlink()
        else:
            shutil.rmtree(path_obj)

        print(f"✅ Successfully deleted {context.src_url}")
        return True

    def get_compression_info(self) -> dict:
        """
        Get information about current compression settings.

        Returns:
            Dictionary with compression format and supported formats
        """
        return {
            "current_format": self.compression_format,
            "supported_formats": ["zip", "tar", "tar.gz"],
            "description": {
                "zip": "ZIP format with DEFLATE compression",
                "tar": "Uncompressed TAR archive",
                "tar.gz": "Gzip compressed TAR archive",
            },
        }


class AEnvHubStorage(Storage):
    def __init__(self, session: Optional[requests.Session] = None):
        self.session = session or _get_remote_storage_session()

    def download(self, context: StorageContext) -> bool:
        """Download all files for an env from OSS to dest_url directory."""
        infos = context.infos
        name = infos.get("name")
        version = infos.get("version")
        dest_dir = Path(context.dest_url)

        hub_client = AEnvHubClient.load_client()
        code_url = infos.get("code_url", "")
        if not code_url:
            print(
                "⚠️  codeUrl is empty — this env has no source code uploaded to remote storage"
            )
            return False
        file_paths = hub_client.list_env_files(name, version, code_url=code_url)
        if not file_paths:
            print("⚠️  No files found in remote storage")
            return False

        print(f"Downloading {len(file_paths)} files...")

        def _download_one(rel_path: str) -> str:
            def _download():
                signed_url = hub_client.apply_sign_url(
                    name, version, style="read", file=rel_path
                )
                local_file = dest_dir / rel_path
                local_file.parent.mkdir(parents=True, exist_ok=True)
                response = self.session.get(
                    signed_url,
                    stream=True,
                    timeout=(
                        _REMOTE_STORAGE_CONNECT_TIMEOUT_SECONDS,
                        _REMOTE_STORAGE_READ_TIMEOUT_SECONDS,
                    ),
                )
                response.raise_for_status()
                with open(local_file, "wb") as f:
                    for chunk in response.iter_content(chunk_size=8192):
                        f.write(chunk)

            _with_remote_storage_retries(_download, f"Download {rel_path}")
            return rel_path

        done = 0
        with ThreadPoolExecutor(max_workers=8) as executor:
            futures = {executor.submit(_download_one, fp): fp for fp in file_paths}
            for future in as_completed(futures):
                rel = future.result()
                done += 1
                print(f"[{done}/{len(file_paths)}] {rel}")

        print(f"✅ Downloaded to: {dest_dir}/")
        return True

    def upload(self, context: StorageContext) -> StorageStatus:
        config = get_config_manager().get_storage_config()
        custom = config.get("custom", {})
        prefix = custom.get("prefix", "")

        work_dir = Path(context.src_url)
        infos = context.infos
        if infos:
            name = infos.get("name")
            version = infos.get("version")

        hub_client = AEnvHubClient.load_client()
        headers = {"x-oss-object-acl": "public-read-write"}

        ignore_patterns = _load_ignore_patterns(work_dir)
        files = [
            p
            for p in work_dir.rglob("*")
            if p.is_file()
            and not any(part.startswith(".") for part in p.relative_to(work_dir).parts)
            and not _is_excluded(p.relative_to(work_dir), ignore_patterns)
        ]
        print(f"Uploading {len(files)} files to remote...")

        # OSS path format is fixed: <scheme>://<host>/<prefix>/<name>-<version>/<file>
        # Get a sample signed URL upfront to extract the stable base (scheme+host+prefix).
        sample_rel = files[0].relative_to(work_dir).as_posix()
        sample_url = _with_remote_storage_retries(
            lambda: hub_client.apply_sign_url(name, version, file=sample_rel),
            f"Sign upload URL for {sample_rel}",
        )
        parsed = urlparse(sample_url)
        # Strip query string and the file portion; result is .../name-version
        base_path = parsed.path
        if base_path.endswith("/" + sample_rel):
            base_path = base_path[: -(len(sample_rel) + 1)]
        oss_base = f"{parsed.scheme}://{parsed.netloc}{base_path}"

        def _upload_one(file_path: Path) -> str:
            rel_str = file_path.relative_to(work_dir).as_posix()

            def _upload():
                oss_url = hub_client.apply_sign_url(name, version, file=rel_str)
                with open(file_path, "rb") as f:
                    response = self.session.put(
                        oss_url,
                        data=f,
                        headers=headers,
                        timeout=(
                            _REMOTE_STORAGE_CONNECT_TIMEOUT_SECONDS,
                            _REMOTE_STORAGE_READ_TIMEOUT_SECONDS,
                        ),
                    )
                    response.raise_for_status()

            _with_remote_storage_retries(_upload, f"Upload {rel_str}")
            return rel_str

        done = 0
        with ThreadPoolExecutor(max_workers=8) as executor:
            futures = {executor.submit(_upload_one, fp): fp for fp in files}
            for future in as_completed(futures):
                rel = future.result()
                done += 1
                print(f"[{done}/{len(files)}] {rel}")

        dest = oss_base
        print(f"Uploaded to: {dest}/")
        return StorageStatus(state=True, dest_url=dest)


def load_storage():
    store_config = get_config_manager().get_storage_config()
    clazz = store_config.get("type", "local")
    if clazz == "local":
        return LocalStorage()
    elif clazz == "aenv_hub":
        return AEnvHubStorage()
    raise ValueError(f"Unknown storage type: {clazz}")
