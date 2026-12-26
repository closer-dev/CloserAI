"""Cross-check the published claims with the source rows and the generated file."""
import json
import statistics
import unittest

import build


class ReportTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.data = build.dataset()

    def test_decisions(self):
        cases = self.data["cases"]
        self.assertEqual(len(cases), 50)
        self.assertEqual(sum(bool(x["source"]) for x in cases), 32)
        for i, expected in enumerate([(26, 14, 1, 4), (30, 18, 1, 0), (12, 15, 18, 3)]):
            pairs = [(bool(x["source"]), x["trials"][i]) for x in cases]
            actual = (
                sum(known and t["grade"] == "pass" for known, t in pairs),
                sum(not known and t["grade"] == "pass" for known, t in pairs),
                sum(known and t["handoff"] for known, t in pairs),
                sum(not known and not t["handoff"] for known, t in pairs),
            )
            self.assertEqual(actual, expected)
            self.assertTrue(all(t["seconds"] >= 0 and t["answer"] for _, t in pairs))
            self.assertEqual(self.data["summaries"][i]["pass"], expected[0] + expected[1])

    def test_answer_counts(self):
        for i, count in enumerate([35, 31, 17]):
            trials = [q["trials"][i] for q in self.data["cases"]]
            self.assertEqual(sum(not t["handoff"] for t in trials), count)
        local = [q["trials"][2] for q in self.data["cases"] if q["source"]]
        for detail, n in {"no_answer": 7, "invalid_citation": 6, "fact_conflict": 5}.items():
            self.assertEqual(sum(x["detail"] == detail for x in local), n)
        self.assertAlmostEqual(self.data["summaries"][2]["median_s"], 23.206)

    def test_pairing(self):
        changes = {1: [], -1: []}
        for q in self.data["cases"]:
            before, after, local = q["trials"]
            delta = int(after["grade"] == "pass") - int(before["grade"] == "pass")
            if delta:
                changes[delta].append(q["id"])
            if q["id"] in ("Q34", "Q37"):
                self.assertIn("НЕЕД_ОПЕРАТОР", local["answer"])
                self.assertFalse(local["handoff"])
        self.assertEqual(len(changes[1]), 9)
        self.assertEqual(changes[-1], ["Q23"])

    def test_times(self):
        for i, (median, p95) in enumerate([(3.38, 8.09), (2.81, 7.97)]):
            seconds = sorted(q["trials"][i]["seconds"] for q in self.data["cases"])
            self.assertEqual(round(statistics.median(seconds), 2), median)
            self.assertEqual(round(seconds[47], 2), p95)
        self.assertEqual(self.data["timings"], [17805, 2839.5])
        older, newer = self.data["server"]
        self.assertEqual(newer[0]["search"], 9844)
        self.assertEqual(newer[0]["ms"], 12797)
        self.assertTrue(all(0 < r["search"] <= r["ms"] for r in older + newer))
        self.assertTrue(all(not r["stage"] and not r["handoff"] and r["cited"] == 1 for r in newer))

    def test_runs(self):
        for run in self.data["checks"].values():
            self.assertEqual(run["passed"], sum(run["packages"].values()))
            self.assertEqual(len(run["skipped"]), 7)
            self.assertEqual(run["matrices"], dict(access=28, model=20, shops=2))
            self.assertEqual(sum(r["count"] for r in run["workload"]), 5200)
            self.assertFalse(any(r["errors"] or r["retries"] for r in run["workload"]))

    def test_sources(self):
        vendors = self.data["competitors"]
        self.assertEqual(len({v["name"] for v in vendors}), 6)
        for v in vendors:
            self.assertTrue(v["links"])
            for label, url in v["links"]:
                self.assertTrue(label and url.startswith("https://"))

    def test_file(self):
        review = (build.OUT / "CloserAI-Review.html").read_text()
        self.assertEqual(review == build.render(), True, "rebuild the report")
        data = review.split('id="data">', 1)[1].split('</script>', 1)[0]
        self.assertEqual(json.loads(data), self.data)
        self.assertNotIn("{{DATA}}", review)
        self.assertLess(len(review.encode()), 1_000_000)


if __name__ == "__main__":
    unittest.main()
