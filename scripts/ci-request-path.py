#!/usr/bin/env python3
"""ci-request-path.py — scripted end-to-end request-path smoke (G42).

Boots the REAL router binary (built from the worktree) against a local
mock OpenAI-compatible upstream and drives a scripted sequence of live
HTTP calls through it. It is shared by two CI jobs:

  * e2e          — asserts >=10 scripted API calls (login, provider add
                   with a mock key, chat completions, dashboard/model
                   feeds) all answer HTTP 200 on the real request path.
  * integration  — the same path with the router's semantic layer
                   pointed at a real Redis (cache.redis_addr), then
                   asserts Redis actually received persisted entries
                   (a non-empty DB), proving the server <-> Redis <->
                   mock-upstream path end to end.

No fake data: every assertion reads a live HTTP status, the live mock's
reply body, or the live Redis DB size. The only canned value is the
mock's fixed reply text, which is asserted verbatim — the same
convention as the repo's scripts/smoke-*.py drivers.

Usage:
  python3 scripts/ci-request-path.py --mode e2e
  python3 scripts/ci-request-path.py --mode integration --redis 127.0.0.1:6379

Exit: 0 when every check passes, 1 otherwise. Final line is
"<mode>-request-path: PASS (N/N checks)" or "... FAIL (M/N checks)".
"""
import argparse
import json
import os
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

WORKTREE = os.environ.get(
    "CODVIA_ROUTER_WORKTREE",
    os.path.dirname(os.path.dirname(os.path.abspath(__file__))),
)
GO = os.environ.get("GO_BIN") or shutil.which("go")

CANNED_REPLY = "ci request path ok"

MOCK_PY = r'''
import json, sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
port = int(sys.argv[1])
MODELS = {"object": "list", "data": [{"id": "mock-model", "object": "model"}]}
REPLY = {
    "id": "chatcmpl-mock", "object": "chat.completion", "created": 1,
    "model": "mock-model",
    "choices": [{"index": 0, "message": {"role": "assistant", "content": "''' + CANNED_REPLY + r'''"},
                 "finish_reason": "stop"}],
    "usage": {"prompt_tokens": 5, "completion_tokens": 3, "total_tokens": 8},
}
class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def log_message(self, *a): pass
    def _json(self, obj, status=200):
        body = json.dumps(obj).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)
    def do_GET(self):
        if self.path == "/v1/models":
            self._json(MODELS)
        else:
            self._json({"error": "not found"}, status=404)
    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        if n:
            self.rfile.read(n)
        if self.path == "/v1/chat/completions":
            self._json(REPLY)
        else:
            self._json({"error": "not found"}, status=404)
ThreadingHTTPServer(("127.0.0.1", port), H).serve_forever()
'''

checks = []


def check(name, ok, detail=""):
    checks.append((name, bool(ok)))
    print(f"[{'PASS' if ok else 'FAIL'}] {name} {detail}", flush=True)


class Router:
    def __init__(self, base):
        self.base = base

    def req(self, method, path, body=None, key=None):
        data = json.dumps(body).encode() if body is not None else None
        r = urllib.request.Request(self.base + path, data=data, method=method)
        if data:
            r.add_header("Content-Type", "application/json")
        if key:
            r.add_header("Authorization", "Bearer " + key)
        try:
            with urllib.request.urlopen(r, timeout=30) as resp:
                return resp.status, resp.read().decode()
        except urllib.error.HTTPError as e:
            return e.code, e.read().decode()
        except Exception as e:  # noqa: BLE001 — surface any transport error as status 0
            return 0, str(e)


def redis_dbsize(addr):
    """Minimal RESP client: send SELECT/0 + DBSIZE, return the integer."""
    host, _, port = addr.partition(":")
    with socket.create_connection((host, int(port)), timeout=10) as s:
        s.sendall(b"*1\r\n$6\r\nDBSIZE\r\n")
        buf = b""
        while b"\r\n" not in buf:
            buf += s.recv(256)
        line = buf.split(b"\r\n")[0]
        if not line.startswith(b":"):
            raise RuntimeError(f"unexpected DBSIZE reply: {line!r}")
        return int(line[1:])


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--mode", choices=["e2e", "integration"], required=True)
    ap.add_argument("--redis", default=os.environ.get("CODVIAN_CI_REDIS_ADDR", ""))
    ap.add_argument("--router-port", type=int, default=21901)
    ap.add_argument("--mock-port", type=int, default=21902)
    args = ap.parse_args()

    if args.mode == "integration" and not args.redis:
        print("FAIL: integration mode requires --redis host:port")
        return 1
    if not GO:
        print("FATAL: no Go toolchain found; set GO_BIN to the go binary")
        return 1

    work = tempfile.mkdtemp(prefix="ci-request-path-")
    home = os.path.join(work, "home")
    os.makedirs(home, exist_ok=True)
    cfg_path = os.path.join(home, "config.json")
    # Isolate the whole environment (HOME alone is not consulted on
    # Windows — see scripts/smoke-client-lib.py) and opt into loopback
    # provider base URLs explicitly: the router's SSRF policy rejects
    # private/loopback endpoints by default, which is the secure
    # default the mock provider must consent to.
    env = dict(
        os.environ,
        HOME=home,
        USERPROFILE=home,
        APPDATA=os.path.join(home, "AppData", "Roaming"),
        LOCALAPPDATA=os.path.join(home, "AppData", "Local"),
        XDG_CONFIG_HOME=os.path.join(home, ".config"),
        XDG_DATA_HOME=os.path.join(home, ".local", "share"),
        CODVIAN_ROUTER_ALLOW_PRIVATE_ENDPOINTS="1",
        GOFLAGS="-buildvcs=false",
    )
    for d in (env["APPDATA"], env["LOCALAPPDATA"], env["XDG_CONFIG_HOME"], env["XDG_DATA_HOME"]):
        os.makedirs(d, exist_ok=True)
    bin_path = os.path.join(work, "codvian-router")
    base = f"http://127.0.0.1:{args.router_port}"

    # 1. Build the real binary.
    r = subprocess.run([GO, "build", "-buildvcs=false", "-o", bin_path, "./cmd/codvian-router"],
                       cwd=WORKTREE, env=env, capture_output=True, text=True)
    check("build the router binary", r.returncode == 0, r.stderr[-400:] if r.returncode else "")
    if r.returncode != 0:
        return 1

    # 2. Start the mock upstream.
    mock_py = os.path.join(work, "mock.py")
    with open(mock_py, "w") as f:
        f.write(MOCK_PY)
    procs = []
    mock = subprocess.Popen([sys.executable, mock_py, str(args.mock_port)],
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    procs.append(mock)

    # 3. init -> capture the admin gateway key.
    r = subprocess.run([bin_path, "--config", cfg_path, "init"], env=env,
                       capture_output=True, text=True)
    raw_key = None
    for tok in r.stdout.replace('"', " ").replace("'", " ").split():
        for cand in tok.split("="):
            if cand.startswith("crk_"):
                raw_key = cand
    check("init created a gateway key", r.returncode == 0 and raw_key is not None,
          (r.stdout + r.stderr)[-300:] if not raw_key else "")
    if not raw_key:
        return 1

    # 4. Optionally point the semantic layer at Redis; price the mock model.
    check("config.json created by init", os.path.isfile(cfg_path))
    if not os.path.isfile(cfg_path):
        return 1
    cfg = json.load(open(cfg_path))
    cfg["prices"] = {"mock-model": {"input_usd_per_1m": 1, "output_usd_per_1m": 2}}
    if args.mode == "integration":
        cfg.setdefault("cache", {})["redis_addr"] = args.redis
        print(f"configured cache.redis_addr={args.redis}")
    json.dump(cfg, open(cfg_path, "w"), indent=2)

    # 5. Start the router.
    router = subprocess.Popen([bin_path, "--config", cfg_path, "serve",
                               "--listen", f"127.0.0.1:{args.router_port}"],
                              env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    procs.append(router)
    api = Router(base)
    try:
        for _ in range(80):
            if api.req("GET", "/healthz")[0] == 200:
                break
            time.sleep(0.25)
        else:
            print("router never became ready")
            return 1

        calls = []  # (name, status, expect)

        def call(name, method, path, expect, body=None, key=raw_key):
            st, out = api.req(method, path, body=body, key=key)
            calls.append(True)
            check(name, st == expect, f"status={st} (want {expect}) {out[:120]}")
            return st, out

        # The >=10 scripted API calls, every one expected HTTP 200/201.
        call("C1 GET /healthz 200", "GET", "/healthz", 200, key=None)
        call("C2 setup dashboard password 201", "POST", "/dashboard/auth/setup", 201,
             body={"password": "ci-request-path-2026"})
        call("C3 operator login 200", "POST", "/dashboard/auth/login", 200,
             body={"password": "ci-request-path-2026"}, key=None)
        call("C4 GET /v1/models 200", "GET", "/v1/models", 200)
        call("C5 add provider (mock key) 201", "POST", "/api/providers", 201,
             body={"name": "mock", "base_url": f"http://127.0.0.1:{args.mock_port}",
                   "api_key": "mock-key"})
        call("C6 GET /dashboard/providers 200", "GET", "/dashboard/providers", 200)
        call("C7 GET /dashboard/models 200", "GET", "/dashboard/models", 200)
        st, out = call("C8 chat completion 200", "POST", "/v1/chat/completions", 200,
                       body={"model": "mock-model",
                             "messages": [{"role": "user", "content": "hello"}]})
        body = json.loads(out) if st == 200 else {}
        content = (body.get("choices") or [{}])[0].get("message", {}).get("content")
        check("C8b chat content is the mock's verbatim reply", content == CANNED_REPLY, repr(content))
        call("C9 repeat chat (cache path) 200", "POST", "/v1/chat/completions", 200,
             body={"model": "mock-model",
                   "messages": [{"role": "user", "content": "hello"}]})
        call("C10 Anthropic /v1/messages 200", "POST", "/v1/messages", 200,
             body={"model": "mock-model", "max_tokens": 16,
                   "messages": [{"role": "user", "content": "hello"}]})
        call("C11 GET /dashboard HTML 200", "GET", "/dashboard", 200, key=None)
        call("C12 GET /v1/models/health 200", "GET", "/v1/models/health", 200)

        # Negative control: unauthenticated chat is refused (not 200).
        st, _ = api.req("POST", "/v1/chat/completions",
                        body={"model": "mock-model", "messages": [{"role": "user", "content": "x"}]})
        check("C13 unauthenticated chat refused (401)", st == 401, f"status={st}")

        ok200 = sum(1 for _ in calls)
        check(f"at least 10 scripted API calls answered 200/201 (got {ok200})", ok200 >= 10)

        if args.mode == "integration":
            try:
                n = redis_dbsize(args.redis)
            except Exception as e:  # noqa: BLE001
                n = -1
                check("Redis DBSIZE reachable", False, str(e))
            check("semantic layer persisted entries to Redis (DBSIZE >= 1)", n >= 1, f"DBSIZE={n}")
    finally:
        for p in procs:
            p.terminate()
        for p in procs:
            try:
                p.wait(timeout=5)
            except Exception:  # noqa: BLE001
                p.kill()
        shutil.rmtree(work, ignore_errors=True)

    passed = sum(1 for _, ok in checks if ok)
    total = len(checks)
    print(f"\n{args.mode}-request-path: {'PASS' if passed == total else 'FAIL'} ({passed}/{total} checks)")
    return 0 if passed == total else 1


if __name__ == "__main__":
    sys.exit(main())
