#!/usr/bin/env python3
# Copyright (C) 2026 Marwan Shokry
# SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE
"""End-to-end check of backups and restore. Run on the server:
   python3 backups.py panel.test owner <password>
versitygw, if it is there, plays the storage of another provider."""
import io, os, pwd, shutil, sys, zipfile
src = open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "e2e.py")).read()
exec(src.split('P = "customer')[0])  # the same helpers
P = "customer-password-1"
def sh(*c, **k): return subprocess.run(c, capture_output=True, text=True, **k)
def until(f, secs=60):
    for _ in range(secs * 2):
        r = f()
        if r: return r
        time.sleep(.5)
    return f()
a = S(ADMIN, PW)
a("POST", "/api/plans", {"name": "Backup", "mem_mb": 1024, "cpu_pct": 200, "max_sites": 9, "max_mailboxes": 9, "max_databases": 9, "disk_mb": 0, "mail_mb": 0, "terminal": True, "web_conf": True, "mail_hour": 50, "mail_day": 500})
plan = [p for p in a("GET", "/api/plans")[1] if p["name"] == "Backup"][0]["id"]
def acc(u): return a("POST", "/api/accounts", {"username": u, "password": P, "role": "customer", "email": u + "@example.net", "plan_id": plan})[1]["id"]
bea, max_ = acc("bea"), acc("maxi")
B, M = S("bea", P), S("maxi", P)
def info(): return a("GET", f"/api/accounts/{bea}")[1]
def put(i, path, text):
    f = f"/srv/panel/bea/{i}/{path}"; os.makedirs(os.path.dirname(f), exist_ok=True); open(f, "w").write(text); u = pwd.getpwnam("bea"); os.chown(f, u.pw_uid, u.pw_gid)
def backups(): return B("GET", f"/api/accounts/{bea}/backups")[1]["backups"]
def back_up():
    c, r = B("POST", f"/api/accounts/{bea}/backups"); ok("start a backup", c == 200, r)
    until(lambda: not backups()[0]["running"], 120); return backups()[0]
def restore(b, what, name, who=None): return (who or B)("POST", f"/api/backups/{b['id']}/restore", {"what": what, "name": name})

# a website with every kind of data
c, r = B("POST", f"/api/accounts/{bea}/sites", {"domain": "bea.com", "kind": "php"}); site = r["id"]; ok("PHP website", c == 200, r)
c, w = B("POST", f"/api/accounts/{bea}/sites", {"domain": "blog-bea.com", "kind": "wordpress", "title": "Bea writes"}); ok("WordPress website", c == 200, w)
db = {}
for k in ("mysql", "postgres", "mongo"): c, db[k] = B("POST", f"/api/accounts/{bea}/databases", {"name": "d" + k, "kind": k}); ok(f"{k} database", c == 200, db[k])
my, pg, mo = db["mysql"], db["postgres"], db["mongo"]
B("POST", f"/api/databases/{[d['id'] for d in info()['databases'] if d['kind'] == 'postgres'][0]}/extension", {"extension": "pg_trgm", "on": True})
put(site, "public/db.php", f"""<?php error_reporting(E_ALL); ini_set('display_errors', 1);
$m = new PDO('mysql:host=localhost;dbname={my["name"]}', '{my["username"]}', '{my["password"]}');
$p = new PDO('pgsql:host=/run/postgresql;port=5433;dbname={pg["name"]}', '{pg["username"]}', '{pg["password"]}');
$g = new MongoDB\\Driver\\Manager('{mo["url"]}'); $q = $_GET['do'] ?? '';
if ($q == 'fill') {{
  $m->exec('create table t (a int, b varchar(99))'); $m->exec("insert into t values (1, 'DEFINER=`x`@`y` said'),(2, 'two')"); $m->exec('create view v as select a from t');
  $m->exec('create trigger tr before insert on t for each row set new.a = new.a + 100'); $m->exec('create procedure pr() select 5');
  $p->exec('create table t (a serial primary key, b text)'); $p->exec("insert into t(b) values ('one'),('two'),('three')"); $p->exec('create index on t using gin (b gin_trgm_ops)');
  $p->exec('create function f() returns int language sql as $$ select 7 $$');
  $b = new MongoDB\\Driver\\BulkWrite; $b->insert(['x' => 1]); $b->insert(['x' => 2]); $g->executeBulkWrite('{mo["name"]}.things', $b);
}}
if ($q == 'spoil') {{ $m->exec('drop view v'); $m->exec('drop table t'); $m->exec('create table junk (a int)'); $p->exec('drop table t'); $p->exec('create table junk (a int)');
  $b = new MongoDB\\Driver\\BulkWrite; $b->delete([]); $g->executeBulkWrite('{mo["name"]}.things', $b); }}
if ($q == 'more') {{ $m->exec("insert into t values (3, 'three')"); echo $m->query('select max(a) from t')->fetchColumn(), ' ', $m->query('call pr()')->fetchColumn(), ' ', $p->query('select f()')->fetchColumn(); exit; }}
function n($f) {{ try {{ return $f(); }} catch (Throwable $e) {{ return 'x'; }} }}
echo 'my', n(fn() => $m->query('select count(*) from v')->fetchColumn()), n(fn() => $m->query('select count(*) from junk')->fetchColumn() . 'junk'), ' pg', n(fn() => $p->query('select count(*) from t')->fetchColumn()), n(fn() => $p->query('select count(*) from junk')->fetchColumn() . 'junk'),
 ' mo', count($g->executeQuery('{mo["name"]}.things', new MongoDB\\Driver\\Query([]))->toArray());
""")
put(site, "public/index.php", "first version"); put(site, "public/pic/ünï ☃.txt", "snow")
until(lambda: web("bea.com", "/db.php")[0] == 200, 20); st, t = web("bea.com", "/db.php?do=fill"); ok("the databases are full", t == "my2x pg3x mo2", (st, t))

# email
c, r = B("POST", f"/api/accounts/{bea}/mail", {"domain": "bea.com"}); dom = info()["mail"][0]
c, r = B("POST", f"/api/mail/{dom['id']}/verify"); sh("runuser", "-u", "postgres", "--", "psql", "panel", "-c", "update mail_domains set verified=true where domain='bea.com'")
c, r = B("POST", f"/api/mail/{dom['id']}/mailboxes", {"local": "info", "password": "mailbox-password-1", "quota_mb": 100}); ok("mailbox", c == 200, r)
import imaplib, smtplib
def post(subject):
    s = smtplib.SMTP("127.0.0.1", 25, timeout=30); s.sendmail("someone@localhost", ["info@bea.com"], f"From: someone@localhost\nTo: info@bea.com\nSubject: {subject}\n\nhello\n"); s.quit()
def box():
    i = imaplib.IMAP4_SSL("127.0.0.1", 993, ssl_context=CTX); i.login("info@bea.com", "mailbox-password-1"); i.select(); ids = i.search(None, "ALL")[1][0].split()
    out = sorted(i.fetch(x, "(BODY.PEEK[HEADER.FIELDS (SUBJECT)])")[1][0][1].decode().split(": ")[1].strip() for x in ids); return i, ids, out
post("one"); post("two"); ok("two messages", until(lambda: box()[2] == ["one", "two"], 40), box()[2])

b1 = back_up(); ok("the backup is good", b1["bytes"] > 0 and not b1["error"] and not b1["failed"], b1)
ok("it knows what it has", {s["domain"] for s in b1["has"]["sites"]} == {"bea.com", "blog-bea.com"} and len(b1["has"]["databases"]) == 4 and b1["has"]["mailboxes"] == ["info@bea.com"], b1["has"])
ok("nothing is left lying around", os.listdir("/var/backups/panel/work") == [], os.listdir("/var/backups/panel/work"))

# everything goes wrong
web("bea.com", "/db.php?do=spoil"); ok("the databases are spoiled", web("bea.com", "/db.php")[1] == "myx0junk pgx0junk mo0", web("bea.com", "/db.php"))
put(site, "public/index.php", "hacked"); put(site, "public/bad.php", "bad"); sh("rm", "-r", f"/srv/panel/bea/{site}/public/pic")
i, ids, _ = box(); i.store(ids[0], "+FLAGS", "\\Deleted"); i.expunge(); i.logout(); post("three"); until(lambda: box()[2] == ["three", "two"], 40)

c, r = restore(b1, "website", "bea.com"); ok("restore the website", c == 200, r)
ok("the files are back", until(lambda: web("bea.com", "/")[1] == "first version", 20) and web("bea.com", "/bad.php")[0] == 404 and web("bea.com", "/pic/%C3%BCn%C3%AF%20%E2%98%83.txt")[1] == "snow", web("bea.com", "/"))
u = pwd.getpwnam("bea"); st = os.stat(f"/srv/panel/bea/{site}"); ok("with the right owner", (st.st_uid, st.st_gid, st.st_mode & 0o777) == (u.pw_uid, u.pw_gid, 0o750) and os.stat(f"/srv/panel/bea/{site}/public/index.php").st_uid == u.pw_uid, st)
ok("nothing is left beside it", sorted(os.listdir("/srv/panel/bea")) == sorted([str(s["id"]) for s in info()["sites"]] + ["mongo"]), os.listdir("/srv/panel/bea"))
c, r = restore(b1, "database", my["name"]); ok("restore MySQL", c == 200, r); c, r = restore(b1, "database", pg["name"]); ok("restore PostgreSQL", c == 200, r)
t = web("bea.com", "/db.php")[1]; ok("MySQL and PostgreSQL are back, with the same passwords", t.startswith("my2x pg3x"), t)
t = web("bea.com", "/db.php?do=more")[1]; ok("triggers, routines and functions work", t == "103 5 7", t)
c, r = restore(b1, "database", mo["name"]); ok("restore MongoDB", c == 200, r); t = until(lambda: web("bea.com", "/db.php")[1].endswith("mo2"), 30); ok("MongoDB is back", t, web("bea.com", "/db.php"))
c, r = restore(b1, "mailbox", "info@bea.com"); ok("restore the mailbox", c == 200 and r["added"] == 1, r); ok("the deleted message is back and new ones stay", until(lambda: box()[2] == ["one", "three", "two"], 20), box()[2])
c, r = restore(b1, "mailbox", "info@bea.com"); ok("again changes nothing", c == 200 and r["added"] == 0 and len(box()[2]) == 3, r)
g = sh("mariadb", "-N", "-e", f"select priv from mysql.global_priv where user='{my['name']}'").stdout; ok("no second password stays", g.count("authentication_string") == 1, g)
ok("no helper login stays", sh("runuser", "-u", "postgres", "--", "psql", "-h", "/var/lib/panel-postgres", "-p", "5433", "-tAc", "select count(*) from pg_roles where rolname like '%restore'").stdout.strip() == "0")

# a state from before the restore can be used too
safe = [x for x in backups() if x["kind"] == "safety"]; ok("the state before each restore was saved", len(safe) == 4 and all(not x["error"] for x in safe), safe)
c, r = restore(safe[-1], "website", "bea.com"); ok("going back to the state before", c == 200 and until(lambda: web("bea.com", "/")[1] == "hacked", 20), r); restore(b1, "website", "bea.com")

# a deleted website and WordPress
def dl(sess, b, dom):
    h = http.client.HTTPSConnection(HOST, 8443, context=CTX, timeout=120); h.request("GET", f"/api/backups/{b['id']}/download?website={dom}", headers={"Cookie": sess.cookie}); q = h.getresponse(); return q.status, q.read()
st, d = dl(B, b1, "bea.com"); z = zipfile.ZipFile(io.BytesIO(d)); n = z.namelist(); ok("download as zip", st == 200 and any(x.endswith("public/index.php") for x in n) and any("ünï ☃.txt" in x for x in n), n[:9])
blog = lambda: web("blog-bea.com")[1]
blogsite = [s for s in info()["sites"] if s["domain"] == "blog-bea.com"][0]
c, r = B("DELETE", f"/api/sites/{blogsite['id']}?confirm=blog-bea.com"); ok("delete WordPress", c == 200, r)
ok("restoring says what to do", restore(b1, "website", "blog-bea.com")[0] == 400)
c, r = B("POST", f"/api/accounts/{bea}/sites", {"domain": "blog-bea.com", "kind": "wordpress", "title": "Empty"}); ok("add it again", c == 200, r)
c, r = restore(b1, "website", "blog-bea.com"); ok("restore the deleted WordPress", c == 200 and until(lambda: "Bea writes" in blog(), 30), (r, blog()[:200]))

# who may do what
ok("nobody else sees, restores or downloads it", M("GET", f"/api/accounts/{bea}/backups")[0] == 404 and restore(b1, "website", "bea.com", M)[0] == 404 and dl(M, b1, "bea.com")[0] == 404)
ok("customers do not see the server's page", all(B(m, p)[0] == 403 for m, p in (("GET", "/api/server/backups"), ("POST", "/api/server/backups/key"), ("POST", "/api/server/backups/run"))))
c, r = B("POST", f"/api/accounts/{bea}/team", {"username": "mailer", "password": P, "email": "m@example.net", "perms": {"backups": "change", "email": "change"}}); ok("invite someone for backups and email", c == 200, r)
E = S("mailer", P); ok("they restore email but not files", restore(b1, "mailbox", "info@bea.com", E)[0] == 200 and restore(b1, "website", "bea.com", E)[0] == 403 and dl(E, b1, "bea.com")[0] == 403)

# the whole server, and a second place
env = {**os.environ}; os.makedirs("/root/s3/copies", exist_ok=True)
s3 = subprocess.Popen(["versitygw", "--port", "127.0.0.1:9100", "--access", "accesskey", "--secret", "secretkey123", "posix", "/root/s3"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) if shutil.which("versitygw") else None
if not s3: print("SKIP the second place: versitygw is not installed")
key = a("POST", "/api/server/backups/key")[1]["key"]; ok("the owner sees the key", len(key) == 64)
if s3:
    time.sleep(2); place = {"endpoint": "http://127.0.0.1:9100", "region": "", "bucket": "copies", "folder": "panel", "key": "accesskey", "secret": "wrong", "path_style": True}
    c, r = a("POST", "/api/server/backups/place", place); ok("a wrong key is refused", c == 400 and a("GET", "/api/server/backups")[1]["away"] is None, r)
    c, r = a("POST", "/api/server/backups/place", {**place, "secret": "secretkey123"}); ok("add the second place", c == 200, r)
    x = a("GET", "/api/server/backups")[1]; ok("the secret is never shown", x["away"]["secret"] == "" and "secretkey123" not in str(x), x["away"])
    ok("backups are copied", until(lambda: a("GET", "/api/server/backups")[1]["copy_at"], 120), a("GET", "/api/server/backups")[1]["copy_error"])
c, r = a("POST", "/api/server/backups/run"); ok("back up everything", c == 200, r); time.sleep(1); until(lambda: not a("GET", "/api/server/backups")[1]["running"], 240)
x = a("GET", "/api/server/backups")[1]; ok("every account and the panel itself", not x["none"] and any(b["user_id"] == 0 for b in x["last"]) and not any(b["error"] or b["failed"] for b in x["last"]), x)
if s3:
    e = {"RESTIC_PASSWORD": key.strip(), "AWS_ACCESS_KEY_ID": "accesskey", "AWS_SECRET_ACCESS_KEY": "secretkey123", "PATH": os.environ["PATH"], "HOME": "/tmp/none"}
    q = sh("restic", "-r", "s3:http://127.0.0.1:9100/copies/panel", "-o", "s3.bucket-lookup=path", "--no-cache", "snapshots", "--json", env=e); there = json.loads(q.stdout or "[]")
    ok("another computer can read the second place with the key", len(there) >= len(backups()), (len(there), q.stderr[:300]))
    q = sh("restic", "-r", "s3:http://127.0.0.1:9100/copies/panel", "-o", "s3.bucket-lookup=path", "--no-cache", "restore", "latest", "--tag", f"account:{bea}", "--target", "/root/rescue", env=e); ok("and get the files out", os.path.exists(f"/root/rescue/srv/panel/bea/{site}/public/index.php"), q.stderr[:300])

# old ones go away
sql = lambda q: sh("runuser", "-u", "postgres", "--", "psql", "panel", "-tAc", q).stdout.strip()
last = int(sql(f"select max(id) from backups where user_id={bea}")); sql(f"update backups set at=now()-interval '20 days' where user_id={bea}")
snaps = lambda: len(json.loads(sh("restic", "-r", "/var/backups/panel/repo", "--password-file", "/etc/panel/backup.key", "snapshots", "--json", "--tag", f"account:{bea}").stdout)); before = snaps()
a("POST", "/api/server/backups/run"); time.sleep(1); until(lambda: not a("GET", "/api/server/backups")[1]["running"], 240)
ok("backups older than 14 days are deleted", before > 5 and snaps() == 1 and len(backups()) == 1, (before, snaps(), len(backups())))
if s3: ok("in the second place too", a("GET", "/api/server/backups")[1]["copy_error"] == "", a("GET", "/api/server/backups")[1]["copy_error"]); a("POST", "/api/server/backups/place", {"endpoint": "", "region": "", "bucket": "", "folder": "", "key": "", "secret": "", "path_style": False}); s3.kill()

# a new account with an old name starts empty
for i in info()["sites"]: a("DELETE", f"/api/sites/{i['id']}?confirm={i['domain']}")
c, r = a("DELETE", f"/api/accounts/{bea}?confirm=bea"); ok("delete the account", c == 200, r)
bea = acc("bea"); B = S("bea", P); ok("the same name again sees no old backups", backups() == [], backups()); a("DELETE", f"/api/accounts/{bea}?confirm=bea"); a("DELETE", f"/api/accounts/{max_}?confirm=maxi")
print("\n%s" % ("ALL PASSED" if not fails else f"{fails} FAILED")); sys.exit(bool(fails))
