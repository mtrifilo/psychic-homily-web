"""Self-test for health.py: no network, no credentials. Run: python3 health_test.py"""
import contextlib
import datetime as dt
import io
import json
import subprocess
import unittest
from unittest import mock

import health

TODAY = dt.date(2026, 12, 23)


def answer(dimension, rows):
    data = [{dimension: name, "timestamp": f"{day}T00:00:00Z", "vercel_request_count_count": n}
            for name, day, n in rows]
    return subprocess.CompletedProcess([], 0, json.dumps({"data": data}), "")


EVERY_DAY = [("200", f"2026-12-{day}", 5) for day in range(10, 23)]


def googlebot(actions, statuses=EVERY_DAY):
    def run(command, **_):
        dimension = command[command.index("--group-by") + 1]
        return answer(dimension, actions if dimension == "wafAction" else statuses)
    out = io.StringIO()
    with mock.patch.object(health.subprocess, "run", run), contextlib.redirect_stdout(out):
        health.section_googlebot(TODAY)
    return out.getvalue()


class Health(unittest.TestCase):
    def test_weeks_start_on_monday_and_count_their_days(self):
        rows = [("2026-12-20", {"a": 1}), ("2026-12-21", {"a": 2}), ("2026-12-21", {"b": 4}), ("2026-12-22T00:00:00Z", {"a": 3})]
        self.assertEqual(health.weekly(rows), [("2026-12-14", 1, {"a": 1}), ("2026-12-21", 2, {"a": 5, "b": 4})])

    def test_a_missing_canonical_is_not_a_difference(self):
        self.assertEqual(health.canonical_verdict({"googleCanonical": "x"}), "canonical not stated")
        self.assertEqual(health.canonical_verdict({"googleCanonical": "x", "userCanonical": "x"}), "canonical agrees")
        self.assertEqual(health.canonical_verdict({"googleCanonical": "x", "userCanonical": "y"}), "CANONICAL DIFFERS")

    def test_a_challenged_googlebot_is_reported(self):
        self.assertIn("BLOCKED BY OUR FIREWALL: challenge", googlebot([("allow", "2026-12-22", 9), ("challenge", "2026-12-22", 1)]))
        quiet = googlebot([("allow", "2026-12-22", 9), ("bypass", "2026-12-22", 1)])
        self.assertIn("No firewall blocks recorded", quiet)
        self.assertNotIn("WARNING", quiet)

    def test_silent_days_and_errors_warn(self):
        out = googlebot([("allow", "2026-12-12", 1)], [("500", "2026-12-12", 1)])
        self.assertIn("WARNING: no Googlebot requests on 12-10, 12-11, 12-13", out)
        self.assertIn("under 90% of Googlebot requests got a 200 on 12-12", out)

    def test_empty_answers_fail_every_other_section(self):
        empty = {"rows": [], "data": []}
        with mock.patch.object(health, "fetch", lambda *_: empty), mock.patch.object(health, "google_headers", dict), \
                mock.patch.dict(health.os.environ, {"VERCEL_API_KEY": "x"}), contextlib.redirect_stdout(io.StringIO()):
            for section in (health.section_search, health.section_visits, health.section_lost_pages):
                with self.subTest(section.__name__), self.assertRaises(RuntimeError):
                    section(TODAY)

    def test_the_sample_covers_every_family(self):
        urls = [f"https://x.com/shows/{n}" for n in range(100)] + ["https://x.com/venues/a", "https://x.com"]
        sample = health.spread(urls)
        self.assertEqual(len(sample), health.LOST_SAMPLE)
        self.assertIn("https://x.com/venues/a", sample)

    def test_no_googlebot_rows_is_a_failure_not_a_pass(self):
        with self.assertRaises(RuntimeError):
            googlebot([])

    def test_a_failed_section_says_so_and_fails_the_run(self):
        def broken(_):
            raise RuntimeError("no credential")
        out = io.StringIO()
        with mock.patch.object(health, "SECTIONS", (("A", broken), ("B", lambda _: print("fine")))), contextlib.redirect_stdout(out):
            self.assertEqual(health.main(), 1)
        self.assertIn("NOT READ: RuntimeError: no credential", out.getvalue())
        self.assertIn("fine", out.getvalue())


if __name__ == "__main__":
    unittest.main()
