"""Summarize only finalized local Go runs. See README for the invocation."""
import json
from collections import Counter
import re
import sys
from pathlib import Path


def summarize(path):
    events = [json.loads(line) for line in path.read_text().splitlines()]
    if not events or any(r["Action"] == "fail" for r in events):
        raise ValueError(f"{path}: empty or failed run")
    packages = {r["Package"] for r in events if r["Action"] == "start"}
    done = {r["Package"] for r in events if not r.get("Test") and r["Action"] in ("pass", "skip")}
    cases = {(r["Package"], r["Test"]) for r in events if r["Action"] == "run"}
    passed = {r["Package"] + ":" + r["Test"] for r in events if r["Action"] == "pass" and r.get("Test")}
    skipped = [r["Test"] for r in events if r["Action"] == "skip" and r.get("Test")]
    if not cases or packages != done or len(cases) != len(passed) + len(skipped):
        raise ValueError(f"{path}: unfinished tests")
    for test in ("TestSQL/postgres", "TestSQL/sqlite", "TestOneC", "TestLocalConcurrency",
                 "TestUpgradeFromPilot25", "TestTelegramKnowledgeWorkflow", "TestScopeMatrix",
                 "TestSearchConversationCaseAndScope", "TestAccountAccessPostgresHTTP", "TestRedirectAndCancellation",
                 "TestOperatorMarkerWithSource/Q34", "TestOperatorMarkerWithSource/Q37"):
        if not any(k.endswith(":"+test) for k in passed):
            raise ValueError("Missing check: "+test)
    groups = {}
    for key, prefix, total in [("access", ":TestTelegramKnowledgeWorkflow/access/", 28),
                               ("model", ":TestCompletionContract/", 20),
                               ("shops", ":TestOrderVisibilityMatrix/", 2)]:
        members = [k.split(prefix)[1] for k in passed if prefix in k]
        if key == "access":
            members = [k for k in members if "/" in k]
        if len(members) != total:
            raise ValueError("Incomplete matrix: "+key)
        groups[key] = len(members)
    workload = []
    for r in events:
        m = re.search(r"workers=(\d+) series=(\w+) n=(\d+) errors=(\d+) retries=(-?\d+) p50=(\S+) p95=(\S+)", r.get("Output", ""))
        if m:
            w, series, count, errors, retries, median, high = m.groups()
            workload.append(dict(workers=int(w), series=series == "true", count=int(count), errors=int(errors),
                                 retries=int(retries), p50=median, p95=high))
    expected = {(n, series, n * 100, 0, 0) for n in (1, 5, 20) for series in (True, False)}
    actual = {(r["workers"], r["series"], r["count"], r["errors"], r["retries"]) for r in workload}
    if len(workload) != 6 or actual != expected:
        raise ValueError(f"{path}: missing load runs")
    return dict(passed=len(passed), skipped=skipped, matrices=groups, workload=workload,
                packages=dict(sorted(Counter(k.split(":")[0] for k in passed).items())),
                start=events[0]["Time"], end=events[-1]["Time"])


if __name__ == "__main__":
    data = {mode: summarize(Path(sys.argv[1])/(mode+".json")) for mode in ("c", "ru", "race")}
    if not data["ru"]["packages"] == data["race"]["packages"] == data["c"]["packages"]:
        raise ValueError("Different package results")
    Path(__file__).with_name("verification.json").write_text(json.dumps(data, ensure_ascii=False, indent=2)+"\n")
    print([x["passed"] for x in data.values()])
