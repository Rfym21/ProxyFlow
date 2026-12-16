#!/usr/bin/env python3
"""Verify a locally built Docker image with a disposable SQLite volume.

Usage: python3 scripts/verify-sqlite-docker.py local-image:tag
Never runs Compose or mounts project/production data.
"""
import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request


def command(*args):
    return subprocess.check_output(args, text=True).strip()


def main(image):
    key = "local-sqlite-docker"
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with tempfile.TemporaryDirectory(prefix="proxyflow-sqlite-docker-") as directory:
        root = Path(directory)
        legacy, failed = root / "old.txt", root / "failures.txt"
        legacy.write_text("http://user@node.example:80/path?q=1#keep\nhttp://failed.example:80\n")
        failed.write_text("http://failed.example:80\n")
        hashes = {p: hashlib.sha256(p.read_bytes()).hexdigest() for p in [legacy, failed]}
        settings_file = root / "initial.json"
        settings_file.write_text(json.dumps({"apiKey": key}))
        command("docker", "run", "--rm", "--pull=never", "--read-only", "--tmpfs", "/tmp", "-v", str(root) + ":/app/data",
                image, "./main", "init", "--settings", "/app/data/initial.json", "--files", "/app/data/old.txt", "--failures", "/app/data/failures.txt")
        args = ["docker", "run", "--pull=never", "--rm", "-d", "--read-only", "--tmpfs", "/tmp",
                "-v", str(root) + ":/app/data", "-p", "127.0.0.1::8281",
                "-e", "API_ENABLED=false", "-e", "API_PORT=1", "-e", "API_KEY=ignored-conflict", image]
        container = None
        base = None

        def request(path, body=None, expected=200, authenticated=True):
            headers = {"Content-Type": "application/json"}
            if authenticated:
                headers["X-API-Key"] = key
            payload = json.dumps(body).encode() if body is not None else None
            req = urllib.request.Request(base + path, data=payload, headers=headers)
            try:
                response = opener.open(req, timeout=5)
            except urllib.error.HTTPError as error:
                response = error
            with response:
                data = response.read()
                assert response.status == expected, (path, response.status, data)
                if "application/json" in response.headers.get("Content-Type", ""):
                    return json.loads(data)
                return data.decode()

        def start():
            nonlocal container, base
            container = command(*args)
            port = command("docker", "port", container, "8281/tcp").rsplit(":", 1)[1]
            base = "http://127.0.0.1:" + port
            deadline = time.monotonic() + 10
            while time.monotonic() < deadline:
                try:
                    return request("/api/status")["data"]
                except (OSError, TimeoutError):
                    time.sleep(0.03)
            raise AssertionError("container did not start")

        def stop():
            nonlocal container
            if container:
                command("docker", "stop", "-t", "10", container)
                container = None

        try:
            state = start()
            assert state["database"] == "/app/data/proxyflow.db" and state["pool_size"] == 1
            command("docker","exec",container,"./main","healthcheck")
            request("/api/proxies", authenticated=False, expected=401)
            assert request("/").startswith("<!doctype html>"), "image has no embedded console"
            imported = request("/api/import", {"content": "https://other.example:443/path?q=2#full"})["data"]
            assert imported["PoolSize"] == 2
            request("/api/proxies/delete", {"proxies": ["http://user@node.example:80/path?q=1#keep"]})
            assert request("/api/proxies?state=failed")["data"]["total"] == 1
            stop()
            for path, digest in hashes.items():
                assert hashlib.sha256(path.read_bytes()).hexdigest() == digest, "original file changed"
                # Only these synthetic inputs are removed to prove restart uses SQLite.
                path.unlink()
            state = start()
            assert state["pool_size"] == 1
            assert request("/api/proxies?state=failed")["data"]["total"] == 1
            assert request("/api/proxies?state=deleted")["data"]["total"] == 1
            request("/api/proxies/restore", {"proxies": ["http://user@node.example:80/path?q=1#keep"]})
            assert request("/api/export?format=json")["data"]["count"] == 2
            assert (root / "proxyflow.db").exists()
            print(json.dumps({"result": "PASS", "image": image, "checks": ["read-only rootfs", "temporary data volume", "migration", "original hashes", "API_KEY", "embedded console", "import", "failed/deleted states", "new-container restart without legacy files", "restore/export"]}))
        finally:
            stop()


if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit(__doc__)
    main(sys.argv[1])
