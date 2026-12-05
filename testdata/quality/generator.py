"""Isolate the Ollama generator using synthetic documents and CloserAI's system instructions."""
import argparse
import json
import time
from pathlib import Path
from urllib.request import Request, urlopen

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--model", default="qwen3:4b-instruct-2507-q4_K_M")
parser.add_argument("--output", required=True, type=Path)
args = parser.parse_args()
here = Path(__file__).resolve().parent
sample = json.loads((here / "exception-cases.json").read_text())
with args.output.open("x", encoding="utf-8") as out:
    for case in sample["cases"]:
        context = {"history": case.get("history", []), "question": case["question"], "sources": sample["sources"]}
        payload = {"model": args.model, "stream": False,
                   "messages": [{"role": "system", "content": sample["system"]},
                                {"role": "user", "content": json.dumps(context, ensure_ascii=False, separators=(",", ":"))}],
                   "options": {"temperature": 0.2, "num_predict": 450, "num_ctx": 8192}}
        request = Request("http://127.0.0.1:11434/api/chat", data=json.dumps(payload).encode(),
                          headers={"Content-Type": "application/json"})
        start = time.monotonic()
        with urlopen(request, timeout=100) as response:
            result = json.load(response)
        row = dict(id=case["id"], answer=result["message"]["content"], seconds=round(time.monotonic()-start, 3),
                   input_tokens=result["prompt_eval_count"], output_tokens=result["eval_count"])
        out.write(json.dumps(row, ensure_ascii=False) + "\n")
        out.flush()
        print(row["id"], row["seconds"], flush=True)
