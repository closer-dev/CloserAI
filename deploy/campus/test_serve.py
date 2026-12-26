import http.client
import threading
import unittest
from http.server import ThreadingHTTPServer

from serve import Redirect, fixed_origin


class FixedOriginTest(unittest.TestCase):
    def test_domain_or_temporary_tunnel(self):
        self.assertEqual(fixed_origin({}), "")
        self.assertEqual(fixed_origin({"fixed_origin": "https://support.example.org"}), "https://support.example.org")
        for value in ("http://example.org", "https://example.org/next", "https://user@example.org", "https://example.org?x"):
            with self.assertRaises(ValueError):
                fixed_origin({"fixed_origin": value})


class RedirectTest(unittest.TestCase):
    def setUp(self):
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Redirect)
        self.server.https_origin = "https://test-entry.trycloudflare.com"
        self.thread = threading.Thread(target=self.server.serve_forever)
        self.thread.start()
        self.client = http.client.HTTPConnection("127.0.0.1", self.server.server_port, timeout=2)
        self.addCleanup(self.thread.join)
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)
        self.addCleanup(self.client.close)

    def test_https_redirect_preserves_route_and_query(self):
        self.client.request("GET", "/knowledge/?next=%2F")
        response = self.client.getresponse()
        self.assertEqual(response.status, 307)
        self.assertEqual(response.getheader("Location"), self.server.https_origin + "/knowledge/?next=%2F")
        self.assertEqual(response.getheader("Cache-Control"), "no-store")

    def test_request_host_does_not_override_https_origin(self):
        self.client.request("HEAD", "http://another.example/login/", headers={"Host": "another.example"})
        response = self.client.getresponse()
        self.assertEqual(response.status, 307)
        self.assertEqual(response.getheader("Location"), self.server.https_origin + "/login/")

    def test_http_login_is_not_forwarded(self):
        self.client.request("POST", "/api/auth/login", body="email=demo")
        self.assertEqual(self.client.getresponse().status, 501)

    def test_unavailable_while_tunnel_starts(self):
        self.server.https_origin = ""
        self.client.request("GET", "/login/")
        self.assertEqual(self.client.getresponse().status, 503)


if __name__ == "__main__":
    unittest.main()
