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

"""Helpers for choosing a usable CA bundle without disabling TLS verification."""

import os
import ssl
from typing import Optional

SYSTEM_CA_BUNDLE = "/etc/ssl/cert.pem"


def _configured_default_cafile() -> Optional[str]:
    paths = ssl.get_default_verify_paths()
    return paths.cafile or paths.openssl_cafile


def ensure_default_ca_bundle(system_ca_bundle: str = SYSTEM_CA_BUNDLE) -> Optional[str]:
    """Use the system CA bundle when Framework Python points at a missing file.

    The user's explicit environment always wins. This only fills in CA bundle
    variables when Python's default cafile is unavailable and the macOS system
    bundle exists.
    """
    if os.environ.get("SSL_CERT_FILE") or os.environ.get("REQUESTS_CA_BUNDLE"):
        return None

    default_cafile = _configured_default_cafile()
    if default_cafile and os.path.exists(default_cafile):
        return None

    if not os.path.exists(system_ca_bundle):
        return None

    os.environ["SSL_CERT_FILE"] = system_ca_bundle
    os.environ["REQUESTS_CA_BUNDLE"] = system_ca_bundle
    return system_ca_bundle
