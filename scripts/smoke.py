"""Проверяет запущенную связку через frontend. Использует только демо-аккаунты.

Создаёт диалог и одну синтетическую заявку; записи остаются в истории.
Запуск: python scripts/smoke.py --url http://localhost:3000
"""

import argparse
import json
import re
from datetime import datetime, timedelta, timezone
from urllib.error import HTTPError
from urllib.request import Request, urlopen


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


class Client:
    def __init__(self, url):
        self.url = url.rstrip("/")
        self.sessions = []

    def call(self, path, token="", method="GET", body=None, status=200, content_types=None):
        headers = {"Authorization": f"Bearer {token}"} if token else {}
        data = None
        if body is not None:
            headers["Content-Type"] = "application/json"
            data = json.dumps(body).encode()
        request = Request(self.url + path, data=data, headers=headers, method=method)
        try:
            response = urlopen(request, timeout=155)
        except HTTPError as error:
            response = error
        with response:
            raw = response.read()
            actual = response.code
            content_type = response.headers.get("Content-Type", "")
        require(actual == status, f"{method} {path}: HTTP {actual}, expected {status}")
        if content_types is not None:
            media_type = content_type.partition(";")[0].strip().lower()
            require(
                media_type in content_types,
                f"{method} {path}: unexpected Content-Type {content_type!r}; "
                f"expected one of {content_types}",
            )
        if not raw:
            return None
        return json.loads(raw) if "application/json" in content_type else raw.decode()

    def login(self, login, password):
        result = self.call(
            "/api/auth/login",
            method="POST",
            body={"login": login, "password": password},
        )
        token = result["access_token"]
        self.sessions.append(token)
        return token

    def cleanup(self):
        for token in self.sessions:
            try:
                self.call("/api/auth/logout", token, "POST", status=204)
            except (OSError, RuntimeError, ValueError):
                print("WARN: could not close a temporary demo session")


def check_frontend(client):
    html = client.call("/", content_types=("text/html",))
    require('id="root"' in html, "Frontend HTML is missing the React root")
    assets = re.findall(r'(?:src|href)="(/assets/[^\"]+)"', html)
    require(
        any(path.endswith(".js") for path in assets), "Production JavaScript is missing"
    )
    for path in assets:
        if path.endswith(".js"):
            client.call(path, content_types=("application/javascript", "text/javascript"))
        elif path.endswith(".css"):
            client.call(path, content_types=("text/css",))
        else:
            client.call(path)
    print("PASS: production frontend and static assets")


def check(client):
    client.call("/api/auth/me", status=401)
    client.call("/api/not-a-route", status=404)

    first = client.login("intern1", "intern-one-demo")
    second = client.login("intern2", "intern-two-demo")
    require(
        client.call("/api/auth/me", first)["id"]
        != client.call("/api/auth/me", second)["id"],
        "Demo users must be different",
    )
    conversation = client.call("/api/conversations", first, "POST", status=201)["id"]
    prefix = f"/api/conversations/{conversation}"
    client.call(prefix + "/messages", second, status=404)
    client.call(prefix + "/actions", second, status=404)
    print("PASS: login and conversation isolation")

    knowledge = client.call(
        prefix + "/messages", first, "POST", {"message": "Как настроить avito-cli?"}
    )
    require(
        knowledge.get("reply")
        and knowledge.get("sources")
        and not knowledge.get("error"),
        "Knowledge response has no sources or contains an error",
    )
    question = client.call(
        prefix + "/messages", first, "POST", {"message": "Хочу отгул"}
    )
    require(
        not question.get("actions") and not question.get("error"),
        "A date-less request must not create an action",
    )
    date = (
        (datetime.now(timezone(timedelta(hours=3))) + timedelta(days=1))
        .date()
        .isoformat()
    )
    prepared = client.call(
        prefix + "/messages", first, "POST", {"message": f"Хочу отгул на {date}"}
    )
    require(
        not prepared.get("error") and len(prepared.get("actions", [])) == 1,
        "Expected one leave draft",
    )
    draft = prepared["actions"][0]
    require(
        draft["status"] == "needs_confirmation"
        and draft["args"]["date"] == date
        and not draft.get("result"),
        "Draft must require confirmation and have the requested date",
    )
    action_path = f"/api/actions/{draft['id']}"
    client.call(action_path, second, status=404)
    client.call(action_path + "/confirm", second, "POST", status=404)
    client.call(action_path + "/confirm", first, "POST", {}, status=400)
    print("PASS: sources, date clarification, draft and confirmation boundary")

    completed = client.call(action_path + "/confirm", first, "POST")
    require(not completed.get("error"), "Confirmation returned an agent error")
    saved = client.call(action_path, first)["action"]
    require(
        saved["status"] == "done" and saved["result"]["status"] == "submitted",
        "Leave request was not submitted",
    )
    require(
        saved["result"]["date"] == date and saved["result"]["is_test_data"],
        "Result must refer to the requested date and mock service",
    )
    client.call(action_path + "/confirm", first, "POST")
    require(
        client.call(action_path, first)["action"] == saved,
        "Repeated confirmation changed the stored result",
    )
    restored = client.call(prefix + "/actions", first)["actions"]
    require(
        len(restored) == 1 and restored[0] == saved,
        "Restored cards differ from the stored result",
    )
    history = client.call(prefix + "/messages", first)["messages"]
    require(
        any(message.get("sources") for message in history), "Sources were not persisted"
    )
    print("PASS: execution, repeat confirmation and persisted history/result")
    client.call("/api/auth/logout", first, "POST", status=204)
    client.call("/api/auth/me", first, status=401)
    print("PASS: logout revokes the session")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", default="http://localhost:3000")
    parser.add_argument(
        "--api-only",
        action="store_true",
        help="Проверить только Go API; не подтверждает работу frontend/Nginx",
    )
    args = parser.parse_args()
    client = Client(args.url)
    try:
        if not args.api_only:
            check_frontend(client)
        check(client)
        print("All smoke checks passed (synthetic data, fake model expected).")
    finally:
        client.cleanup()


if __name__ == "__main__":
    main()
