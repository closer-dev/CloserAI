"""Evaluate a generator with a fixed set of synthetic support documents."""
import argparse
import json
import os
import time
from pathlib import Path
from urllib.error import HTTPError
from urllib.parse import urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--model", default="qwen3:4b-instruct-2507-q4_K_M")
parser.add_argument("--api-base", help="HTTPS Chat Completions base; uses LLM_CHAT_API_KEY")
parser.add_argument("--output", required=True, type=Path)
args = parser.parse_args()
class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


client = build_opener(NoRedirect)
endpoint = "http://127.0.0.1:11434/api/chat"
headers = {"Content-Type": "application/json", "User-Agent": "CloserAI/1.0"}
if args.api_base:
    url = urlsplit(args.api_base)
    key = os.environ.get("LLM_CHAT_API_KEY", "").strip()
    if url.scheme != "https" or not url.hostname or url.username or url.password or url.query or url.fragment or not key:
        parser.error("--api-base requires an HTTPS base URL and LLM_CHAT_API_KEY")
    endpoint = args.api_base.rstrip("/") + "/chat/completions"
    headers["Authorization"] = "Bearer " + key

here = Path(__file__).resolve().parent
sample = json.loads((here / "exception-cases.json").read_text())
with args.output.open("x", encoding="utf-8") as out:
    for case in sample["cases"]:
        context = {"history": case.get("history", []), "question": case["question"], "sources": sample["sources"]}
        payload = {"model": args.model, "stream": False,
                   "messages": [{"role": "system", "content": sample["system"]},
                                {"role": "user", "content": json.dumps(context, ensure_ascii=False, separators=(",", ":"))}],
                   "options": {"temperature": 0.2, "num_predict": 450, "num_ctx": 8192}}
        if args.api_base:
            del payload["options"]
            payload.update(temperature=0.2, max_tokens=450)
        request = Request(endpoint, data=json.dumps(payload).encode(), headers=headers)
        start = time.monotonic()
        try:
            with client.open(request, timeout=100) as response:
                result = json.load(response)
        except HTTPError as exc:
            raise SystemExit(f"{case['id']}: generator returned HTTP {exc.code}") from None
        row = dict(id=case["id"], seconds=round(time.monotonic()-start, 3))
        if args.api_base:
            choice = result["choices"][0]
            row.update(answer=choice["message"]["content"], finish_reason=choice["finish_reason"],
                       usage={k: result["usage"][k] for k in ("prompt_tokens", "completion_tokens", "total_tokens")})
        else:
            row.update(answer=result["message"]["content"], input_tokens=result["prompt_eval_count"],
                       output_tokens=result["eval_count"])
        out.write(json.dumps(row, ensure_ascii=False) + "\n")
        out.flush()
        print(row["id"], row["seconds"], flush=True)
