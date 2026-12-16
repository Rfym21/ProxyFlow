#!/usr/bin/env python3
"""Verify a built binary using only temporary files and local synthetic upstreams.

Usage: python3 scripts/verify-storage-smoke.py /absolute/path/to/proxyflow [--serve]
--serve keeps the final isolated instance open for browser verification until Ctrl+C.
"""
from concurrent.futures import ThreadPoolExecutor
from contextlib import closing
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
import urllib.parse

binary = str(Path(sys.argv[1]).resolve())
serve = "--serve" in sys.argv[2:]
key = "local-sqlite-smoke"
hold_checks = threading.Event()
release_checks = threading.Event()
check_started = threading.Event()


class Upstream(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        if hold_checks.is_set():
            check_started.set()
            release_checks.wait(timeout=15)
        self.send_response(204)
        self.end_headers()

    def do_CONNECT(self):
        self.send_response(502)
        self.end_headers()

    def log_message(self, *_):
        pass


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


with tempfile.TemporaryDirectory(prefix="proxyflow-sqlite-smoke-") as directory:
    root = Path(directory)
    upstream = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Upstream)
    threading.Thread(target=upstream.serve_forever, daemon=True).start()
    upstream_port = upstream.server_address[1]
    urls = ["http://node-" + str(i).zfill(4) + "@127.0.0.1:" + str(upstream_port) + "/path?q=" + str(i) + "#full" for i in range(2503)]
    one, two, failed = root / "one.txt", root / "two.txt", root / "failed.txt"
    one.write_text("\n".join(urls[:1200]) + "\n")
    two.write_text("\n".join(urls[1200:]) + "\n" + urls[0] + "\n")
    failed.write_text(urls[2] + "\nsocks5://orphan.example:1080\n")
    hashes = {p: hashlib.sha256(p.read_bytes()).hexdigest() for p in [one, two, failed]}
    api_port, proxy_port = free_port(), free_port()
    base = f"http://127.0.0.1:{api_port}"
    env = dict(os.environ, PROXY_DB=str(root / "data" / "pool.db"),
               API_KEY="ignored-conflict", API_PORT="1", PROXY_PORT="1", PROXY_URLS="http://must-not-fetch.invalid")
    settings_file = root / "initial.json"
    settings_file.write_text(json.dumps({"proxyPort": str(proxy_port), "apiPort": str(api_port),
                                        "apiKey": key, "checkURL": "http://check.local/", "checkRetry": 1,
                                        "accessLog": False}))
    subprocess.run([binary, "init", "--settings", str(settings_file), "--files", f"{one},{two}",
                    "--failures", str(failed)], cwd=root, env=env, check=True, capture_output=True)
    log = (root / "server.log").open("w+")
    process = None

    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def request(path, body=None, authenticated=True, expected=200):
        headers = {"X-API-Key": key} if authenticated else {}
        payload = None
        if body is not None:
            headers["Content-Type"] = "application/json"
            payload = json.dumps(body).encode()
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
        global process
        process = subprocess.Popen([binary], cwd=root, env=env, stdout=log, stderr=log)
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            assert process.poll() is None, "service exited during startup"
            try:
                request("/api/status")
                return
            except (OSError, TimeoutError):
                time.sleep(0.03)
        raise AssertionError("service did not start")

    def stop():
        if process and process.poll() is None:
            process.send_signal(signal.SIGTERM)
            assert process.wait(timeout=10) == 0, "graceful shutdown failed"

    def export(state="active"):
        return request("/api/export?format=json&state=" + state)["data"]["proxies"]

    def check_originals():
        for path, digest in hashes.items():
            assert hashlib.sha256(path.read_bytes()).hexdigest() == digest, "original file changed"

    def concurrent_management():
        def writer(worker):
            for i in range(8):
                request("/api/import", {"content": f"http://parallel-{worker}-{i}.example:80\nhttp://parallel-shared.example:80"})

        def reader():
            for i in range(25):
                page = request(f"/api/proxies?q=node-&page={i + 1}&pageSize=31")["data"]
                assert page["count"] == len(page["proxies"]) <= 31
                assert page["total"] <= page["poolTotal"]
                assert page["totalPages"] == (page["total"] + 30) // 31

        def states():
            for _ in range(8):
                request("/api/proxies/delete", {"proxies": [urls[200]]})
                request("/api/proxies/restore", {"proxies": [urls[200]]})

        def checks():
            for _ in range(4):
                request("/api/test-proxy", {"proxy": urls[100]})

        with ThreadPoolExecutor(max_workers=8) as executor:
            futures = [executor.submit(writer, i) for i in range(4)]
            futures += [executor.submit(reader), executor.submit(reader), executor.submit(states), executor.submit(checks)]
            for future in futures:
                future.result()
        active = export()
        assert len(active) == len(set(active)) == 2535
        assert sum("parallel-" in raw for raw in active) == 33
        # Replacement must affect only this group after concurrent writes.
        request("/api/import", {"content": "https://new.example:8443/path?q=1#keep", "replace": True})
        assert len(export()) == 2502

    try:
        start()
        request("/api/proxies", authenticated=False, expected=401)
        request("/api/proxies?key=wrong", expected=401)
        for endpoint, body in [("/api/status", None), ("/api/export", None),
                               ("/api/import", {"content": urls[0]}),
                               ("/api/proxies/delete", {"proxies": [urls[0]]}),
                               ("/api/proxies/restore", {"proxies": [urls[0]]}),
                               ("/api/check-selected/start", {"proxies": [urls[0]]}),
                               ("/api/test-proxy", {"proxy": urls[0]})]:
            request(endpoint, body, authenticated=False, expected=401)
        page = request("/api/proxies?page=99999&pageSize=100")["data"]
        assert (page["total"], page["page"], page["count"]) == (2502, 26, 2)
        paged = []
        for number in range(1, 27):
            page = request(f"/api/proxies?page={number}&pageSize=100")["data"]
            assert page["count"] == len(page["proxies"]) <= 100
            assert page["total"] == page["poolTotal"] == 2502
            paged.extend(p["url"] for p in page["proxies"])
        assert len(paged) == len(set(paged)) == 2502
        assert set(paged) == set(urls) - {urls[2]}
        source = request("/api/status")["data"]
        assert source["storage"] == "sqlite" and source["migration"]["failed"] == 2
        filtered = request("/api/proxies?q=node-00&type=http&status=unknown")["data"]
        assert filtered["total"] == 99 and filtered["count"] == 20
        query = urllib.parse.urlencode({"q": "node-00", "type": "http", "status": "unknown",
                                        "country": "__UNKNOWN__", "source": str(one),
                                        "page": 2, "pageSize": 7})
        filtered = request("/api/proxies?" + query)["data"]
        assert (filtered["total"], filtered["count"], filtered["page"]) == (99, 7, 2)
        assert filtered["proxies"][0]["url"] == urls[8]
        checked = request("/api/check-selected/start", {"proxies": [urls[0], urls[100], urls[0]]})
        assert checked["data"]["total"] == 2
        deadline = time.monotonic() + 10
        while True:
            state = request("/api/check-all/status")["data"]
            if not state["running"]:
                assert state["status"] == "completed" and state["done"] == 2 and state["valid"] == 2
                break
            assert time.monotonic() < deadline, "selected check timed out"
            time.sleep(0.03)
        # Same host/user and similar URL components still form distinct full identities.
        identities = ["http://user@identity.example:80/path?q=1#one",
                      "http://user:@identity.example:80/path?q=1#one",
                      "http://user:fixture@identity.example:80/path?q=1#one",
                      "http://user@identity.example:80/other?q=1#one",
                      "http://user@identity.example:80/path?q=2#one",
                      "http://user@identity.example:80/path?q=1#two",
                      "https://us%3Aer:fixture%40value@[::1]:8443/path%2Fpart?q=x%20y#full"]
        imported = request("/api/import", {"content": "\n".join(identities + identities)})["data"]
        assert imported["Added"] == imported["Duplicates"] == len(identities)
        assert set(identities).issubset(export())
        imported = request("/api/import", {"content": "https://new.example:8443/path?q=1#keep", "replace": True})["data"]
        assert imported["Added"] == 1 and imported["PoolSize"] == 2503
        request("/api/proxies/delete", {"proxies": [urls[1]]})
        request("/api/import", {"content": urls[1]})
        assert request("/api/proxies?state=deleted")["data"]["total"] == 1
        assert set(export("failed")) == {urls[2], "socks5://orphan.example:1080"}
        # Inject an error after the replacement has cleared membership and inserted a row.
        before = export()
        with closing(sqlite3.connect(env["PROXY_DB"])) as fault, fault:
            rows_before = fault.execute("SELECT count(*) FROM proxies").fetchone()[0]
            fault.execute("CREATE TRIGGER smoke_import_failure BEFORE INSERT ON proxies WHEN NEW.host='explode.example:80' BEGIN SELECT RAISE(ABORT,'synthetic rollback'); END")
        try:
            request("/api/import", {"content": "http://temporary.example:80\nhttp://explode.example:80", "replace": True}, expected=500)
            assert export() == before, "failed replacement changed committed routing"
            with closing(sqlite3.connect(env["PROXY_DB"])) as fault:
                assert fault.execute("SELECT count(*) FROM proxies").fetchone()[0] == rows_before
        finally:
            with closing(sqlite3.connect(env["PROXY_DB"])) as fault, fault:
                fault.execute("DROP TRIGGER smoke_import_failure")
        concurrent_management()
        stop()
        # Completed migration must ignore later input edits, even invalid failure records.
        check_originals()
        one.write_text("http://must-not-reseed.example:80\n")
        failed.write_text("invalid failure must not be reread\n")
        start()
        assert request("/api/proxies")["data"]["total"] == 2502
        checked = request("/api/proxies?status=valid")["data"]
        assert checked["total"] == 2
        assert request("/api/proxies?state=failed")["data"]["total"] == 2
        request("/api/proxies/restore", {"proxies": [urls[1]]})
        assert request("/api/status")["data"]["pool_size"] == 2503
        # Kill a real process while the run is persisted and all network probes are held.
        hold_checks.set()
        run = request("/api/check-selected/start", {"proxies": [urls[0], urls[100], urls[300]]})["data"]
        assert check_started.wait(timeout=5), "check did not reach local upstream"
        assert request("/api/check-all/status")["data"]["running"]
        process.kill()
        assert process.wait(timeout=5) == -signal.SIGKILL
        hold_checks.clear()
        release_checks.set()
        assert Path(env["PROXY_DB"] + "-wal").stat().st_size > 0, "crash did not leave a WAL to recover"
        start()
        recovered = request("/api/check-all/status")["data"]
        assert recovered["id"] == run["id"] and recovered["status"] == "interrupted"
        assert recovered["done"] == 0 and not recovered["running"]
        assert request("/api/proxies?status=valid")["data"]["total"] == 2
        assert len(export()) == 2503 and len(export("failed")) == 2
        with closing(sqlite3.connect(env["PROXY_DB"])) as recovered_db:
            assert recovered_db.execute("PRAGMA integrity_check").fetchone() == ("ok",)
            assert recovered_db.execute("PRAGMA foreign_key_check").fetchall() == []
            assert recovered_db.execute("SELECT count(*) FROM legacy_imports").fetchone() == (1,)
        assert request("/").startswith("<!doctype html>"), "embedded console missing"
        subprocess.run([binary, "healthcheck"], cwd=root, env=env, check=True, capture_output=True)
        subprocess.run([binary, "healthcheck", "--check-proxy"], cwd=root, env=env, check=True, capture_output=True)
        print(json.dumps({"result": "PASS", "proxies": 2503, "api": base, "temporary_database": str(root / "data" / "pool.db"), "checks": ["migration", "original hashes", "authentication", "26 SQL pages", "combined filters", "full URL identities", "selection", "results", "import", "transaction rollback", "8 concurrent HTTP clients", "tombstones", "export", "SIGTERM restart", "SIGKILL WAL recovery", "interrupted run", "integrity/foreign keys", "embedded UI"]}), flush=True)
        if serve:
            print("Browser verification uses API key: " + key, flush=True)
            signal.signal(signal.SIGTERM, lambda *_: sys.exit(0))
            signal.signal(signal.SIGINT, lambda *_: sys.exit(0))
            threading.Event().wait()
    finally:
        stop()
        upstream.shutdown()
        log.close()
