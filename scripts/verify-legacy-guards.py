#!/usr/bin/env python3
"""Check explicit late migration and source reactivation using disposable processes.

Usage: python3 scripts/verify-legacy-guards.py /absolute/path/to/proxyflow
All database files, subscriptions and legacy inputs are local test fixtures.
"""
from contextlib import closing, contextmanager
import hashlib
import http.server
import json
import os
from pathlib import Path
import signal
import socket
import sqlite3
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request


FULL_URL = "http://user@old-node.example/path?q=1#keep"
ALIAS = "http://user:@old-node.example"


class Subscription(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        data = (FULL_URL + "\n").encode()
        self.send_response(200)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, *_):
        pass


def free_port():
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        return listener.getsockname()[1]


class Instance:
    def __init__(self, binary, root, source):
        self.binary, self.root, self.source = binary, root, source
        self.db = root / "pool.db"
        self.env = dict(os.environ, PROXY_DB=str(self.db))
        self.key = "legacy-guard-fixture"
        self.api_port, proxy_port = free_port(), free_port()
        self.base = f"http://127.0.0.1:{self.api_port}"
        self.process = None
        self.log = (root / "server.log").open("w+")
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        settings = root / "initial.json"
        settings.write_text(json.dumps({"apiPort": str(self.api_port), "proxyPort": str(proxy_port),
                                        "apiKey": self.key, "proxyURLs": [source],
                                        "proxyURLIntervalSeconds": 0, "accessLog": False}))
        self.command("init", "--settings", str(settings))

    def command(self, *args, expected=0):
        result = subprocess.run([self.binary, *args], cwd=self.root, env=self.env,
                                capture_output=True, text=True, timeout=15)
        assert result.returncode == expected, (args[0], result.returncode, result.stderr)
        return result

    def request(self, path, body=None, expected=200, token=None):
        headers = {"X-API-Key": self.key if token is None else token, "Content-Type": "application/json"}
        payload = json.dumps(body).encode() if body is not None else None
        method = "PUT" if path == "/api/settings" and body is not None else None
        request = urllib.request.Request(self.base + path, data=payload, headers=headers, method=method)
        try:
            response = self.opener.open(request, timeout=5)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            data = response.read()
            assert response.status == expected, (path, response.status, data)
            return json.loads(data)

    def wait_size(self, size):
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            assert self.process.poll() is None, "service exited"
            try:
                if self.request("/api/status")["data"]["pool_size"] == size:
                    return
            except (OSError, TimeoutError):
                pass
            time.sleep(0.02)
        raise AssertionError("pool size did not converge to " + str(size))

    def start(self, size):
        self.process = subprocess.Popen([self.binary], cwd=self.root, env=self.env, stdout=self.log, stderr=self.log)
        self.wait_size(size)

    def stop(self):
        if self.process is not None and self.process.poll() is None:
            self.process.send_signal(signal.SIGTERM)
            assert self.process.wait(timeout=10) == 0


@contextmanager
def instance(binary, source):
    with tempfile.TemporaryDirectory(prefix="proxyflow-legacy-guard-") as directory:
        service = Instance(binary, Path(directory), source)
        try:
            yield service
        finally:
            service.stop()
            service.log.close()


def main(binary):
    upstream = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Subscription)
    threading.Thread(target=upstream.serve_forever, daemon=True).start()
    source = f"http://127.0.0.1:{upstream.server_port}/list"
    try:
        with instance(binary, source) as service:
            service.start(1)
            service.stop()
            failure = service.root / "failed.txt"
            failure.write_text(ALIAS + "\n")
            digest = hashlib.sha256(failure.read_bytes()).hexdigest()
            rejected = service.command("migrate-legacy", "--failures", str(failure), expected=1)
            assert "legacy failure mapping required" in rejected.stderr
            assert hashlib.sha256(failure.read_bytes()).hexdigest() == digest
            with closing(sqlite3.connect(service.db)) as database:
                assert database.execute("SELECT count(*) FROM legacy_imports").fetchone() == (0,)
                assert database.execute("SELECT count(*) FROM legacy_failures").fetchone() == (0,)
                assert database.execute("SELECT state FROM proxies WHERE url=?", (FULL_URL,)).fetchone() == ("active",)
            # Only this synthetic input is changed for a complete-URL retry.
            failure.write_text(FULL_URL + "\n")
            service.command("migrate-legacy", "--failures", str(failure))
            service.start(0)
            failed = service.request("/api/export?state=failed&format=json")["data"]["proxies"]
            assert FULL_URL in failed

        with instance(binary, source) as service:
            service.start(1)
            first = service.request("/api/settings")["data"]
            service.request("/api/settings", {"revision": first["revision"], "settings": {"proxyURLs": []}})
            service.wait_size(0)
            service.stop()
            failure = service.root / "failed.txt"
            failure.write_text(ALIAS + "\n")
            service.command("migrate-legacy", "--failures", str(failure))
            service.start(0)
            before = service.request("/api/settings")["data"]
            update = {"revision": before["revision"], "settings": {"proxyURLs": [source], "maxIdleConns": 0},
                      "newAPIKey": "legacy-guard-rotated"}
            service.request("/api/settings", update, expected=409)
            after = service.request("/api/settings")["data"]
            assert after["revision"] == before["revision"] and after["settings"] == before["settings"]
            service.wait_size(0)
            records = service.request("/api/legacy-failures")["data"]["failures"]
            assert len(records) == 1 and records[0]["raw"] == ALIAS
            service.request("/api/legacy-failures/resolve", {"id": records[0]["id"],
                            "bindings": [{"url": FULL_URL, "disposition": "allowed"}]})
            service.request("/api/settings", update)
            old_key = service.key
            service.key = update["newAPIKey"]
            service.request("/api/status", token=old_key, expected=401)
            service.wait_size(1)
            service.stop()
            service.start(1)
            assert service.request("/api/settings")["data"]["settings"]["proxyURLs"] == [source]
        print(json.dumps({"result": "PASS", "checks": ["late migration rejects unresolved active identity",
              "migration evidence/marker rollback", "original hash", "complete-URL retry",
              "disabled-source reactivation rejected", "settings/revision/key rollback",
              "explicit mapping enables source", "key rotation", "restart preserves decisions"]}))
    finally:
        upstream.shutdown()
        upstream.server_close()


if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit(__doc__)
    main(str(Path(sys.argv[1]).resolve()))
