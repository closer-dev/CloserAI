import json
from pathlib import Path
import tempfile
import unittest

import compare
import reconcile


class Reports(unittest.TestCase):
    def test_history(self):
        data = compare.compare([compare.ROOT / ("results-2026-12-05" + suffix) / "run.jsonl"
                                for suffix in ("", "-flash")])
        self.assertEqual([r["pass"] for r in data["runs"]], [39, 48])
        flash = data["runs"][1]
        self.assertEqual([flash["full_answers"], flash["correct_handoffs"]], [30, 18])
        self.assertEqual([flash["usage_rows"], flash["prompt_tokens"], flash["completion_tokens"]], [37, 12483, 4968])

    def test_bad_run(self):
        with tempfile.TemporaryDirectory() as d:
            p = Path(d) / "run"
            p.write_text('{"id":"a"}\n' * 2)
            with self.assertRaises(ValueError):
                compare.read(p)
            p.write_text(json.dumps(dict(id="a", grade="maybe")))
            with self.assertRaises(ValueError):
                compare.read(p)
            p.write_text('{"id":"a"}')
            with self.assertRaises(ValueError):
                compare.summarize(compare.read(p), {"b": {}})
            self.assertEqual(compare.read(p)["a"]["grade"], "ungraded")

    def test_reconciliation(self):
        with tempfile.TemporaryDirectory() as d:
            a, b = Path(d) / "local", Path(d) / "vendor"
            head = "request_id,cost,currency\none,0.03,RUB\ntwo,0.064,RUB\n"
            a.write_text(head + "local,0,RUB\ndup,1,RUB\ndup,1,RUB\n")
            b.write_text(head.replace("0.064", "0.068") + "external,1,RUB\n")
            report = reconcile.compare(a, b)
            self.assertEqual(report["duplicate_journal"], ["dup"])
            self.assertEqual(report["provider_minus_journal"], {"two": "0.004"})
            self.assertEqual(report["missing_provider"], ["dup", "local"])
            self.assertEqual(report["missing_journal"], ["external"])
            self.assertEqual(report["matches"], 1)
