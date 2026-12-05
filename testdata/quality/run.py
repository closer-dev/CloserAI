"""Run CloserAI's demo support cases through the authenticated RAG sandbox."""
import argparse
import getpass
import json
import os
import time
from http.cookiejar import CookieJar
from pathlib import Path
from urllib.error import HTTPError, URLError
from urllib.parse import urlsplit
from urllib.request import build_opener, HTTPCookieProcessor, Request


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base", required=True, help="HTTPS origin or loopback SSH tunnel")
    parser.add_argument("--email", required=True)
    parser.add_argument("--bot", required=True, help="Telegram username of the demo bot")
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--ids", nargs="+", help="Run selected case IDs")
    args = parser.parse_args()
    origin = urlsplit(args.base)
    if origin.scheme != "https" and not (
        origin.scheme == "http" and origin.hostname in {"127.0.0.1", "::1", "localhost"}
    ):
        parser.error("Use an HTTPS origin or a loopback SSH tunnel.")
    client = build_opener(HTTPCookieProcessor(CookieJar()))

    def api(path, body=None):
        data = None if body is None else json.dumps(body, ensure_ascii=False).encode()
        request = Request(args.base.rstrip("/") + "/api" + path, data=data,
                          headers={"Content-Type": "application/json"})
        with client.open(request, timeout=100) as response:
            return json.load(response)

    cases = [json.loads(line) for line in Path(__file__).with_name("support-cases.jsonl").read_text().splitlines()]
    if args.ids:
        missing = set(args.ids) - {case["id"] for case in cases}
        if missing:
            parser.error(f"Unknown IDs: {sorted(missing)}")
        cases = [case for case in cases if case["id"] in args.ids]
    api("/auth/login", {"email": args.email, "password": os.environ.get("CLOSERAI_EVAL_PASSWORD") or getpass.getpass()})
    bot = next(item for item in api("/bots") if item["username"].casefold() == args.bot.lstrip("@").casefold())
    docs = api("/documents")
    if len(docs) != 2 or {doc["filename"] for doc in docs if doc["status"] == "ready"} != {"delivery.txt", "returns.md"}:
        parser.error("Use the demo workspace with only the two indexed testdata/manual documents.")
    filenames = {doc["id"]: doc["filename"] for doc in docs}
    with args.output.open("x", encoding="utf-8") as out:
        for case in cases:
            body = {key: case[key] for key in ("question", "history") if key in case}
            started = time.monotonic()
            row = {"id": case["id"]}
            try:
                reply = api("/rag/test", {**body, "bot_id": bot["id"]})
                row.update(answer=reply["answer"], handoff=reply["handoff"], reason=reply.get("handoff_reason"),
                           sources=[{"file": filenames[src["document_id"]], "similarity": round(src["similarity"], 4)}
                                    for src in reply["sources"]])
                if "usage" in reply:
                    row["usage"] = reply["usage"]
            except (HTTPError, URLError, TimeoutError, ConnectionError) as exc:
                row["error"] = str(exc)
            row["seconds"] = round(time.monotonic() - started, 3)
            out.write(json.dumps(row, ensure_ascii=False) + "\n")
            out.flush()
            print(row["id"], row.get("reason") or ("error" if "error" in row else "answer"), row["seconds"], flush=True)


if __name__ == "__main__":
    main()
