import http.client
import json
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from unittest.mock import patch

import speech


class OllamaStub(BaseHTTPRequestHandler):
    def do_HEAD(self):
        self.send_response(200)
        self.end_headers()

    def do_POST(self):
        assert self.path == "/api/embed"
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        assert body["input"] == ["проверка"]
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b'{"embeddings":[[1.0]]}')

    def log_message(self, *_):
        pass


class SpeechBoundaryTest(unittest.TestCase):
    def setUp(self):
        self.s = self.server(speech.SpeechHandler)
        self.s.authorization = "Bearer integration"
        self.s.slot = threading.BoundedSemaphore(1)
        self.upstream = self.server(OllamaStub)
        self.addCleanup(patch.stopall)
        patch.object(speech, "OLLAMA", "http://127.0.0.1:" + str(self.upstream.server_port)).start()
        self.client = http.client.HTTPConnection("127.0.0.1", self.s.server_port, timeout=3)
        self.addCleanup(self.client.close)

    def server(self, handler):
        s = ThreadingHTTPServer(("127.0.0.1", 0), handler)
        t = threading.Thread(target=s.serve_forever, kwargs={"poll_interval": .02})
        t.start()
        self.addCleanup(s.server_close)
        self.addCleanup(t.join)
        self.addCleanup(s.shutdown)
        return s

    def test_embeddings_and_health_reach_ollama(self):
        self.client.request("HEAD", "/")
        resp = self.client.getresponse()
        self.assertEqual(resp.status, 200)
        resp.read()
        self.client.request("POST", "/api/embed", json.dumps({"input": ["проверка"]}))
        self.assertEqual(json.load(self.client.getresponse()), {"embeddings": [[1.0]]})

    def test_voice_requires_key_and_bounded_payload(self):
        self.client.request("POST", "/transcribe", b"123")
        resp = self.client.getresponse()
        self.assertEqual(resp.status, 401)
        resp.read()
        self.client.request("POST", "/transcribe", b"", {"Authorization": "Bearer integration"})
        self.assertEqual(self.client.getresponse().status, 413)
