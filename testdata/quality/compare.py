"""Offline comparison. Does not call Telegram, the API or a model."""
import argparse
from collections import Counter
from datetime import datetime, timezone
import hashlib
import json
import math
from pathlib import Path
import statistics
import subprocess

ROOT = Path(__file__).resolve().parent
GRADES = ("pass", "partial", "fail", "ungraded")


def read(path):
    rows = {}
    for line in path.read_text(encoding="utf-8").splitlines():
        item = json.loads(line)
        key = item.get("id")
        if not key or key in rows:
            raise ValueError(f"{path}: missing or duplicate ID {key!r}")
        grade = item.get("grade") or "ungraded"
        if grade not in GRADES:
            raise ValueError(f"{key}: unknown grade {grade!r}")
        item["grade"] = grade
        rows[key] = item
    return rows


def summarize(rows, gold):
    if rows.keys() != gold.keys():
        raise ValueError(f"missing {sorted(gold.keys()-rows.keys())}, extra {sorted(rows.keys()-gold.keys())}")
    grades = Counter(r["grade"] for r in rows.values())
    answers = [r for k, r in rows.items() if gold[k]["source"]]
    unknown = [r for k, r in rows.items() if not gold[k]["source"]]
    times = sorted(r["seconds"] for r in rows.values() if r.get("seconds") is not None)
    usage = [r["usage"] for r in rows.values() if r.get("usage")]
    return {
        **{g: grades[g] for g in GRADES}, "total": len(rows),
        "full_answers": sum(r.get("handoff") is False and r["grade"] == "pass" for r in answers),
        "correct_handoffs": sum(r.get("handoff") is True and r["grade"] == "pass" for r in unknown),
        "extra_handoffs": sum(r.get("handoff") is True for r in answers),
        "unsupported_answers": sum(r.get("handoff") is False for r in unknown),
        "citations_covered": sum(r.get("citations_cover_gold") is True for r in answers),
        "citations_graded": sum(r.get("citations_cover_gold") is not None for r in answers),
        "usage_rows": len(usage), "provider_calls": None,
        **{k: sum(u[k] for u in usage if k in u) if any(k in u for u in usage) else None
           for k in ("prompt_tokens", "completion_tokens")},
        "median_s": statistics.median(times) if times else None,
        "p95_s": times[math.ceil(len(times)*.95)-1] if times else None,
        "ungraded_ids": [k for k, r in rows.items() if r["grade"] == "ungraded"],
    }


def compare(paths):
    gold = read(ROOT / "support-cases.jsonl")
    runs = [read(p) for p in paths]
    return {
        "mode": "offline", "date": datetime.now(timezone.utc).isoformat(),
        "report_sha": subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip(),
        "p95": "nearest rank, ceil(0.95*n)", "note": "usage_rows не доказывают число вызовов. Handoff в песочнице не подтверждает очередь.",
        "runs": [dict(summarize(run, gold), input_sha256=hashlib.sha256(p.read_bytes()).hexdigest(),
                      settings=next((r["settings"] for r in run.values() if r.get("settings", {}).get("search")),
                                    next((r["settings"] for r in run.values() if "settings" in r), None)))
                 for p, run in zip(paths, runs)],
        "transitions": {k: [dict(grade=r[k]["grade"], handoff=r[k].get("handoff"),
                                 candidates=[s.get("file") for s in r[k].get("sources", [])]) for r in runs] for k in gold},
    }


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("paths", nargs="*", type=Path)
    cli.add_argument("--out", type=Path)
    args = cli.parse_args()
    if args.paths and len(args.paths) != 2:
        cli.error("specify two runs or neither")
    paths = args.paths or [ROOT / f"results-2026-12-05{x}/run.jsonl" for x in ("", "-flash")]
    report = compare(paths)
    if not args.paths:
        for r, model in zip(report["runs"], ("qwen3:4b-instruct-2507-q4_K_M", "qwen3.8-flash")):
            r["settings"] = dict(model=model, search="bge-m3", threshold=.5, temperature=.2,
                                 max_tokens=450, prompt="2026-12-05", index_sha=None, build_sha="8a3221a" if model.startswith("qwen3:") else None)
    if args.out:
        with args.out.open("x", encoding="utf-8") as out:
            json.dump(report, out, indent=2, ensure_ascii=False)
    print(json.dumps(report, indent=2, ensure_ascii=False))
