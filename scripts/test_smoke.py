"""Регрессии проверки frontend; HTTP-ответы подменяются без сетевых сокетов."""

import io
import unittest
from contextlib import redirect_stdout
from unittest.mock import patch

from smoke import Client, check_frontend

INDEX = '<div id="root"></div><script src="/assets/app.js"></script><link href="/assets/app.css">'


class Response(io.BytesIO):
    def __init__(self, body, content_type, status=200):
        super().__init__(body.encode())
        self.code = status
        self.headers = {"Content-Type": content_type}


class FrontendChecks(unittest.TestCase):
    def check_site(self, overrides=None):
        responses = {
            "/": (INDEX, "text/html; charset=utf-8", 200),
            "/assets/app.js": ("console.log('ready');", "application/javascript", 200),
            "/assets/app.css": ("body { margin: 0; }", "text/css", 200),
        }
        responses.update(overrides or {})

        def respond(request, timeout):
            path = request.full_url.removeprefix("http://localhost:3000")
            return Response(*responses[path])

        with patch("smoke.urlopen", side_effect=respond), redirect_stdout(io.StringIO()):
            check_frontend(Client("http://localhost:3000"))

    def test_valid_assets_and_javascript_mime_variants(self):
        for mime in ("application/javascript", "text/javascript; charset=utf-8", "Application/JavaScript"):
            with self.subTest(mime=mime):
                self.check_site({"/assets/app.js": ("console.log('ready');", mime, 200)})

    def test_html_fallback_for_missing_javascript_is_rejected(self):
        with self.assertRaisesRegex(RuntimeError, r"/assets/app\.js: unexpected Content-Type"):
            self.check_site({"/assets/app.js": (INDEX, "text/html", 200)})

    def test_html_fallback_for_missing_css_is_rejected(self):
        with self.assertRaisesRegex(RuntimeError, r"/assets/app\.css: unexpected Content-Type"):
            self.check_site({"/assets/app.css": (INDEX, "text/html; charset=utf-8", 200)})

    def test_missing_or_plain_text_mime_is_rejected(self):
        for mime in ("", "text/plain"):
            with self.subTest(mime=mime), self.assertRaisesRegex(RuntimeError, "Content-Type"):
                self.check_site({"/assets/app.js": ("console.log('ready');", mime, 200)})

    def test_asset_http_error_is_rejected(self):
        with self.assertRaisesRegex(RuntimeError, r"/assets/app\.js: HTTP 404"):
            self.check_site({"/assets/app.js": ("not found", "text/plain", 404)})

    def test_main_page_requires_html(self):
        with self.assertRaisesRegex(RuntimeError, r"GET /: unexpected Content-Type"):
            self.check_site({"/": (INDEX, "text/plain", 200)})


if __name__ == "__main__":
    unittest.main()
