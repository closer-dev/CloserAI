"""Build the portable review from synthetic, reviewed observations only."""
from pathlib import Path
import base64
import html
import json
import statistics
import sys

ROOT = Path(__file__).resolve().parents[1]
OUT = ROOT / "research"
QUALITY = ROOT / "testdata" / "quality"
sys.path.insert(0, str(QUALITY))
import compare


def read(name):
    return json.loads((OUT / name).read_text())


def dataset():
    gold = compare.read(QUALITY / "support-cases.jsonl")
    keys = [f"Q{i:02}" for i in range(1, 51)]
    if list(gold) != keys:
        raise ValueError("unexpected control set")
    runs, summaries = [], []
    for path in [QUALITY / "results-2026-12-14" / (tag + ".jsonl")
                 for tag in ["baseline", "candidate"]] + [OUT / "local.jsonl"]:
        rows = compare.read(path)
        if rows.keys() != gold.keys() or any(v["grade"] == "ungraded" for v in rows.values()):
            raise ValueError(f"{path}: incomplete grades")
        for k, row in rows.items():
            if "ms" in row:
                row["seconds"] = row["ms"]/1000
            if row["grade"] == "pass" and row["handoff"] == bool(gold[k]["source"]):
                raise ValueError(f"{path}: wrong routing {k}")
        runs.append(rows)
        summaries.append(compare.summarize(rows, gold))
    documents = {name: (ROOT / "testdata" / "manual" / name).read_text().strip()
                 for name in ("delivery.txt", "returns.md")}
    cases = []
    for key in keys:
        trials = [{f: run[key].get(f) for f in ("answer", "seconds", "handoff", "grade", "detail", "note")}
                  for run in runs]
        for i, trial in enumerate(trials):
            raw = runs[i][key]
            trial["sources"] = ([ref["file"] for ref in raw["sources"]] if i < 2 else
                                list(documents) if raw["reason"] != "operator_requested" else [])
            if not set(trial["sources"]).issubset(documents):
                raise ValueError(f"{key}: unknown source")
        cases.append(dict(gold[key], trials=trials))
    dates = read("server.json")
    server = [dates[k] for k in ("2026-12-23", "2026-12-26")]
    if len(server) != 2 or any([v["id"] for v in r] != keys[:6] for r in server):
        raise ValueError("check server pairs")
    verification = read("verification.json")
    return dict(cases=cases, documents=documents, summaries=summaries, server=server,
                timings=[statistics.median(v["ms"] for v in r) for r in server],
                checks=verification, competitors=read("market.json"))


def render():
    font = ROOT/"web/node_modules/@fontsource-variable/onest"
    faces = []
    for variant, glyphs in [("latin", "U+0000-00FF,U+2000-206F,U+20AC,U+2116,U+2212"),
                             ("cyrillic", "U+0400-045F,U+0490-0491,U+20BD,U+2116")]:
        binary = (font/"files"/f"onest-{variant}-wght-normal.woff2").read_bytes()
        encoded = base64.b64encode(binary).decode()
        faces.append("@font-face{font-family:Onest;font-weight:100 900;font-display:swap;"
                     f"src:url(data:font/woff2;base64,{encoded}) format('woff2');unicode-range:{glyphs}"+"}")
    payload = json.dumps(dataset(), separators=(",", ":"), ensure_ascii=False).replace("<",r"\u003c")
    source = (OUT/"review.html.in").read_text()
    result = source.replace("{{FONTS}}","\n".join(faces)).replace("{{LICENSE}}",html.escape((font/"LICENSE").read_text()))
    return result.replace("{{DATA}}",payload)


if __name__ == "__main__":
    (OUT/"CloserAI-Review.html").write_text(render())
