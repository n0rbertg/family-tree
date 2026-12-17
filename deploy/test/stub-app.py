#!/usr/bin/env python3
"""Stand-in for the app container: echoes what nginx sent (never the secret itself)."""
import json, sys, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
EXPECT = open(sys.argv[2]).read() if len(sys.argv) > 2 else ""
class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def log_message(self, *a): pass
    def _do(self):
        n = int(self.headers.get("Content-Length") or 0)
        got = 0
        while got < n:
            chunk = self.rfile.read(min(65536, n - got))
            if not chunk: break
            got += len(chunk)
        sec = self.headers.get_all("X-FT-Proxy-Secret") or []
        want = ""
        for line in EXPECT.splitlines():
            if line.startswith("FT_PROXY_SECRET="): want = line.split("=", 1)[1]
        if len(sec) != 1 or sec[0] != want:
            body = b"forbidden\n"; code = 403
        elif self.path.startswith("/healthz"):
            body = b"ok"; code = 200
        elif self.path.startswith("/app503"):
            body = b"unavailable"; code = 503
        else:
            info = {"method": self.command, "path": self.path, "http": self.request_version, "body_bytes": got,
                    "secret": "matches proxy.env, sent once",
                    "headers": {k: self.headers.get(k) for k in
                        ["Host", "X-Real-IP", "X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host",
                         "Forwarded", "Authorization", "Connection", "Cookie"]}}
            body = (json.dumps(info, indent=1) + "\n").encode(); code = 200
        self.send_response(code)
        self.send_header("Content-Type", "application/json" if code == 200 and body != b"ok" else "text/plain")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers(); self.wfile.write(body)
    do_GET = do_POST = do_PUT = do_DELETE = _do
ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), H).serve_forever()
