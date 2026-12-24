"""Tests of the p95 part of summarize.py on data with a known answer.

Run: uv run --no-project --with numpy --with scipy tools/bench/test_summarize.py
"""

import math
import unittest

import summarize


def runs(version: str, totals: list[float]) -> list[dict]:
    return [{"kind": "e2e", "version": version, "total": t, "find": t / 2} for t in totals]


class P95Test(unittest.TestCase):
    def test_nearest_rank_and_interval(self):
        (p50, lo50, hi50), (p95, lo95, hi95) = summarize.percentiles(list(range(1, 101)))
        self.assertEqual((p50, p95), (50, 95))
        self.assertTrue(lo50 < 50 < hi50 and 85 < lo95 < 95 <= hi95 <= 100)
        self.assertEqual(summarize.percentiles(list(range(1, 101)))[1], (p95, lo95, hi95))

    def test_a_failed_run_counts_as_the_slowest(self):
        rs = runs("A", [10] * 90) + [{"kind": "e2e", "version": "A", "total": 1, "find": 3, "error": "x"}] * 10
        total = summarize.samples(rs, "total")
        self.assertEqual(sum(map(math.isinf, total)), 10)
        self.assertEqual(sum(map(math.isinf, summarize.samples(rs, "find"))), 0)
        self.assertEqual(sum(map(math.isinf, summarize.samples(rs, "open"))), 10)
        (p50, *_), (p95, *_) = summarize.percentiles(total)
        self.assertEqual((p50, p95), (10, math.inf))

    def test_compare(self):
        a = list(range(1, 101))
        self.assertLess(summarize.mann_whitney(a, [x + 1000 for x in a]), 1e-10)
        self.assertEqual(summarize.mann_whitney(a, a), 1.0)

    def test_report(self):
        out = summarize.p95_report(runs("A", [100] * 60) + runs("B", [200] * 60))
        self.assertIn("| total | A | 60 | 0 | 100 [100, 100] | 100 [100, 100] |", out)
        self.assertIn("| total | B | 60 | 0 | 200 [200, 200] | 200 [200, 200] |", out)
        self.assertIn("| total | A vs B |", out)
        self.assertNotIn("fewer than 59", out)
        self.assertIn("fewer than 59", summarize.p95_report(runs("A", [1] * 5)))


if __name__ == "__main__":
    unittest.main()
