"""Checks the local mox's CalDAV with an independent client (the `caldav` library), as a calendar app would:
discovery, a new calendar, an event found by a time range, sync after a change and a delete, a stale ETag
refused, and the calendar deleted. Run by `make local-caldav-check`; exits non-zero on the first failure.

Usage: caldav-check.py URL USER PASSWORD
"""
import datetime
import os
import sys
import uuid

import caldav


def check(cond, what):
    if not cond:
        print("FAIL:", what)
        sys.exit(1)
    print("ok:", what)


url, user, password = sys.argv[1:4]
# HTTPS is checked against the local test CA, as a phone trusting it would.
client = caldav.DAVClient(url=url, username=user, password=password, ssl_verify_cert=os.environ.get("CALDAV_CA", True))
principal = client.principal()
check(principal.url is not None, f"principal found from {url}")

name = "check-" + uuid.uuid4().hex[:8]
cal = principal.make_calendar(name="Check", cal_id=name)
check(any(str(c.url).rstrip("/").endswith(name) for c in principal.calendars()), "calendar made and listed")

day = datetime.datetime(2026, 5, 4, 9, 0, tzinfo=datetime.timezone.utc)
ev = cal.save_event(dtstart=day, dtend=day + datetime.timedelta(hours=1), summary="Review", uid="check-" + uuid.uuid4().hex)
found = cal.search(start=day - datetime.timedelta(hours=1), end=day + datetime.timedelta(hours=2), event=True)
check(len(found) == 1, "event found by its time range")
later = cal.search(start=day + datetime.timedelta(days=10), end=day + datetime.timedelta(days=11), event=True)
check(len(later) == 0, "event not found outside its time range")

objects = cal.objects_by_sync_token(load_objects=False)
check(objects.sync_token, "sync token given")
ev2 = cal.save_event(dtstart=day, dtend=day + datetime.timedelta(hours=1), summary="Team sync", uid="check-" + uuid.uuid4().hex)
updated, deleted = objects.sync()
check(len(updated) == 1 and len(deleted) == 0, "sync after a new event returns it")
ev.delete()
updated, deleted = objects.sync()
check(len(updated) == 0 and len(deleted) == 1, "sync after a delete returns the deleted event")

ev2.load()
resp = client.put(str(ev2.url), ev2.data, {"Content-Type": "text/calendar", "If-Match": '"stale"'})
check(resp.status == 412, f"stale ETag refused (status {resp.status})")

cal.delete()
check(not any(str(c.url).rstrip("/").endswith(name) for c in principal.calendars()), "calendar deleted")
print("all checks passed")
