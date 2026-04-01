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
login / logout commands - Browser-based SSO login for aenv CLI.
"""
import os
import secrets
import socket
import threading
import webbrowser
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import parse_qs, urlparse

import click

from cli.utils.cli_config import get_config_manager
from cli.utils.credentials import clear_credentials, load_credentials, save_credentials

_CLI_TOKEN_KEY = "cli_token"
_CALLBACK_PATH = "/callback"
_LOGIN_TIMEOUT = 120  # seconds


def _find_free_port() -> int:
    with socket.socket() as s:
        s.bind(("", 0))
        return s.getsockname()[1]


def _hub_base_url() -> str:
    """Return envhub base URL (strip trailing slash)."""
    return get_config_manager().get_hub_config().get(
        "hub_backend", "https://compass.llm.test.shopee.io/aenv-envhub/"
    ).rstrip("/")


def _compass_base_url() -> str:
    """Derive Compass host from hub_backend."""
    hub = get_config_manager().get_hub_config().get("hub_backend", "")
    if hub:
        parsed = urlparse(hub)
        return f"{parsed.scheme}://{parsed.netloc}"
    return "https://compass.llm.test.shopee.io"


def _build_login_url(port: int, state: str) -> str:
    """
    Full login URL:
      compass/auth/login
        ?callback=<envhub>/auth/cli-callback
          ?redirect=http://localhost:PORT/callback
          &state=STATE
    """
    import urllib.parse

    hub = _hub_base_url()
    compass = _compass_base_url()

    redirect = f"http://localhost:{port}{_CALLBACK_PATH}"
    cli_callback = f"{hub}/auth/cli-callback?redirect={urllib.parse.quote(redirect, safe='')}&state={state}"
    login_url = f"{compass}/auth/login?callback={urllib.parse.quote(cli_callback, safe='')}"
    return login_url


class _CallbackHandler(BaseHTTPRequestHandler):
    """Minimal HTTP handler that captures cli_token from the callback URL."""

    result: dict = {}  # shared across handler instances via class variable
    event: threading.Event = None

    def do_GET(self):
        if not self.path.startswith(_CALLBACK_PATH):
            self._respond(404, "Not found")
            return

        params = parse_qs(urlparse(self.path).query)
        cli_token = params.get("cli_token", [None])[0]
        state = params.get("state", [None])[0]

        if cli_token:
            _CallbackHandler.result["cli_token"] = cli_token
            _CallbackHandler.result["state"] = state
            _CallbackHandler.result["username"] = params.get("username", [None])[0]
            self._respond(200, _SUCCESS_HTML)
            if _CallbackHandler.event:
                _CallbackHandler.event.set()
        else:
            self._respond(400, "Missing cli_token parameter")

    def _respond(self, status: int, body: str):
        encoded = body.encode()
        self.send_response(status)
        self.send_header("Content-Type", "text/html; charset=utf-8")
        self.send_header("Content-Length", str(len(encoded)))
        self.end_headers()
        self.wfile.write(encoded)

    def log_message(self, *args):
        pass  # suppress access logs


_SUCCESS_HTML = """<!DOCTYPE html>
<html><head><meta charset="utf-8"><title>aenv login</title>
<style>body{font-family:sans-serif;display:flex;justify-content:center;align-items:center;height:100vh;margin:0;background:#f0f4f8;}
.box{text-align:center;padding:40px;background:white;border-radius:12px;box-shadow:0 4px 24px rgba(0,0,0,.1);}
h2{color:#22c55e;}p{color:#555;}</style></head>
<body><div class="box"><h2>&#10003; Login successful</h2>
<p>You can close this tab and return to the terminal.</p></div></body></html>
"""


@click.command()
@click.option("--no-browser", is_flag=True, help="Print login URL instead of opening browser")
def login(no_browser):
    """Login to aenv hub via browser SSO (no manual cookie copy needed).

    Opens your browser, completes SSO, and saves credentials automatically.
    """
    port = _find_free_port()
    state = secrets.token_urlsafe(16)

    login_url = _build_login_url(port, state)

    # Prepare shared state for the callback handler
    _CallbackHandler.result = {}
    done_event = threading.Event()
    _CallbackHandler.event = done_event

    # Start local HTTP server
    server = HTTPServer(("localhost", port), _CallbackHandler)
    server.timeout = 1  # poll every second so we can check the event

    server_thread = threading.Thread(target=_serve_until_done, args=(server, done_event, _LOGIN_TIMEOUT), daemon=True)
    server_thread.start()

    if no_browser:
        click.echo(f"\nOpen this URL in your browser:\n  {login_url}\n")
    else:
        click.echo("Opening browser for login...")
        try:
            webbrowser.open(login_url)
        except Exception:
            click.echo(f"Could not open browser. Please visit:\n  {login_url}\n")

    click.echo(f"Waiting for login (timeout: {_LOGIN_TIMEOUT}s)...")

    server_thread.join(timeout=_LOGIN_TIMEOUT + 2)

    cli_token = _CallbackHandler.result.get("cli_token")
    returned_state = _CallbackHandler.result.get("state")

    if not cli_token:
        click.echo("❌ Login timed out or was cancelled.", err=True)
        raise click.Abort()

    if returned_state != state:
        click.echo("❌ State mismatch — possible security issue, please try again.", err=True)
        raise click.Abort()

    creds = {_CLI_TOKEN_KEY: cli_token}
    username = _CallbackHandler.result.get("username")
    if username:
        creds["username"] = username
    save_credentials(creds)
    suffix = f" as {username}" if username else ""
    click.echo(f"✅ Login successful{suffix}! Credentials saved to ~/.aenv/credentials")


def _serve_until_done(server: HTTPServer, done: threading.Event, timeout: int):
    import time
    start = time.time()
    while not done.is_set():
        server.handle_request()
        if time.time() - start > timeout:
            break
    server.server_close()


@click.command()
def logout():
    """Clear saved aenv credentials."""
    if load_credentials() is None:
        click.echo("No credentials found, already logged out.")
        return
    clear_credentials()
    click.echo("✅ Logged out, credentials cleared.")
