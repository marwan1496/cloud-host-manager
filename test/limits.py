#!/usr/bin/env python3
# Copyright (C) 2026 Marwan Shokry
# SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE
"""Checks the limits of a package on a freshly installed panel, on a server
whose disk is ext4. Run as root on the server:
   python3 limits.py panel.test owner <password>"""
import http.client, json, os, pwd, re, ssl, subprocess, sys, time
HOST, ADMIN, PW = sys.argv[1:4]
fails = 0
def ok(name, cond, info=""):
    global fails
    fails += not cond
    print(("PASS " if cond else "FAIL ") + name, "" if cond else str(info)[:600], flush=True)
class S:
    def __init__(s, u, p): s.cookie = ""; s("POST", "/api/login", {"username": u, "password": p})
    def __call__(s, m, path, body=None):
        c = http.client.HTTPSConnection(HOST, 8443, context=ssl._create_unverified_context(), timeout=900)
        c.request(m, path, json.dumps(body) if body is not None else None, {"X-Panel": "1", **({"Cookie": s.cookie} if s.cookie else {})})
        r = c.getresponse(); d = r.read()
        for v in r.msg.get_all("Set-Cookie") or []: s.cookie = v.split(";")[0]
        return r.status, json.loads(d)
def sh(*a, **k): r = subprocess.run(a, capture_output=True, text=True, **k); return r.returncode, (r.stdout + r.stderr).strip()
def until(fn, secs=60):
    end = time.time() + secs
    while time.time() < end:
        if fn(): return True
        time.sleep(1)
    return False
def cg(unit, f):
    try: return open(f"/sys/fs/cgroup{sh('systemctl', 'show', unit, '-p', 'ControlGroup', '--value')[1]}/{f}").read().strip()
    except OSError as e: return str(e)
P = "customer-password-1"; a = S(ADMIN, PW)

# the package a new server starts with, and the default
ps = a("GET", "/api/plans")[1]; std = [p for p in ps if p["default"]]
ok("a new server has a default package with every limit", len(std) == 1 and min(std[0][k] for k in ("mem_mb", "cpu_pct", "disk_mb")) > 0 and std[0]["disk_mode"] == "auto", ps)
c, r = a("POST", "/api/accounts", {"username": "easy", "password": P, "role": "customer", "email": "easy@example.net"})
ok("an account without a package gets the default one", c == 200 and a("GET", f"/api/accounts/{r['id']}")[1]["plan"]["name"] == std[0]["name"], r)

# the server's disk, and the estimate
t = time.time(); c, r = a("POST", "/api/disk"); ok("measure the disk", c == 200, r); print("     took %.0fs" % (time.time() - t))
d = a("GET", "/api/disk?cpu=100")[1]; print("    ", d)
ok("the disk has a speed", d["limits"] and d["at"] and min(d["server"].values()) > 0, d)
ok("the estimate is a part of it", all(0 < d["estimate"][k] <= max(d["server"][k] * .52, 200) for k in d["server"]), d)
io = cg("panel-easy.slice", "io.max") if sh("systemctl", "start", "panel-easy.slice")[0] == 0 else ""
ok("the estimate reaches the account", f"rbps={d['estimate']['read_mb'] * 1000000}" in io and f"wiops={d['estimate']['write_ops']}" in io, io)

# a package with small limits
base = {"name": "Limits", "mem_mb": 512, "cpu_pct": 50, "max_sites": 3, "max_mailboxes": 0, "max_databases": 9, "disk_mb": 400, "mail_mb": 0, "terminal": True, "web_conf": True, "mail_hour": 5, "mail_day": 50, "disk_mode": "own", "disk_mbs": 5, "disk_ops": 100}
ok("wrong disk speeds are refused", all(a("POST", "/api/plans", {**base, **x})[0] == 400 for x in ({"disk_mbs": 0}, {"disk_ops": 3}, {"disk_mode": "fast"})))
a("POST", "/api/plans", base); base["id"] = [p for p in a("GET", "/api/plans")[1] if p["name"] == "Limits"][0]["id"]
c, r = a("POST", "/api/accounts", {"username": "heavy", "password": P, "role": "customer", "email": "heavy@example.net", "plan_id": base["id"]}); ok("create the account", c == 200, r); hid = r["id"]
H = S("heavy", P)
info = lambda: a("GET", f"/api/accounts/{hid}")[1]["account"]
sh("systemctl", "start", "panel-heavy.slice")
ok("processor, memory and disk limits are set", cg("panel-heavy.slice", "cpu.max") == "50000 100000" and cg("panel-heavy.slice", "memory.max") == str(512 << 20) and "rbps=5000000 wbps=5000000 riops=100 wiops=100" in cg("panel-heavy.slice", "io.max"), [cg("panel-heavy.slice", f) for f in ("cpu.max", "memory.max", "io.max")])
inside = lambda *cmd: sh("systemd-run", "-q", "--wait", "--pipe", "--slice=panel-heavy.slice", *cmd)
# reads and writes past the system's memory, or like a normal program ("files")
IO = """import mmap, os, random, sys, time
op, size, n, f = sys.argv[1], int(sys.argv[2]), int(sys.argv[3]), sys.argv[4]
b = mmap.mmap(-1, size); b.write(os.urandom(size)); t = time.time()
if op == "files":
    h = open(f, "wb"); [h.write(b[:]) for _ in range(n)]; h.flush(); os.fsync(h.fileno())
else:
    d = os.open(f, os.O_RDWR | os.O_CREAT | os.O_DIRECT, 0o600)
    for i in range(n):
        at = (random.randrange(20 << 20) // size if op == "random" else i) * size
        os.pwritev(d, [b], at) if op == "write" else os.preadv(d, [b], at)
print(time.time() - t)"""
SPEED = "/srv/panel/heavy/speed"
def speed(*a, where=inside):
    c, r = where("python3", "-c", IO, *map(str, a))
    return float(r) if c == 0 else r
near = lambda s, least: isinstance(s, float) and least * .8 < s < least * 2
s = speed("write", 1 << 20, 30, SPEED); ok("writing 30 MB at 5 MB a second takes 6 seconds", near(s, 6), s)
s = speed("files", 1 << 20, 30, SPEED); ok("so does writing the way programs do", near(s, 6), s)
s = speed("read", 1 << 20, 30, SPEED); ok("reading is held to 5 MB a second", near(s, 6), s)
s = speed("random", 4096, 500, SPEED); ok("500 small reads at 100 a second take 5 seconds", near(s, 5), s)
os.remove(SPEED)
s = speed("write", 1 << 20, 30, "/srv/panel/.free", where=sh); os.remove("/srv/panel/.free"); ok("the rest of the server is not held back", isinstance(s, float) and s < 4, s)
c0 = int(re.search(r"usage_usec (\d+)", cg("panel-heavy.slice", "cpu.stat"))[1]); inside("sh", "-c", "for i in 1 2 3; do timeout 6 sh -c 'while :; do :; done' & done; wait")
used = (int(re.search(r"usage_usec (\d+)", cg("panel-heavy.slice", "cpu.stat"))[1]) - c0) / 1e6; ok("three busy programs share half a processor", 1.5 < used < 5, used)
c, r = inside("python3", "-c", "x = bytearray(900 << 20); print('fits')"); ok("a program that needs too much memory is stopped", c != 0 and "fits" not in r, (c, r))
a("POST", "/api/plans", {**base, "disk_mode": "none"}); ok("no limit lifts the disk limit", "rbps=5000000" not in cg("panel-heavy.slice", "io.max") and "wiops=100" not in cg("panel-heavy.slice", "io.max"), cg("panel-heavy.slice", "io.max"))
a("POST", "/api/plans", base)

# the shared database servers and everything customers use together
pgu = [x.split()[0] for x in sh("systemctl", "list-units", "--plain", "--no-legend", "postgresql@*-customers.service")[1].splitlines()][0]
for u in ("mariadb.service", pgu):
    ok(f"{u} has limits of its own", cg(u, "memory.max").isdigit() and cg(u, "cpu.max")[:3] != "max" and "wbps=" in cg(u, "io.max") and "wbps=max" not in cg(u, "io.max"), [cg(u, f) for f in ("memory.max", "cpu.max", "io.max")])
total = os.sysconf("SC_PAGE_SIZE") * os.sysconf("SC_PHYS_PAGES"); ok("part of the memory stays free for the server", total * .5 < int(cg("panel.slice", "memory.max")) < total * .9, cg("panel.slice", "memory.max"))

# databases
db = {k: H("POST", f"/api/accounts/{hid}/databases", {"name": "big", "kind": k})[1] if k == "mysql" else H("POST", f"/api/accounts/{hid}/databases", {"name": "pbig", "kind": k})[1] for k in ("mysql", "postgres")}
def my(q, extra=()): return sh("runuser", "-u", "heavy", "--", "mariadb", "--no-defaults", "-u", "heavy_big", "-N", "-B", *extra, "heavy_big", input=q, env={**os.environ, "MYSQL_PWD": db["mysql"]["password"]})
def pg(q): return sh("psql", "-X", "-tA", "-h", "/var/lib/panel-postgres", "-p", "5433", "-U", "heavy_pbig", "-d", "heavy_pbig", "-v", "ON_ERROR_STOP=1", input=q, env={**os.environ, "PGPASSWORD": db["postgres"]["password"]})
ok("MySQL stops long queries", my("SELECT @@max_statement_time;")[1].startswith("120"), my("SELECT @@max_statement_time;"))
ok("PostgreSQL stops long queries", pg("show statement_timeout;")[1] == "2min", pg("show statement_timeout;"))
login = ["mariadb", "--no-defaults", "--skip-ssl", "-u", "heavy_big", "-e"]; as_heavy = {**os.environ, "MYSQL_PWD": db["mysql"]["password"]}
hold = [subprocess.Popen([*login, "SELECT SLEEP(100)", "heavy_big"], env=as_heavy, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) for _ in range(30)]
got = until(lambda: sh("mariadb", "-N", "-e", "SELECT COUNT(*) FROM information_schema.processlist WHERE user='heavy_big'")[1] == "30", 90)
c, r = sh(*login, "SELECT 1", "heavy_big", env=as_heavy); ok("a MySQL database gets 30 connections and no more", got and c != 0 and "max_user_connections" in r, (got, r))
for h in hold: h.kill()
sh("mariadb", "-e", "KILL USER 'heavy_big'@'localhost'")
again = lambda: a("POST", "/api/plans", base) # saving a package measures the storage again
again(); ok("databases count toward the storage", until(lambda: info()["db_used"] > 1 << 20) and info()["disk_used"] >= info()["db_used"] and not info()["disk_full"], info())
fill = "SET SESSION max_statement_time=0; CREATE TABLE IF NOT EXISTS fill (id INT AUTO_INCREMENT PRIMARY KEY, x MEDIUMBLOB); INSERT INTO fill (x) SELECT REPEAT(UUID(), 27000) FROM seq_1_to_420; ANALYZE TABLE fill;"
c, r = my(fill); ok("fill the MySQL database with 400 MB", c == 0, r)
again(); ok("the storage is full", until(lambda: info()["disk_full"]), info())
c, r = my("INSERT INTO fill (x) VALUES ('more');"); ok("full: MySQL refuses new rows", c != 0 and "INSERT command denied" in r, r)
c, r = my("CREATE TABLE more (x INT);"); ok("full: MySQL refuses new tables", c != 0 and "denied" in r, r)
c, r = my("SELECT COUNT(*) FROM fill; UPDATE fill SET x='y' WHERE id=1;"); ok("full: MySQL still reads and changes", c == 0 and r == "420", r)
c, r = pg("create table t (x int);"); ok("full: PostgreSQL is read-only", c != 0 and "read-only" in r, r)
u = pwd.getpwnam("heavy"); os.makedirs("/srv/panel/heavy/t", exist_ok=True); os.chown("/srv/panel/heavy/t", u.pw_uid, u.pw_gid)
def files(mb): return sh("runuser", "-u", "heavy", "--", "python3", "-c", f"f = open('/srv/panel/heavy/t/x', 'wb'); [f.write(bytes(1 << 20)) for _ in range({mb})]; f.close()")
c, r = files(20); ok("full: the file system refuses new files", c != 0 and "quota" in r.lower(), r); sh("rm", "-f", "/srv/panel/heavy/t/x")
c, r = H("POST", f"/api/accounts/{hid}/databases", {"name": "more", "kind": "mysql"}); ok("full: no new databases", c == 400 and "full" in str(r), r)
c, r = H("POST", f"/api/accounts/{hid}/sites", {"domain": "full-heavy.com", "kind": "static"}); ok("full: no new websites", c == 400 and "full" in str(r), r)
c, r = my("DELETE FROM fill WHERE id > 20;"); ok("full: rows can be deleted", c == 0, r)
def freed(): again(); time.sleep(4); return not info()["disk_full"]
ok("deleting rows makes room again", until(freed, 120), info())
c, r = my("INSERT INTO fill (x) VALUES ('more');"); ok("MySQL takes new rows again", c == 0, r)
c, r = files(20); ok("files can be added again", c == 0, r); sh("rm", "-f", "/srv/panel/heavy/t/x")
c, r = pg("create table t (x int); insert into t values (1);"); ok("PostgreSQL can be changed again", c == 0, r)
c, r = my(fill); again(); until(lambda: info()["disk_full"])
a("POST", "/api/plans", {**base, "disk_mb": 2000}); ok("a bigger package makes room at once", until(lambda: not info()["disk_full"], 20) and my("INSERT INTO fill (x) VALUES ('more');")[0] == 0, info())
ok("the default package can be changed", a("POST", f"/api/plans/{base['id']}/default")[0] == 200 and [p["name"] for p in a("GET", "/api/plans")[1] if p["default"]] == ["Limits"])
ok("customers cannot change it", H("POST", f"/api/plans/{base['id']}/default")[0] == 403 and H("POST", "/api/disk")[0] == 403)
c, r = a("DELETE", f"/api/accounts/{hid}?confirm=heavy"); ok("delete the account", c == 200 and not os.path.exists("/var/lib/panel-agent/full/heavy"), r)
print("FAILED:" if fails else "all passed", fails or ""); sys.exit(bool(fails))
