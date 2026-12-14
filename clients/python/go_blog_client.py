"""Minimal Python client for the go-blog API (Ed25519-signed requests).

    pip install cryptography
    from go_blog_client import BlogClient
    c = BlogClient("https://www.example.com/api/blog", "writer", "writer.key")
    url = c.upload_image("cover.jpg")
    c.create({"lang": "fr", "title": "Titre", "body": "Texte **Markdown**",
              "categories": ["news"], "image": url})
    c.update("fr", "titre", {"draft": False})

Or with a bearer token: BlogClient(base_url, token="…").
"""
import base64
import hashlib
import json
import mimetypes
import os
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid


class BlogError(Exception):
    def __init__(self, status, message):
        super().__init__(f"{status}: {message}")
        self.status = status
        self.message = message


class BlogClient:
    def __init__(self, base_url, key_id=None, key_file=None, token=None, timeout=300):
        self.base_url = base_url.rstrip("/")
        self.key_id = key_id
        self.token = token
        self.timeout = timeout
        self.key = None
        if key_file:
            from cryptography.hazmat.primitives.serialization import load_pem_private_key
            with open(key_file, "rb") as f:
                self.key = load_pem_private_key(f.read(), password=None)

    def request(self, method, path, body=b"", content_type=None, headers=None):
        url = self.base_url + "/" + path.lstrip("/")
        req = urllib.request.Request(url, data=body or None, method=method)
        if content_type:
            req.add_header("Content-Type", content_type)
        for k, v in (headers or {}).items():
            req.add_header(k, v)
        if self.key is not None:
            parsed = urllib.parse.urlsplit(url)
            uri = parsed.path + ("?" + parsed.query if parsed.query else "")
            ts = str(int(time.time()))
            msg = "\n".join(["go-blog-v1", method, uri, ts, hashlib.sha256(body or b"").hexdigest()])
            req.add_header("X-Blog-Key-Id", self.key_id)
            req.add_header("X-Blog-Timestamp", ts)
            req.add_header("X-Blog-Signature", base64.b64encode(self.key.sign(msg.encode())).decode())
        elif self.token:
            req.add_header("Authorization", "Bearer " + self.token)
        try:
            with urllib.request.urlopen(req, timeout=self.timeout) as res:
                data = res.read()
                return (json.loads(data) if data else None), res.headers
        except urllib.error.HTTPError as e:
            try:
                msg = json.loads(e.read()).get("error", "")
            except Exception:
                msg = e.reason
            raise BlogError(e.code, msg) from None

    def meta(self):
        return self.request("GET", "meta")[0]

    def list(self, **query):
        q = urllib.parse.urlencode({k: v for k, v in query.items() if v})
        return self.request("GET", "posts" + ("?" + q if q else ""))[0]

    def get(self, lang, slug):
        data, headers = self.request("GET", f"posts/{lang}/{urllib.parse.quote(slug)}")
        return data, headers.get("ETag")

    def create(self, post):
        return self.request("POST", "posts", json.dumps(post).encode(), "application/json")[0]

    def update(self, lang, slug, fields, etag=None):
        h = {"If-Match": etag} if etag else None
        return self.request("PATCH", f"posts/{lang}/{urllib.parse.quote(slug)}",
                            json.dumps(fields).encode(), "application/json", h)[0]

    def delete(self, lang, slug):
        self.request("DELETE", f"posts/{lang}/{urllib.parse.quote(slug)}")

    def upload_image(self, path):
        boundary = uuid.uuid4().hex
        ctype = mimetypes.guess_type(path)[0] or "application/octet-stream"
        with open(path, "rb") as f:
            data = f.read()
        body = (f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"{os.path.basename(path)}\"\r\n"
                f"Content-Type: {ctype}\r\n\r\n").encode() + data + f"\r\n--{boundary}--\r\n".encode()
        return self.request("POST", "images", body, f"multipart/form-data; boundary={boundary}")[0]["url"]
