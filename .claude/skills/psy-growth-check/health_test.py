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


def googlebot(actions):
    def run(command, **_):
        dimension = command[command.index("--group-by") + 1]
        return answer(dimension, actions if dimension == "wafAction" else [("200", "2026-12-22", 5)])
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
        self.assertIn("Not blocked", googlebot([("allow", "2026-12-22", 9), ("bypass", "2026-12-22", 1)]))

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
