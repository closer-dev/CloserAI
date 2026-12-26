"""Run CloserAI, local embeddings and a fixed or temporary HTTPS entrance on the campus host."""

import fcntl
import json
import os
import re
import signal
import socket
import subprocess
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlsplit


QUICK_ORIGIN = re.compile(r"https://[a-z0-9-]+\.trycloudflare\.com")
APP_ADDR = "127.0.0.1:8002"
OLLAMA_ADDR = "127.0.0.1:11438"


class Redirect(BaseHTTPRequestHandler):
    def do_GET(self):
        origin = self.server.https_origin
        if not origin:
            self.send_error(503, "HTTPS entrance is starting")
            return
        path = urlsplit(self.path)
        suffix = "/" + path.path.lstrip("/")
        if path.query:
            suffix += "?" + path.query
        self.send_response(307)
        self.send_header("Location", origin + suffix)
        self.send_header("Cache-Control", "no-store")
        self.send_header("Content-Length", "0")
        self.end_headers()

    do_HEAD = do_GET

    def log_message(self, *_):
        pass


def speech_listening():
    try:
        with socket.create_connection(("127.0.0.1", 11439), timeout=0.5):
            return True
    except OSError:
        return False


def serve(root):
    os.umask(0o077)
    runtime = root / "runtime"
    with (runtime / "serve.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        settings = json.loads((runtime / "settings.json").read_text())
        app = (root / settings["app"]).resolve(strict=True)
        if app.parent != root or settings["environment"]["TG_MODE"] != "polling":
            raise ValueError("campus Quick Tunnel deployment requires the project binary and Telegram polling")
        run_services(root, runtime, app, settings)


def fixed_origin(settings):
    origin = settings.get("fixed_origin", "")
    if origin and not re.fullmatch(r"https://(?:[a-z0-9][a-z0-9-]*\.)+[a-z]{2,63}", origin):
        raise ValueError("fixed_origin must be an HTTPS domain without a path")
    return origin


def run_services(root, runtime, app, settings):
    origin = fixed_origin(settings)
    gateway = ThreadingHTTPServer(("0.0.0.0", 8000), Redirect)
    gateway.https_origin = origin
    if origin:
        (runtime / "https-url").write_text(origin + "\n")
    stop = threading.Event()
    signal.signal(signal.SIGTERM, lambda *_: stop.set())
    signal.signal(signal.SIGINT, lambda *_: stop.set())
    http_thread = threading.Thread(target=gateway.serve_forever, daemon=True)
    http_thread.start()
    processes = {}

    def start(name, command, env=None, cwd=None, rotate=False):
        log = runtime / (name + ".log")
        if rotate and log.exists():
            log.replace(runtime / (name + ".previous.log"))
        with log.open("ab") as output:
            process = subprocess.Popen(command, env=env, cwd=cwd, stdin=subprocess.DEVNULL,
                                       stdout=output, stderr=subprocess.STDOUT)
        processes[name] = process
        return process

    def running(name):
        return name in processes and processes[name].poll() is None

    try:
        while not stop.is_set():
            if settings.get("speech_assets") and not running("speech") and not speech_listening():
                start("speech", [sys.executable, str(runtime / "speech.py"), settings["speech_assets"],
                                 settings["environment"]["LLM_EMBED_MODEL"]])
            if not running("ollama"):
                start("ollama", ["nice", "-n", "5", "/usr/local/bin/ollama", "serve"], env={
                    **os.environ, "OLLAMA_HOST": OLLAMA_ADDR, "OLLAMA_MODELS": str(runtime / "models"),
                    "OLLAMA_KEEP_ALIVE": "30m", "OLLAMA_NUM_PARALLEL": "1", "OLLAMA_MAX_LOADED_MODELS": "1",
                })
            if not settings.get("fixed_origin") and not running("tunnel"):
                gateway.https_origin = ""
                (runtime / "https-url").unlink(missing_ok=True)
                start("tunnel", [str(runtime / "cloudflared"), "tunnel", "--no-autoupdate",
                                 "--protocol", "http2", "--url", "http://" + APP_ADDR,
                                 "--metrics", "127.0.0.1:20242"], rotate=True)
            if not gateway.https_origin:
                log = (runtime / "tunnel.log").read_text(errors="replace")
                origin = QUICK_ORIGIN.search(log)
                if origin and "Registered tunnel connection" in log:
                    gateway.https_origin = origin.group()
                    (runtime / "https-url").write_text(gateway.https_origin + "\n")
            if gateway.https_origin and not running("app"):
                env = {**settings["environment"], "PUBLIC_URL": gateway.https_origin,
                       "HTTP_ADDR": APP_ADDR, "OLLAMA_URL": "http://127.0.0.1:11439" if settings.get("speech_assets") else "http://" + OLLAMA_ADDR}
                process = start("app", [str(app)], env=env, cwd=settings["cwd"])
                temp = root / "production.pid.new"
                temp.write_text(str(process.pid) + "\n")
                temp.replace(root / "production.pid")
            stop.wait(3)
    finally:
        gateway.shutdown()
        gateway.server_close()
        for name in ("app", "tunnel", "ollama", "speech"):
            if running(name):
                child = processes[name]
                child.terminate()
                try:
                    child.wait(timeout=15)
                except subprocess.TimeoutExpired:
                    child.kill()
                    child.wait()


if __name__ == "__main__":
    serve(Path(sys.argv[1]).resolve(strict=True))
