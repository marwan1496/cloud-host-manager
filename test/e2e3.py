#!/usr/bin/env python3
# Copyright (C) 2026 Marwan Shokry
# SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE
"""End-to-end check of what version 3 added. Run on the server, after a fresh install:
   python3 e2e3.py panel.test owner <password>"""
import base64, hashlib, hmac, os, pwd, struct, urllib.parse
src = open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "e2e.py")).read()
exec(src.split('P = "customer')[0])  # the same helpers
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from wsmini import Term
P = "customer-password-1"
apache = "PANEL_WEBSERVER=apache" in open("/etc/panel/panel.env").read()
def sh(*c, **k): return subprocess.run(c, capture_output=True, text=True, **k)
def until(f, secs=60):
    for _ in range(secs * 2):
        r = f()
        if r: return r
        time.sleep(.5)
    return f()
def term(sess, site, cmds): return Term(HOST, 8443, f"/api/sites/{site}/terminal", sess.cookie, f"https://{HOST}:8443").run(cmds + "\necho D''ONE\n")
a = S(ADMIN, PW)

# packages
base = {"mem_mb": 1024, "cpu_pct": 200, "max_sites": 12, "max_mailboxes": 3, "max_databases": 9, "disk_mb": 4096, "mail_mb": 300, "terminal": True, "web_conf": True, "mail_hour": 5, "mail_day": 50}
def plan(name, **k): a("POST", "/api/plans", {"name": name, **base, **k}); return [p for p in a("GET", "/api/plans")[1] if p["name"] == name][0]
big, small = plan("Big"), plan("Small", max_mailboxes=0, terminal=False, web_conf=False)
ok("a package keeps every limit", all(big[k] == v for k, v in base.items()), big)
def acc(u, **k): return a("POST", "/api/accounts", {"username": u, "password": P, "role": "customer", "email": u + "@example.net", "plan_id": big["id"], **k})[1]["id"]
zoe, sam = acc("zoe"), acc("sam", plan_id=small["id"])
Z, M = S("zoe", P), S("sam", P)
def site(sess, uid, domain, kind, **k): return sess("POST", f"/api/accounts/{uid}/sites", {"domain": domain, "kind": kind, **k})
def info(uid=None): return a("GET", f"/api/accounts/{uid or zoe}")[1]
def one(i): return [s for s in info()["sites"] if s["id"] == i][0]
def put(who, i, path, text):
    f = f"/srv/panel/{who}/{i}/{path}"; os.makedirs(os.path.dirname(f), exist_ok=True); open(f, "w").write(text); u = pwd.getpwnam(who); os.chown(f, u.pw_uid, u.pw_gid)

# versions
a("POST", "/api/software/check"); until(lambda: not a("GET", "/api/software")[1]["running"], 400)
v = a("GET", "/api/software")[1]
ok("software list", {"php", "node", "python"} == {x["lang"] for x in v["versions"]} and v["panel"], v)
ok("customers see the versions but not the updates", len(Z("GET", "/api/versions")[1]) >= 3 and Z("GET", "/api/software")[0] == 403)
ok("a version that does not exist is refused", a("POST", "/api/software", {"lang": "php", "version": "9.9"})[0] == 400)
if not any(x["lang"] == "node" and x["version"] == "22" for x in v["versions"]): c, r = a("POST", "/api/software", {"lang": "node", "version": "22"}); ok("add Node.js 22", c == 200, r)
n22 = until(lambda: [x for x in a("GET", "/api/software")[1]["versions"] if x["lang"] == "node" and x["version"] == "22" and x["release"]], 120); ok("Node.js 22 is downloaded", bool(n22))
c, r = site(Z, zoe, "node-zoe.com", "node", version="22"); node = r.get("id"); ok("a website on Node.js 22", c == 200, r)
ok("it really runs 22", "v22." in term(Z, node, "node -v")); ok("the panel shows its release", one(node)["release"].startswith("22."), one(node))
c, r = Z("POST", f"/api/sites/{node}/version", {"version": "24"}); ok("move it to 24", c == 200 and "v24." in term(Z, node, "node -v"), r)
c, r = Z("POST", f"/api/sites/{node}/back"); ok("and back", c == 200 and "v22." in term(Z, node, "node -v"), r)
put("zoe", node, "server.js", "if (!process.version.startsWith('v22')) { console.error('Error: needs 22'); process.exit(1) }\nrequire('http').createServer((q, s) => s.end('only on 22')).listen(process.env.PORT || 3000)\n")
Z("POST", f"/api/sites/{node}/restart"); ok("an app that needs 22", until(lambda: web("node-zoe.com")[1] == "only on 22", 20))
t = time.time(); c, r = Z("POST", f"/api/sites/{node}/version", {"version": "24"}); ok("a move that breaks the website is taken back", c == 400 and "went back" in str(r) and web("node-zoe.com")[1] == "only on 22" and one(node)["version"] == "22", r); print("     took %.0fs" % (time.time() - t))
ok("and the owner is told", any("node-zoe.com does not work" in x["body"] for x in a("GET", "/api/notifications")[1]))
i22 = [x["id"] for x in a("GET", "/api/software")[1]["versions"] if x["version"] == "22"][0]
ok("a version in use cannot be removed", a("DELETE", f"/api/software/{i22}")[0] == 400)
c, r = Z("POST", f"/api/sites/{node}/auto", {"on": False}); ok("automatic updates off for one website", c == 200 and one(node)["auto_update"] is False, r)

# on, off
c, r = site(Z, zoe, "php-zoe.com", "php"); php = r.get("id"); ok("PHP website", c == 200, r)
c, r = Z("POST", f"/api/sites/{php}/power", {"on": False}); ok("the customer turns it off", c == 200 and web("php-zoe.com")[0] == 503 and one(php)["paused_by"] == "client", r)
c, r = Z("POST", f"/api/sites/{php}/power", {"on": True}); ok("and on", c == 200 and until(lambda: web("php-zoe.com")[0] == 200, 15), r)
a("POST", f"/api/sites/{php}/power", {"on": False}); ok("the customer cannot turn on what the host turned off", Z("POST", f"/api/sites/{php}/power", {"on": True})[0] == 400); a("POST", f"/api/sites/{php}/power", {"on": True})
until(lambda: web("php-zoe.com")[0] == 200, 15)

# page cache
put("zoe", php, "public/index.php", "<?php if (isset($_GET['set'])) setcookie('PHPSESSID', 'x'); echo microtime(true);")
time.sleep(4); ok("no cache at first", web("php-zoe.com", "/index.php?c=1")[1] != web("php-zoe.com", "/index.php?c=1")[1])
c, r = Z("POST", f"/api/sites/{php}/cache", {"on": True}); time.sleep(1); x = web("php-zoe.com", "/")[1]; time.sleep(.3)
ok("page cache on", c == 200 and web("php-zoe.com", "/")[1] == x, (r, x))
def cookie(path, ck):
    h = http.client.HTTPConnection("127.0.0.1", 80, timeout=30); h.request("GET", path, headers={"Host": "php-zoe.com", "Cookie": ck}); return h.getresponse().read().decode()
ok("signed-in visitors never get a cached page", cookie("/", "wordpress_logged_in_x=1") != x and cookie("/", "PHPSESSID=1") != x)
Z("POST", f"/api/sites/{php}/cache", {"on": True}); time.sleep(1); ok("emptying the cache", web("php-zoe.com", "/")[1] != x); Z("POST", f"/api/sites/{php}/cache", {"on": False}); time.sleep(1)

# web server settings
c, r = Z("POST", f"/api/sites/{php}/conf/open"); ok("open web server settings in VS Code", c == 200 and ":8444" in r.get("url", ""), r)
f = f"/srv/panel/zoe/{php}/{r.get('file')}"; std = open(f).read()
new = std.replace("DocumentRoot", "Header always set X-Mine yes\n  DocumentRoot", 1) if apache else std.replace("server {", "server {\n  add_header X-Mine yes always;", 1)
def mine():
    h = http.client.HTTPConnection("127.0.0.1", 80, timeout=30); h.request("GET", "/", headers={"Host": "php-zoe.com"}); q = h.getresponse(); q.read(); return q.status, q.getheader("X-Mine")
open(f, "w").write("nonsense {{{"); c, r = Z("POST", f"/api/sites/{php}/conf/save"); ok("wrong settings are refused with the reason", c == 400 and len(str(r)) > 30 and mine()[0] == 200, r); print("     " + str(r)[:160])
open(f, "w").write(new); c, r = Z("POST", f"/api/sites/{php}/conf/save"); ok("own settings work", c == 200 and mine() == (200, "yes"), (r, mine()))
c, r = Z("POST", f"/api/sites/{php}/conf/undo"); ok("undo", c == 200 and until(lambda: mine() == (200, None), 10), (r, mine()))

# databases
made = {}
for k in ("mysql", "postgres", "mongo"):
    t = time.time(); c, r = Z("POST", f"/api/accounts/{zoe}/databases", {"name": "d" + k, "kind": k, "site_id": php}); ok(f"create {k} database", c == 200, r); made[k] = r; print("     took %.0fs" % (time.time() - t))
if all("password" in m for m in made.values()):
    put("zoe", php, "public/db.php", """<?php error_reporting(E_ALL); ini_set('display_errors', 1);
$m = new PDO('mysql:host=localhost;dbname=%s', '%s', '%s'); $m->exec('create table t (a int)'); $m->exec('insert into t values (1),(2)'); echo 'my', $m->query('select count(*) from t')->fetchColumn();
$p = new PDO('pgsql:host=/run/postgresql;port=5433;dbname=%s', '%s', '%s'); $p->exec('create table t (a int)'); $p->exec('insert into t values (1),(2),(3)'); echo ' pg', $p->query('select count(*) from t')->fetchColumn();
$g = new MongoDB\\Driver\\Manager('%s'); $b = new MongoDB\\Driver\\BulkWrite; $b->insert(['x' => 1]); $b->insert(['x' => 2]); $g->executeBulkWrite('%s.things', $b); echo ' mo', count($g->executeQuery('%s.things', new MongoDB\\Driver\\Query([]))->toArray());
""" % (made["mysql"]["name"], made["mysql"]["username"], made["mysql"]["password"], made["postgres"]["name"], made["postgres"]["username"], made["postgres"]["password"], made["mongo"]["url"], made["mongo"]["name"], made["mongo"]["name"]))
    time.sleep(2); st, b = web("php-zoe.com", "/db.php"); ok("one website uses all three databases", b == "my2 pg3 mo2", (st, b))
ids = {d["kind"]: d["id"] for d in info()["databases"]}
for k in ids:
    c, r = Z("GET", f"/api/databases/{ids[k]}"); ok(f"settings of the {k} database", c == 200 and any("t" in t["name"] for t in r["tables"]) and r["version"], r)
c, r = Z("POST", f"/api/databases/{ids['postgres']}/extension", {"extension": "pg_trgm", "on": True}); ok("turn on a PostgreSQL extension", c == 200 and "pg_trgm" in Z("GET", f"/api/databases/{ids['postgres']}")[1]["extensions"], r)
for k in ids:
    c, r = Z("POST", f"/api/databases/{ids[k]}/password"); ok(f"new {k} password", c == 200 and r["password"] != made[k]["password"], r)
    st, b = web("php-zoe.com", "/db.php"); 
for k in ("mysql", "postgres"):
    st, b, h = Z("GET", f"/api/databases/{ids[k]}/export", raw=True) if False else (0, "", {})
    h = http.client.HTTPSConnection(HOST, 8443, context=CTX, timeout=60); h.request("GET", f"/api/databases/{ids[k]}/export", headers={"Cookie": Z.cookie}); q = h.getresponse(); d = q.read()
    import gzip
    ok(f"export {k}", q.status == 200 and b"CREATE TABLE" in gzip.decompress(d).upper(), (q.status, d[:200]))
tools = {"mysql": "phpMyAdmin", "postgres": "Adminer", "mongo": "DbGate"}
for k, name in tools.items():
    t = time.time(); c, r = Z("POST", f"/api/databases/{ids[k]}/open"); ok(f"{name} starts", c == 200, r); print("     took %.0fs" % (time.time() - t))
    if c != 200: continue
    E, path = S(), r["url"].split(":8446")[1]
    s1 = E("GET", path, port=8446, raw=True); loc = s1[2].get("Location", "/"); s2 = E("GET", loc, port=8446, raw=True)
    for _ in range(4):
        if s2[0] in (301, 302, 303, 307): loc = urllib.parse.urljoin(loc, s2[2]["Location"]); loc = loc.split(":8446")[-1]; s2 = E("GET", loc, port=8446, raw=True)
    ok(f"{name} opens, signed in", s2[0] == 200 and (("dbGate" in s2[1] or "DbGate" in s2[1]) if k == "mongo" else made[k]["name"] in s2[1]), (s1[0], loc, s2[0], s2[1][:400]))
    ok(f"{name} only with its link", S()("GET", path, port=8446)[0] == 403 and S()("GET", f"/{k}/", port=8446)[0] == 403)
ok("nobody else opens it", M("POST", f"/api/databases/{ids['mysql']}/open")[0] == 404 and M("GET", f"/api/databases/{ids['mysql']}")[0] == 404)

# SSH and SFTP
sh("apt-get", "install", "-y", "-q", "openssh-client", "sshpass")
key = "/root/test/k"; [os.path.exists(x) and os.remove(x) for x in (key, key + ".pub")]; sh("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key)
opts = ["-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "LogLevel=ERROR"]
def ssh(dom, *c, k=True): return sh("ssh", "-p", "2222", *opts, *(["-i", key, "-o", "BatchMode=yes"] if k else []), f"{dom}@{HOST}", *c)
ok("no key, no SSH", ssh("php-zoe.com", "id").returncode != 0)
c, r = Z("POST", f"/api/sites/{php}/ssh/keys", {"name": "test", "key": open(key + ".pub").read()}); ok("add an SSH key", c == 200, r)
o = ssh("php-zoe.com", "id -u; php -r 'echo PHP_VERSION;'; ls /site; exit 7"); ok("SSH runs commands in the website", o.returncode == 7 and "8.4" in o.stdout and "public" in o.stdout and not o.stdout.startswith("0\n"), (o.returncode, o.stdout, o.stderr))
ok("the key opens this website only", ssh("node-zoe.com", "id").returncode != 0)
open("/root/test/up.txt", "w").write("hello " * 50000)
o = sh("sftp", "-P", "2222", *opts, "-i", key, "-b", "-", f"php-zoe.com@{HOST}", input="put /root/test/up.txt public/up.txt\nget public/up.txt /root/test/down.txt\nls -l public\nget /etc/passwd /root/test/pw.txt\n")
ok("SFTP up and down", open("/root/test/down.txt").read() == "hello " * 50000 and os.stat(f"/srv/panel/zoe/{php}/public/up.txt").st_uid == pwd.getpwnam("zoe").pw_uid, (o.stdout, o.stderr))
ok("SFTP cannot read the server", not os.path.exists("/root/test/pw.txt") or "postfix" not in open("/root/test/pw.txt").read(), o.stdout)
c, r = Z("POST", f"/api/sites/{php}/ssh/password", {"on": True}); pw = r.get("password", ""); o = sh("sshpass", "-p", pw, "ssh", "-p", "2222", *opts, "-o", "PubkeyAuthentication=no", f"php-zoe.com@{HOST}", "echo in"); ok("SSH with a password", o.stdout == "in\n", (o.stdout, o.stderr))
ok("a wrong password is refused", sh("sshpass", "-p", "wrong", "ssh", "-p", "2222", *opts, "-o", "PubkeyAuthentication=no", f"php-zoe.com@{HOST}", "echo in").returncode != 0)
ok("no SSH without it in the package", M("POST", f"/api/accounts/{sam}/sites", {"domain": "sam.com", "kind": "static"})[0] == 200)
samsite = info(sam)["sites"][0]["id"]
ok("no terminal, SSH or web server settings either", M("POST", f"/api/sites/{samsite}/ssh/password", {"on": True})[0] == 400 and M("POST", f"/api/sites/{samsite}/conf/open")[0] == 400 and "HTTP 403" in term(M, samsite, "id"))
ok("no email in a package without mailboxes", M("POST", f"/api/accounts/{sam}/mail", {"domain": "sam.com"})[0] == 400)

# scheduled jobs
c, r = Z("POST", f"/api/sites/{php}/jobs", {"name": "tick", "schedule": "* * * * *", "command": "date >> /site/tick.txt; echo ran; exit 3", "enabled": True}); ok("add a job", c == 200, r)
ok("a wrong schedule is refused", Z("POST", f"/api/sites/{php}/jobs", {"name": "x", "schedule": "61 * * * *", "command": "id", "enabled": True})[0] == 400)
j = Z("GET", f"/api/accounts/{zoe}/jobs")[1]["jobs"][0]; ok("it shows its next time", bool(j["next_at"]), j)
j = until(lambda: [x for x in Z("GET", f"/api/accounts/{zoe}/jobs")[1]["jobs"] if x["last_exit"] is not None], 75); ok("it runs by itself, and shows output and result", j and j[0]["last_exit"] == 3 and "ran" in j[0]["last_output"], j)
if j: c, r = Z("POST", f"/api/jobs/{j[0]['id']}/run"); ok("run now", c == 200, r); ok("others cannot run it", M("POST", f"/api/jobs/{j[0]['id']}/run")[0] == 404); time.sleep(2); Z("DELETE", f"/api/jobs/{j[0]['id']}")

# team of a customer
c, r = Z("POST", f"/api/accounts/{zoe}/team", {"username": "mailguy", "password": P, "email": "m@example.net", "name": "Mail", "perms": {"email": "change"}}); ok("invite someone for email only", c == 200, r)
G = S("mailguy", P); d = G("GET", f"/api/accounts/{zoe}")[1]
ok("they see the account, but only email", G.code == 200 and "mail" in d and not d["sites"] and not d["databases"] and not d["zones"], d)
ok("they can work with email", G("POST", f"/api/accounts/{zoe}/mail", {"domain": "php-zoe.com"})[0] == 200)
ok("and with nothing else", all(x == 403 for x in (G("POST", f"/api/sites/{php}/restart")[0], G("GET", f"/api/sites/{php}/logs")[0], G("POST", f"/api/accounts/{zoe}/databases", {"name": "x"})[0], G("POST", f"/api/sites/{php}/editor")[0], G("GET", f"/api/accounts/{zoe}/team")[0], G("GET", f"/api/sites/{php}/ssh")[0])) and "HTTP 404" in term(G, php, "id"), "")
ok("and not another customer", G("GET", f"/api/accounts/{sam}")[0] == 404 and len(G("GET", "/api/accounts")[1]) == 1)
g = Z("GET", f"/api/accounts/{zoe}/team")[1]["people"][0]["id"]
Z("PATCH", f"/api/accounts/{zoe}/team/{g}", {"username": "mailguy", "email": "m@example.net", "perms": {"websites": "view"}}); ok("view does not allow changes", G("GET", f"/api/sites/{php}/logs")[0] == 200 and G("POST", f"/api/sites/{php}/restart")[0] == 403 and G("POST", f"/api/accounts/{zoe}/mail", {"domain": "x.com"})[0] == 403)
Z("DELETE", f"/api/accounts/{zoe}/team/{g}"); ok("removed people are out at once", G("GET", "/api/me")[0] == 401)

# people who work for the host
tm = a("GET", "/api/team")[1]; role = {r["name"]: r["id"] for r in tm["roles"]}
c, r = a("POST", "/api/team", {"username": "helper", "password": P, "email": "h@example.net", "role_id": role.get("Support")}); ok("add a support person", c == 200, r)
H = S("helper", P)
ok("support sees every customer and works in websites", {"zoe", "sam"} <= {x["username"] for x in H("GET", "/api/accounts")[1]} and H("POST", f"/api/sites/{php}/restart")[0] == 200)
ok("support cannot touch accounts, packages, team, updates or the server terminal", all(x == 403 for x in (H("DELETE", f"/api/accounts/{sam}?confirm=sam")[0], H("POST", "/api/plans", {})[0], H("GET", "/api/team")[0], H("GET", "/api/software")[0], H("POST", f"/api/accounts/{sam}/password", {"password": P})[0], H("GET", "/api/settings")[0])) and Term(HOST, 8443, "/api/server/terminal", H.cookie, f"https://{HOST}:8443").status == 404)
c, r = a("POST", "/api/roles", {"name": "Only packages", "perms": {"plans": "view"}}); ok("make a role", c == 200, r); ok("a role in use stays", a("DELETE", f"/api/roles/{role['Support']}")[0] == 400)
[a("DELETE", f"/api/roles/{r['id']}") for r in a("GET", "/api/team")[1]["roles"] if r["name"] == "Only packages"]
for p in a("GET", "/api/team")[1]["people"]:
    if p["username"] == "helper": a("DELETE", f"/api/team/{p['id']}")
ok("removed staff are out", H("GET", "/api/me")[0] == 401)

# sending limits and appeals
m = info()["mail"][0]; a("POST", f"/api/mail/{m['id']}/verify", {"force": True})
ok("mailboxes stay inside the package's storage", Z("POST", f"/api/mail/{m['id']}/mailboxes", {"local": "big", "password": P, "quota_mb": 301})[0] == 400)
for l in ("info", "sales"): c, r = Z("POST", f"/api/mail/{m['id']}/mailboxes", {"local": l, "password": P, "quota_mb": 100})
def send(n=1):
    s = smtplib.SMTP(HOST, 587, timeout=60); s.starttls(context=CTX); s.login("info@php-zoe.com", P)
    e = EmailMessage(); e["From"] = "info@php-zoe.com"; e["To"] = "sales@php-zoe.com"; e["Subject"] = f"Hello {time.time()}"; e["Date"] = time.strftime("%a, %d %b %Y %H:%M:%S +0000", time.gmtime()); e["Message-ID"] = f"<{time.time()}@php-zoe.com>"; e.set_content("A normal test message.")
    try: s.send_message(e); return "sent"
    except smtplib.SMTPException as x: return str(x)
    finally: s.close()
time.sleep(2); got = [send() for _ in range(6)]
ok("five an hour, and the sixth waits", got[:5] == ["sent"] * 5 and "limit of 5 emails an hour" in got[5], got)
st = info()["sending"]; ok("the panel counts them", st["sent_hour"] == 5 and not st["block"], st)
last = ""
for _ in range(30):
    last = send()
    if "Sending is off" in last or "sending is off" in last: break
time.sleep(2); st = info()["sending"]; ok("a heavy sender is stopped", bool(st["block"]) and "off" in last, (last, st))
ok("owner and customer are told", any("Email sending is off for zoe" in x["body"] for x in a("GET", "/api/notifications")[1]) and any("appeal" in x["body"] for x in Z("GET", "/api/notifications")[1]))
try: i = imaplib.IMAP4_SSL(HOST, 993, ssl_context=CTX); i.login("sales@php-zoe.com", P); i.select(); n = len(i.search(None, "ALL")[1][0].split())
except Exception as e: n = e
ok("mailboxes still receive and open", n == 5, n)
ok("an empty appeal is refused", Z("POST", f"/api/accounts/{zoe}/appeal", {"what": "x", "fix": "y"})[0] == 400)
c, r = Z("POST", f"/api/accounts/{zoe}/appeal", {"what": "A plugin sent a newsletter to everyone.", "fix": "The plugin is removed and the password is new."}); ok("send an appeal", c == 200, r); ok("only one at a time", Z("POST", f"/api/accounts/{zoe}/appeal", {"what": "A plugin sent a newsletter.", "fix": "The plugin is removed."})[0] == 400)
e = a("GET", "/api/email")[1]; ap = [x for x in e["appeals"] if x["status"] == "open"]; ok("it reaches the owner", len(ap) == 1 and any("asks to turn email" in x["body"] for x in a("GET", "/api/notifications")[1]), e)
ok("the customer cannot answer it", Z("POST", f"/api/appeals/{ap[0]['id']}", {"approve": True})[0] == 403)
c, r = a("POST", f"/api/appeals/{ap[0]['id']}", {"approve": True, "answer": "Thank you."}); a("POST", f"/api/accounts/{zoe}/sending", {"hour": 100, "day": 500}); time.sleep(2); ok("approve it, and email goes out again", c == 200 and send() == "sent", r)
b = [x for x in e["mailboxes"] if x["address"].startswith("info@")][0]; a("POST", f"/api/mailboxes/{b['id']}/blocked", {"blocked": True}); time.sleep(1); x = send(); ok("stop one mailbox", "off" in x, x); a("POST", f"/api/mailboxes/{b['id']}/blocked", {"blocked": False})
c, r = a("GET", "/api/email/log?q=php-zoe.com"); ok("delivery log", c == 200 and any(x["status"] == "sent" for x in r), r); c, r = Z("GET", f"/api/mail/{m['id']}/log"); ok("customers see their own deliveries", c == 200 and len(r) > 0, r)
c, r = a("GET", "/api/email/queue"); ok("waiting email", c == 200 and "messages" in r, r)

# domain renewals
soon = time.strftime("%Y-%m-%d", time.gmtime(time.time() + 6 * 86400)); c, r = a("PUT", "/api/domains/php-zoe.com/renewal", {"renews_on": soon, "note": "bought elsewhere"}); until(lambda: any("renews in" in x["body"] for x in Z("GET", "/api/notifications")[1]), 15)
ok("a domain's renewal date tells both sides", c == 200 and all(any("php-zoe.com" in x["body"] and "renews in" in x["body"] for x in s("GET", "/api/notifications")[1]) for s in (a, Z)), r); ok("customers cannot set it", Z("PUT", "/api/domains/php-zoe.com/renewal", {"renews_on": soon})[0] == 403)

# visits, monitoring
for i in range(5):
    h = http.client.HTTPConnection("127.0.0.1", 80, timeout=30); h.request("GET", f"/index.php?i={i}", headers={"Host": "php-zoe.com", "User-Agent": "Mozilla/5.0 Firefox", "Referer": "https://www.example.org/x"}); h.getresponse().read()
s = until(lambda: (lambda d: d if any(x["kind"] == "page" for x in d.get("tops") or []) else None)(Z("GET", f"/api/sites/{php}/stats?range=day")[1]), 80); ok("visits are counted", s and s["total"]["visitors"] >= 1 and s["total"]["hits"] >= 5 and any(x["kind"] == "from" and x["name"] == "example.org" for x in s["tops"]), s)
ok("others cannot see them", M("GET", f"/api/sites/{php}/stats")[0] == 404)
d = until(lambda: (lambda d: d if d.get("points") and any(x["check_ms"] is not None for x in d["sites"]) else None)(a("GET", "/api/monitoring?range=hour")[1]), 130); ok("the server and websites are measured", d and d["server"]["cpus"] > 0 and any(x["uptime"] is not None for x in d["sites"]), d); ok("customers cannot see the server", Z("GET", "/api/monitoring")[0] == 403)
put("zoe", php, "public/index.php", "<?php http_response_code(500); echo 'broken';"); al = until(lambda: [x for x in a("GET", "/api/monitoring")[1]["alerts"] if "php-zoe.com is down" in x["body"] and not x["ended_at"]], 260); ok("a broken website raises an alert", bool(al))
ok("and its owner is told", any("php-zoe.com is down" in x["body"] for x in Z("GET", "/api/notifications")[1]))
put("zoe", php, "public/index.php", "<?php echo 'fine';"); ok("which ends when it works again", bool(until(lambda: any("php-zoe.com is working again" in x["body"] for x in a("GET", "/api/notifications")[1]), 80)))
s = info()["account"]; ok("storage is measured", until(lambda: info()["account"]["disk_used"] > 0, 1) or "--quick" in sys.argv, s["disk_used"])

# server terminal
ok("the server terminal is off at first", a("GET", "/api/server/terminal-state")[1]["on"] is False)
o = sh("panel", "terminal", "on").stdout; secret = re.search(r"secret=([A-Z2-7]+)", o)[1]
def code(t): d = hmac.new(base64.b32decode(secret + "=" * (-len(secret) % 8)), struct.pack(">Q", int(t // 30)), hashlib.sha1).digest(); q = d[-1] & 15; return "%06d" % ((struct.unpack(">I", d[q:q + 4])[0] & 0x7FFFFFFF) % 10**6)
def shell(sess, cc, cmd):
    w = Term(HOST, 8443, "/api/server/terminal", sess.cookie, f"https://{HOST}:8443")
    if w.status != 101: return f"HTTP {w.status}"
    w.frame(1, json.dumps({"code": cc}).encode()); return w.run(cmd + "\necho D''ONE\n", 20)
ok("a wrong code is refused", "uid=0" not in shell(a, "000000", "id")); now = code(time.time()); ok("the right code opens it", "uid=0(root)" in shell(a, now, "id"), ""); ok("a code works once", "uid=0" not in shell(a, now, "id")); ok("customers never", shell(Z, "123456", "id") == "HTTP 404")
rec = a("GET", "/api/server/terminal-state")[1]["records"]; ok("it is recorded", bool(rec) and "uid=0(root)" in open("/var/log/panel/terminal/" + rec[0]["name"]).read(), rec); sh("panel", "terminal", "off")

# n8n
c, r = site(Z, zoe, "n8n-zoe.com", "n8n"); ok("n8n is off for customers", c == 400, r)
t = time.time(); c, r = site(a, zoe, "n8n-zoe.com", "n8n"); ok("the owner installs n8n", c == 200, r); st, b = until(lambda: (lambda x: x if "n8n" in x[1] and x[0] == 200 else None)(web("n8n-zoe.com")), 60) or web("n8n-zoe.com"); ok("n8n answers", st == 200 and "n8n" in b, (st, b[:200])); print("     took %.0fs" % (time.time() - t))

# the server's own software
c, r = a("GET", "/api/software/server"); ok("list of server packages", c == 200 and "packages" in r, r)
o = sh("panel", "status").stdout; ok("panel status", "panel-agent" in o and "active" in o, o); o = sh("panel", "backup"); ok("panel backup", o.returncode == 0 and os.path.getsize(o.stdout.strip()) > 1000, (o.stdout, o.stderr))
# deactivating stops databases and tools too
c, r = a("POST", f"/api/accounts/{zoe}/status", {"active": False}); left = sh("podman", "ps", "--format", "{{.Names}}").stdout; ok("deactivating stops everything of a customer", c == 200 and "zoe" not in left, (r, left))
c, r = a("POST", f"/api/accounts/{zoe}/status", {"active": True}); ok("and activating brings it back", c == 200 and until(lambda: web("php-zoe.com")[0] == 200, 20), r)
if "--keep" not in sys.argv:
    for u, i in (("zoe", zoe), ("sam", sam)): c, r = a("DELETE", f"/api/accounts/{i}?confirm={u}"); ok(f"delete {u}", c == 200, r)
    left = sh("podman", "ps", "-a", "--format", "{{.Names}}").stdout + sh("mariadb", "-e", "show databases").stdout + sh("runuser", "-u", "postgres", "--", "psql", "-h", "/var/lib/panel-postgres", "-p", "5433", "-Atc", "select datname from pg_database union select rolname from pg_roles").stdout
    ok("nothing is left", "zoe" not in left and not os.path.exists("/srv/panel/zoe"), left)
if "--keep" not in sys.argv: ok("messages of a deleted mailbox are not left for the next owner", not os.path.exists("/var/vmail/php-zoe.com") and any("php-zoe.com" in x for x in os.listdir("/var/vmail-deleted")))
print("\n%s" % ("ALL PASSED" if not fails else f"{fails} FAILED")); sys.exit(bool(fails))
