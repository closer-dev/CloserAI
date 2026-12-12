"""Loopback transcription endpoint for a small Russian Vosk model on the campus host."""

import ctypes
import hmac
import json
import os
import subprocess
import sys
import threading
from email import policy
from email.parser import BytesParser
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

MAX_FILE = 8 << 20
MAX_BODY = MAX_FILE + (64 << 10)
MAX_SECONDS = 180
MODEL = "vosk-model-small-ru-0.22"
SAMPLE_RATE = 16000


def transcribe(assets, audio):
    pcm = subprocess.run(
        [str(assets / "ffmpeg"), "-v", "error", "-threads", "1", "-protocol_whitelist", "pipe",
         "-f", "ogg", "-i", "pipe:0", "-t", str(MAX_SECONDS + 1), "-ac", "1", "-ar",
         str(SAMPLE_RATE), "-f", "s16le", "pipe:1"],
        input=audio, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=True, timeout=12,
    ).stdout
    if not pcm or len(pcm) > MAX_SECONDS * SAMPLE_RATE * 2:
        raise ValueError("recording length")
    lib = ctypes.CDLL(str(assets / "libvosk.so"))
    ptr, string, integer = ctypes.c_void_p, ctypes.c_char_p, ctypes.c_int
    def function(name, result, *args):
        fn = getattr(lib, "vosk_" + name)
        fn.restype, fn.argtypes = result, list(args)
        return fn
    function("set_log_level", None, integer)(-1)
    model = function("model_new", ptr, string)(os.fsencode(assets / MODEL))
    if not model:
        raise ValueError("model unavailable")
    recognizer = function("recognizer_new", ptr, ptr, ctypes.c_float)(model, SAMPLE_RATE)
    if not recognizer:
        raise ValueError("recognizer unavailable")
    accept = function("recognizer_accept_waveform", integer, ptr, string, integer)
    result = function("recognizer_result", string, ptr)
    final = function("recognizer_final_result", string, ptr)
    words = []
    for offset in range(0, len(pcm), 8000):
        chunk = pcm[offset:offset + 8000]
        status = accept(recognizer, chunk, len(chunk))
        if status < 0:
            raise ValueError("recognition failure")
        if status == 1:
            words.append(json.loads(result(recognizer)).get("text", ""))
    words.append(json.loads(final(recognizer)).get("text", ""))
    return " ".join(filter(None, words))


class SpeechHandler(BaseHTTPRequestHandler):
    def setup(self):
        super().setup()
        self.connection.settimeout(15)

    def do_POST(self):
        if self.path != "/transcribe":
            return self.send_error(404)
        if not hmac.compare_digest(self.headers.get("Authorization", ""), self.server.authorization):
            return self.send_error(401)
        try:
            size = int(self.headers.get("Content-Length", "0"))
        except ValueError:
            return self.send_error(400)
        if not 0 < size <= MAX_BODY:
            return self.send_error(413)
        if not self.server.slot.acquire(blocking=False):
            return self.send_error(503)
        try:
            kind = self.headers.get("Content-Type", "")
            if not kind.startswith("multipart/form-data;"):
                return self.send_error(415)
            data = self.rfile.read(size)
            if len(data) != size:
                return self.send_error(400)
            msg = BytesParser(policy=policy.default).parsebytes(
                ("Content-Type: " + kind + "\r\n\r\n").encode() + data)
            parts = {p.get_param("name", header="content-disposition"): p for p in msg.iter_parts()}
            audio = parts["file"].get_payload(decode=True)
            if parts["model"].get_content().strip() != MODEL:
                return self.send_error(400)
            if not audio.startswith(b"OggS") or len(audio) > MAX_FILE:
                return self.send_error(415)
            # The worker exits after each recording to release memory for BGE-M3.
            child = subprocess.run(
                [sys.executable, __file__, "decode", str(self.server.assets)], input=audio,
                stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=True, timeout=32,
                env={**os.environ, "OPENBLAS_NUM_THREADS": "1", "OMP_NUM_THREADS": "1"})
            transcript = child.stdout.decode().strip()
            if not transcript:
                return self.send_error(422)
            body = json.dumps({"text": transcript}, ensure_ascii=False).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
        except (KeyError, ValueError, TimeoutError, subprocess.SubprocessError):
            self.send_error(422)
        finally:
            self.server.slot.release()


if __name__ == "__main__":
    if sys.argv[1] == "decode":
        print(transcribe(Path(sys.argv[2]), sys.stdin.buffer.read(MAX_FILE + 1)))
    else:
        assets = Path(sys.argv[1]).resolve(strict=True)
        server = ThreadingHTTPServer(("127.0.0.1", 11439), SpeechHandler)
        server.authorization = "Bearer " + (assets / "endpoint.key").read_text().strip()
        server.assets = assets
        server.slot = threading.BoundedSemaphore(1)
        server.serve_forever()
