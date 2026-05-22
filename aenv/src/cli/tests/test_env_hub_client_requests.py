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

from cli.client.aenv_hub_client import AEnvHubClient


class DummyResponse:
    status_code = 200
    text = ""

    def json(self):
        return {"success": True, "data": {"name": "bad/name%?# env", "version": "1.0.0"}}


def test_get_environment_uses_query_endpoint_for_special_names(monkeypatch):
    client = AEnvHubClient(
        base_url="http://localhost:8080/",
        api_key="no_need",
    )
    captured = {}

    def fake_request(method, url, json=None, params=None, timeout=None, **kwargs):
        captured["method"] = method
        captured["url"] = url
        captured["params"] = params
        captured["timeout"] = timeout
        return DummyResponse()

    monkeypatch.setattr(client.session, "request", fake_request)

    env = client.get_environment("bad/name%?# env", "1.0.0")

    assert env["name"] == "bad/name%?# env"
    assert captured["method"] == "GET"
    assert captured["url"] == "http://localhost:8080/env-detail"
    assert captured["params"] == {"name": "bad/name%?# env", "version": "1.0.0"}


def test_get_environment_omits_latest_version_query(monkeypatch):
    client = AEnvHubClient(
        base_url="http://localhost:8080/",
        api_key="no_need",
    )
    captured = {}

    def fake_request(method, url, json=None, params=None, timeout=None, **kwargs):
        captured["method"] = method
        captured["url"] = url
        captured["params"] = params
        captured["timeout"] = timeout
        return DummyResponse()

    monkeypatch.setattr(client.session, "request", fake_request)

    env = client.get_environment("bn-fit-modify", "latest")

    assert env["name"] == "bad/name%?# env"
    assert captured["method"] == "GET"
    assert captured["url"] == "http://localhost:8080/env-detail"
    assert captured["params"] == {"name": "bn-fit-modify"}
