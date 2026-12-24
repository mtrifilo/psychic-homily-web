#!/usr/bin/env python3
"""Growth health checks: people versus bots, Googlebot access, and lost pages.

Read-only. Prints to stdout and writes nothing. See SKILL.md, steps 2 to 4.
Each section fails on its own, and a failed section says so: a missing section
must never read as a clean one.
"""
import collections
import datetime as dt
import json
import os
import subprocess
import sys
import urllib.parse
import urllib.request
from concurrent.futures import ThreadPoolExecutor

SITE = "sc-domain:psychichomily.com"
GSC = "https://searchconsole.googleapis.com/"
VERCEL_API = "https://api.vercel.com/v1/query/web-analytics/visits/aggregate"
PROJECT = os.environ.get("VERCEL_PROJECT_ID", "prj_5Nl7trgVEwUg9pqYL14IeOLjEXHl")
TEAM = os.environ.get("VERCEL_TEAM_ID", "team_TwamRjiOUoFPT99apHURROD4")
WEEKS = 8
LOST_SAMPLE = 32
SEGMENTS = {
    "iOS": "osName eq 'iOS'",
    "google.com, no Linux": "referrerHostname eq 'google.com' and osName ne 'GNU/Linux'",
    "all (mostly bots)": None,
}


def monday(day):
    d = dt.date.fromisoformat(day[:10])
    return (d - dt.timedelta(days=d.weekday())).isoformat()


def weekly(rows):
    """Sum (day, {column: number}) pairs into Monday weeks, with a day count."""
    out, days = {}, collections.defaultdict(set)
    for day, values in rows:
        week = out.setdefault(monday(day), collections.Counter())
        week.update(values)
        days[monday(day)].add(day[:10])
    return [(w, len(days[w]), out[w]) for w in sorted(out)]


def canonical_verdict(status):
    ours, google = status.get("userCanonical"), status.get("googleCanonical")
    if not ours or not google:
        return "canonical not stated"
    return "canonical agrees" if ours == google else "CANONICAL DIFFERS"


def require(rows, what):
    """An empty answer is a failed read here: every query covers days with known traffic."""
    if not rows:
        raise RuntimeError(f"{what}: the API answered with no rows")
    return rows


def spread(urls):
    """Take URLs in turn from each page family, so one large family cannot fill the sample."""
    families = collections.OrderedDict()
    for url in urls:
        families.setdefault(url.split("/")[3] if url.count("/") > 2 else "", []).append(url)
    queues, picked = list(families.values()), []
    while queues and len(picked) < LOST_SAMPLE:
        for queue in queues:
            picked.append(queue.pop(0))
        queues = [queue for queue in queues if queue]
    return picked[:LOST_SAMPLE]


def fetch(url, headers, body=None):
    data = json.dumps(body).encode() if body is not None else None
    request = urllib.request.Request(url, data=data, headers=headers)
    with urllib.request.urlopen(request, timeout=60) as response:
        return json.load(response)


def google_headers():
    token = subprocess.run(
        ["gcloud", "auth", "application-default", "print-access-token"],
        capture_output=True, text=True, check=True,
    ).stdout.strip()
    return {
        "Authorization": f"Bearer {token}",
        "x-goog-user-project": "psychic-homily",
        "Content-Type": "application/json",
    }


def search(headers, since, until, dimensions):
    url = f"{GSC}webmasters/v3/sites/{urllib.parse.quote(SITE, safe='')}/searchAnalytics/query"
    body = {"startDate": str(since), "endDate": str(until), "dimensions": dimensions,
            "rowLimit": 25000, "dataState": "all"}
    return fetch(url, headers, body).get("rows", [])


def section_search(today):
    headers = google_headers()
    since = dt.date.fromisoformat(monday(str(today))) - dt.timedelta(weeks=WEEKS)
    rows = require(search(headers, since, today, ["date", "device"]), "search by device")
    named = []
    for row in rows:
        day, device = row["keys"]
        named.append((day, {f"{device} clicks": row["clicks"], f"{device} shown": row["impressions"]}))
    print("week        days  mobile clicks/shown  desktop clicks/shown")
    for week, days, v in weekly(named):
        print(f"{week}  {days}     {v['MOBILE clicks']:>4} / {v['MOBILE shown']:<6}        "
              f"{v['DESKTOP clicks']:>4} / {v['DESKTOP shown']}")
    print("The last 3 days are still filling in. Daily, last 21 days (mobile shown, desktop shown):")
    daily = collections.defaultdict(collections.Counter)
    for day, values in named:
        daily[day].update(values)
    print("  " + "  ".join(f"{d[5:]}:{daily[d]['MOBILE shown']},{daily[d]['DESKTOP shown']}"
                           for d in sorted(daily)[-21:]))


def section_lost_pages(today):
    headers = google_headers()
    recent_end = today - dt.timedelta(days=3)
    recent_start = recent_end - dt.timedelta(days=6)
    before_start = recent_start - dt.timedelta(days=14)
    before_end = recent_start - dt.timedelta(days=8)

    def pages(a, b):
        return {r["keys"][0]: r for r in require(search(headers, a, b, ["page"]), f"pages {a} to {b}")}

    before, recent = pages(before_start, before_end), pages(recent_start, recent_end)
    for name, a, b, group in (("before", before_start, before_end, before),
                              ("recent", recent_start, recent_end, recent)):
        shown = sum(r["impressions"] for r in group.values())
        position = sum(r["position"] * r["impressions"] for r in group.values()) / shown
        print(f"{name} {a} to {b}: {len(group)} pages shown, {shown} impressions, position {position:.1f}")
    lost = sorted((u for u in before if u not in recent), key=lambda u: -before[u]["impressions"])
    sample = spread(lost)
    print(f"{len(lost)} pages from the earlier week did not appear in the later one. Most pages rotate in "
          f"and out, so what matters is whether they are still indexed. Inspected {len(sample)} of "
          f"{len(lost)}, across page families, most shown first:")

    def inspect(url):
        body = {"inspectionUrl": url, "siteUrl": SITE}
        try:
            status = fetch(f"{GSC}v1/urlInspection/index:inspect", headers, body)["inspectionResult"]["indexStatusResult"]
        except Exception as error:  # one URL must not hide the others
            return f"NOT READ ({error})"
        return " | ".join((status.get("coverageState", "?"), status.get("pageFetchState", "?"),
                           status.get("robotsTxtState", "?"), canonical_verdict(status)))

    with ThreadPoolExecutor(8) as pool:
        for verdict, count in collections.Counter(pool.map(inspect, sample)).most_common():
            print(f"  {count:>3}  {verdict}")


def section_visits(today):
    headers = {"Authorization": f"Bearer {os.environ['VERCEL_API_KEY']}", "User-Agent": "growth-health"}
    since = dt.date.fromisoformat(monday(str(today))) - dt.timedelta(weeks=WEEKS)

    def read(item):
        name, expression = item
        query = {"teamId": TEAM, "projectId": PROJECT, "since": since, "until": today, "by": "day", "limit": 100}
        if expression:
            query["filter"] = expression
        data = fetch(f"{VERCEL_API}?{urllib.parse.urlencode(query)}", headers)["data"]
        return [(row["timestamp"], {name: row["visitors"]}) for row in require(data, name)]

    with ThreadPoolExecutor(3) as pool:
        rows = [row for part in pool.map(read, SEGMENTS.items()) for row in part]
    print("week        days  " + "  ".join(SEGMENTS))
    for week, days, v in weekly(rows):
        print(f"{week}  {days}     " + "  ".join(f"{v[name]:>{len(name)}}" for name in SEGMENTS))


def section_googlebot(today):
    vercel = os.environ.get("VERCEL_BIN", "vercel")

    def read(dimension):
        command = [vercel, "metrics", "vercel.request.count", "-a", "count", "-q", "botName:googlebot",
                   "--group-by", dimension, "-n", "20", "--since", f"{today - dt.timedelta(days=13)}T00:00:00Z",
                   "--granularity", "1d", "--project", PROJECT, "--scope", TEAM, "--json"]
        result = subprocess.run(command, capture_output=True, text=True, timeout=90, stdin=subprocess.DEVNULL)
        try:
            answer = json.loads(result.stdout)
        except ValueError:
            raise RuntimeError((result.stderr or result.stdout).strip()[-300:] or "no output") from None
        if answer.get("error"):
            raise RuntimeError(answer["error"].get("message"))
        table = collections.defaultdict(dict)
        for row in answer["data"]:
            count = row.get("vercel_request_count_count")
            if count:
                table[str(row[dimension])][row["timestamp"][5:10]] = count
        return table

    with ThreadPoolExecutor(2) as pool:
        actions, statuses = pool.map(read, ("wafAction", "httpStatus"))
    if not actions:
        raise RuntimeError("no Googlebot requests in 14 days: either the query is wrong or Google is locked out")
    # Yesterday back to 13 days ago: today is partial, and a silent day must show as zero.
    days = [(today - dt.timedelta(days=n)).strftime("%m-%d") for n in range(13, 0, -1)]
    for table in (actions, statuses):
        for name, by_day in sorted(table.items(), key=lambda item: -sum(item[1].values())):
            print(f"  {name:<10}" + "  ".join(f"{d}:{by_day.get(d, 0)}" for d in days))
    blocked = sorted(set(actions) - {"allow", "bypass", "log"})
    print(f"BLOCKED BY OUR FIREWALL: {', '.join(blocked)}. Tell the owner now." if blocked
          else "No firewall blocks recorded among the requests that arrived.")
    total = {d: sum(by_day.get(d, 0) for by_day in statuses.values()) for d in days}
    silent = [d for d in days if not total[d]]
    failing = [d for d in days if total[d] and statuses.get("200", {}).get(d, 0) < 0.9 * total[d]]
    if silent:
        print(f"WARNING: no Googlebot requests on {', '.join(silent)}. Check that Google can reach the site.")
    if failing:
        print(f"WARNING: under 90% of Googlebot requests got a 200 on {', '.join(failing)}.")


SECTIONS = (
    ("Google search by device (Search Console)", section_search),
    ("Visitor-days by week (Vercel)", section_visits),
    ("Googlebot at our firewall, 14 days (Vercel)", section_googlebot),
    ("Pages that stopped appearing in search", section_lost_pages),
)


def main():
    today = dt.datetime.now(dt.timezone.utc).date()
    failed = 0
    for title, run in SECTIONS:
        print(f"\n## {title}", flush=True)
        try:
            run(today)
        except Exception as error:
            failed += 1
            print(f"NOT READ: {type(error).__name__}: {error}")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
