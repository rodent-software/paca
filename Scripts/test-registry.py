#!/usr/bin/env python3
"""A small distribution-spec registry used by the R5 integration test.

Implements blobs, monolithic and chunked uploads, and manifests with
bearer-token auth (the token endpoint requires Basic credentials). Not a
production registry.
"""
import base64
import hashlib
import json
import os
import threading
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse


class Registry:
    def __init__(self, directory, username, password, reject_monolithic=False):
        self.directory = directory
        self.username = username
        self.password = password
        self.reject_monolithic = reject_monolithic
        self.tokens = set()
        self.uploads = {}
        self.patch_count = 0
        self.manifests = {}
        self.blob_dir = os.path.join(directory, "blobs")
        os.makedirs(self.blob_dir, exist_ok=True)

    def blob_path(self, digest):
        return os.path.join(self.blob_dir, digest.split(":")[-1])

    def has_blob(self, digest):
        return os.path.exists(self.blob_path(digest))

    def put_blob(self, digest, data):
        actual = "sha256:" + hashlib.sha256(data).hexdigest()
        if actual != digest:
            return False
        with open(self.blob_path(digest), "wb") as handle:
            handle.write(data)
        return True


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    @property
    def registry(self):
        return self.server.registry

    def challenge(self):
        port = self.server.server_address[1]
        self.send_response(401)
        self.send_header(
            "WWW-Authenticate",
            f'Bearer realm="http://127.0.0.1:{port}/token",service="paca-test"')
        self.send_header("Content-Length", "0")
        self.end_headers()

    def authorized(self):
        header = self.headers.get("Authorization", "")
        if not header.startswith("Bearer "):
            self.challenge()
            return False
        if header[7:] not in self.registry.tokens:
            self.challenge()
            return False
        return True

    def body(self):
        length = int(self.headers.get("Content-Length", "0"))
        return self.rfile.read(length) if length else b""

    def send(self, status, data=b"", headers=None):
        self.send_response(status)
        for key, value in (headers or {}).items():
            self.send_header(key, value)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        if data and self.command != "HEAD":
            self.wfile.write(data)

    def do_GET(self):
        self.dispatch()

    def do_HEAD(self):
        self.dispatch()

    def do_POST(self):
        self.dispatch()

    def do_PUT(self):
        self.dispatch()

    def do_PATCH(self):
        self.dispatch()

    def do_DELETE(self):
        self.dispatch()

    def dispatch(self):
        parsed = urlparse(self.path)
        path = parsed.path
        if path == "/token":
            return self.token()
        if path == "/v2/" or path == "/v2":
            if not self.authorized():
                return
            return self.send(200, b"{}")
        if not path.startswith("/v2/"):
            return self.send(404)
        if not self.authorized():
            return
        parts = path[len("/v2/"):].strip("/").split("/")
        if len(parts) >= 2 and parts[-2:] == ["blobs", "uploads"] and self.command == "POST":
            return self.start_upload()
        if len(parts) >= 2 and parts[-2] == "blobs" and self.command in ("GET", "HEAD"):
            return self.blob(parts[-1])
        if len(parts) >= 2 and parts[-2] == "uploads" and self.command == "PATCH":
            return self.patch_upload(parts[-1])
        if len(parts) >= 2 and parts[-2] == "uploads" and self.command == "PUT":
            return self.finish_upload(parts[-1], parsed.query)
        if len(parts) >= 2 and parts[-2] == "uploads" and self.command == "DELETE":
            self.registry.uploads.pop(parts[-1], None)
            return self.send(204)
        if len(parts) >= 2 and parts[-2] == "manifests":
            name = "/".join(parts[:-2])
            return self.manifest(name, parts[-1])
        return self.send(404)

    def token(self):
        header = self.headers.get("Authorization", "")
        if not header.startswith("Basic "):
            return self.send(401)
        try:
            user, password = base64.b64decode(header[6:]).decode().split(":", 1)
        except Exception:
            return self.send(401)
        if user != self.registry.username or password != self.registry.password:
            return self.send(401, b'{"errors":[{"code":"UNAUTHORIZED"}]}')
        token = uuid.uuid4().hex
        self.registry.tokens.add(token)
        return self.send(200, json.dumps({"token": token}).encode(),
                         {"Content-Type": "application/json"})

    def blob(self, digest):
        if not self.registry.has_blob(digest):
            return self.send(404)
        with open(self.registry.blob_path(digest), "rb") as handle:
            data = handle.read()
        self.send(200, data, {"Content-Type": "application/octet-stream"})

    def start_upload(self):
        base = urlparse(self.path).path.rstrip("/")
        upload_id = uuid.uuid4().hex
        self.registry.uploads[upload_id] = b""
        location = f"{base}/{upload_id}"
        self.send(202, b"", {"Location": location, "Docker-Upload-UUID": upload_id})

    def patch_upload(self, upload_id):
        current = self.registry.uploads.get(upload_id)
        if current is None:
            return self.send(404)
        chunk = self.body()
        content_range = self.headers.get("Content-Range")
        if content_range:
            try:
                span = content_range.split("/", 1)[0]
                start, end = (int(part) for part in span.split("-", 1))
            except ValueError:
                return self.send(416)
            if start != len(current) or end != start + len(chunk) - 1:
                detail = (f"range={content_range} current={len(current)} "
                          f"chunk={len(chunk)}").encode()
                return self.send(416, detail)
        self.registry.uploads[upload_id] = current + chunk
        self.registry.patch_count += 1
        total = len(self.registry.uploads[upload_id])
        return self.send(202, b"", {
            "Location": urlparse(self.path).path,
            "Range": f"0-{total - 1}" if total else "0-0",
            "Docker-Upload-UUID": upload_id,
        })

    def finish_upload(self, upload_id, query):
        digest = parse_qs(query).get("digest", [None])[0]
        if not digest:
            return self.send(400)
        current = self.registry.uploads.pop(upload_id, None)
        if current is None:
            return self.send(404)
        body = self.body()
        if self.registry.reject_monolithic and not current and body:
            return self.send(405, b'{"errors":[{"code":"UNSUPPORTED"}]}')
        data = current + body
        if not self.registry.put_blob(digest, data):
            return self.send(400, b'{"errors":[{"code":"DIGEST_INVALID"}]}')
        return self.send(201, b"", {"Docker-Content-Digest": digest})

    def manifest(self, name, reference):
        key = (name, reference)
        if self.command == "PUT":
            data = self.body()
            digest = "sha256:" + hashlib.sha256(data).hexdigest()
            if reference.startswith("sha256:") and reference != digest:
                return self.send(400, b'{"errors":[{"code":"DIGEST_INVALID"}]}')
            content_type = self.headers.get("Content-Type", "application/vnd.oci.image.manifest.v1+json")
            self.registry.manifests[(name, reference)] = (data, content_type)
            self.registry.manifests[(name, digest)] = (data, content_type)
            return self.send(201, b"", {
                "Docker-Content-Digest": digest,
                "Location": f"/v2/{name}/manifests/{digest}",
            })
        entry = self.registry.manifests.get(key)
        if entry is None:
            return self.send(404)
        data, content_type = entry
        digest = "sha256:" + hashlib.sha256(data).hexdigest()
        return self.send(200, data, {
            "Content-Type": content_type,
            "Docker-Content-Digest": digest,
        })


class RegistryServer:
    def __init__(self, directory, username, password, port=0, reject_monolithic=False):
        self.httpd = ThreadingHTTPServer(("127.0.0.1", port), Handler)
        self.httpd.registry = Registry(
            directory, username, password, reject_monolithic=reject_monolithic)
        self.thread = threading.Thread(target=self.httpd.serve_forever, daemon=True)

    @property
    def port(self):
        return self.httpd.server_address[1]

    def start(self):
        self.thread.start()
        return self

    def stop(self):
        self.httpd.shutdown()
        self.httpd.server_close()


if __name__ == "__main__":
    import argparse
    import tempfile

    parser = argparse.ArgumentParser()
    parser.add_argument("--dir", default=tempfile.mkdtemp(prefix="paca-registry-"))
    parser.add_argument("--username", default="user")
    parser.add_argument("--password", default="pass")
    parser.add_argument("--port", type=int, default=0)
    parser.add_argument("--reject-monolithic", action="store_true")
    args = parser.parse_args()
    server = RegistryServer(
        args.dir, args.username, args.password, args.port,
        reject_monolithic=args.reject_monolithic).start()
    print(server.port, flush=True)
    try:
        while True:
            import time
            time.sleep(3600)
    except KeyboardInterrupt:
        server.stop()
