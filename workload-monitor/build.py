# Fetch the API-tasks and Bugs tabs -> public/data.json (only the tracked PEOPLE). Prints CHANGED / UNCHANGED.
import csv, io, json, re, sys, urllib.request, datetime, os
SHEET = "https://docs.google.com/spreadsheets/d/1cclg5LTdEuXpVhyeGif1Pwa91A5KWBvgqb2oS-vo4r4/export?format=csv&gid="
# kind -> (tab gid, column renames so both tabs read the same; Bugs names a few columns differently)
TABS = {
    "task": ("1792652539", {}),
    "bug": ("1627729137", {"Name": "Task", "Due date": "Due Date", "วันที่แจ้ง Bug": "Created Date"}),
}
OUT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "public", "data.json")
PEOPLE = ["Foon", "Captain", "Doome", "Plub", "Nemo"]
CANON = {p.lower(): p for p in PEOPLE}
KEEP_DONE_DAYS = 100  # page only shows recent finished work; older done rows are dropped
DT = re.compile(r"^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$")

def iso(s):  # sheet times are Bangkok local; impossible dates (2026-17-12) -> None, the page can't format them
    s = s.strip()
    try:
        datetime.datetime.strptime(s, "%Y-%m-%d %H:%M")
    except ValueError:
        return None
    return s.replace(" ", "T") + ":00+07:00" if DT.match(s) else None

def owners(d):  # who is actually doing it; fall back to assignee
    names = [n.strip().lower() for n in (d["Doing"] or d["Assignee"]).split(",")]
    return [CANON[n] for n in names if n in CANON]

now = datetime.datetime.now(datetime.timezone(datetime.timedelta(hours=7)))
cutoff = (now - datetime.timedelta(days=KEEP_DONE_DAYS)).strftime("%Y-%m-%d %H:%M")
tasks = []
for kind, (gid, rename) in TABS.items():
    rows = list(csv.reader(io.StringIO(urllib.request.urlopen(SHEET + gid, timeout=30).read().decode("utf-8"))))
    hdr = [rename.get(h, h) for h in rows[1]]
    assert {"ID", "Task", "Status", "Due Date", "Doing"} <= set(hdr), f"{kind} tab columns changed: {hdr[:20]}"
    n = 0
    for r in rows[2:]:
        d = dict(zip(hdr, r))
        if not d.get("ID") or not (who := owners(d)):
            continue
        n += 1
        if d["Status"].startswith("6") and not (DT.match(d["วันที่ Demo ผ่าน"]) and d["วันที่ Demo ผ่าน"] >= cutoff):
            continue
        t = {
            "id": d["ID"], "kind": kind, "t": (d["Task"].strip().splitlines() or [""])[0][:160], "who": who,
            "st": d["Status"].strip(), "act": d["Action"].strip(),
            "typ": re.sub(r"^\W+", "", d["Type"]).strip(), "grp": d["Group"].strip(),
            "cr": iso(d["Created Date"]), "due": iso(d["Due Date"]),
            "start": iso(d["วันที่เริ่มทำ"]), "done": iso(d["วันที่ Demo ผ่าน"]),
            "urg": d["Urgent"] == "TRUE", "blk": d["Blocked"] == "TRUE",
        }
        if t["blk"]:  # reason + since-date only matter for blocked rows
            t["why"], t["since"] = d["Blocked Issue"].strip(), d["Blocked Date"].strip()
        tasks.append(t)
    assert n > 20, f"suspiciously few {kind} rows: {n}"  # guard against a broken export wiping the page

stamp = now.isoformat(timespec="seconds")
try:
    old = json.load(open(OUT, encoding="utf-8"))
    changed, updated = old["tasks"] != tasks, old["updated"]
except (FileNotFoundError, ValueError, KeyError):
    changed, updated = True, stamp
if changed:
    updated = stamp
# "checked" = last successful pull (what the page shows); "updated" = last time the data actually changed
body = ",\n".join(json.dumps(t, ensure_ascii=False) for t in tasks)
open(OUT + ".tmp", "w", encoding="utf-8").write('{"updated": "%s", "checked": "%s", "tasks": [\n%s\n]}\n' % (updated, stamp, body))
os.replace(OUT + ".tmp", OUT)  # atomic, so the server never hands out a half-written file
print("CHANGED" if changed else "UNCHANGED", len(tasks))
